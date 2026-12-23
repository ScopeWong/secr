package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// TaskSpec 一次任务执行参数
type TaskSpec struct {
	TaskID     string
	RunID      int64
	Cmd        string
	CPULimit   int32  // %（best-effort：当前未启用 cpulimit，仅作日志）
	MemLimitMB int32  // MB（best-effort：使用 ulimit -v）
	TimeoutSec int32  // 0 表示不限
	Metadata   string // M6：任务 metadata（JSON 字符串），透传供未来 cmd 渲染或上报
	// LogDir 任务日志落盘根目录；为空时不落盘（向后兼容）。
	// 文件命名：<LogDir>/<TaskID>/<RunID>.{stdout,stderr}.log
	LogDir string
	// PIDDir 任务子进程 PID 文件落盘目录；为空时不写 PID 文件。
	// 文件命名：<PIDDir>/<TaskID>.pid，任务进程退出后自动清理。
	PIDDir string
	// OnStarted 进程成功启动后回调（参数为 PID）；用于上报"运行中"信息
	OnStarted func(pid int32)
}

// RunResult 执行结果
type RunResult struct {
	State      string // succeeded / failed / canceled / timeout
	ExitCode   int32
	StdoutTail string
	StderrTail string
	StdoutPath string // 落盘文件绝对路径（LogDir 非空时填充）
	StderrPath string
	StartedAt  time.Time
	FinishedAt time.Time
}

// 状态常量
const (
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
	StateCanceled  = "canceled"
	StateTimeout   = "timeout"
)

// Run 执行单个任务（同步阻塞，调用方应放在 goroutine）
// - sh -c 包裹原始命令；MemLimitMB > 0 时通过 ulimit -v 限制虚拟内存
// - TimeoutSec > 0 时使用 context 超时；超时则状态为 timeout
// - cancel 通过传入的 ctx 控制
func Run(ctx context.Context, spec *TaskSpec) *RunResult {
	res := &RunResult{StartedAt: time.Now()}

	// 组装命令：mem 限制通过 ulimit -v
	finalCmd := spec.Cmd
	if spec.MemLimitMB > 0 {
		// 单位 KB
		finalCmd = "ulimit -v " + itoa(int(spec.MemLimitMB)*1024) + " 2>/dev/null; " + spec.Cmd
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if spec.TimeoutSec > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(spec.TimeoutSec)*time.Second)
		defer cancel()
	}

	cmd := exec.CommandContext(runCtx, "sh", "-c", finalCmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var stdout, stderr bytes.Buffer
	const maxBytes = 64 * 1024 // 64KB tail
	stdoutCap := &capWriter{buf: &stdout, max: maxBytes}
	stderrCap := &capWriter{buf: &stderr, max: maxBytes}

	// 如果指定了 LogDir，就同时把 stdout/stderr 写到本地文件。
	// 写文件失败不影响任务执行（best-effort，仅 close 时记录），但会让 ResultPath 留空。
	var stdoutFile, stderrFile *os.File
	if spec.LogDir != "" && spec.TaskID != "" && spec.RunID > 0 {
		dir := filepath.Join(spec.LogDir, sanitizeTaskID(spec.TaskID))
		if err := os.MkdirAll(dir, 0o755); err == nil {
			runIDStr := strconv.FormatInt(spec.RunID, 10)
			if f, ferr := os.OpenFile(filepath.Join(dir, runIDStr+".stdout.log"),
				os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); ferr == nil {
				stdoutFile = f
				res.StdoutPath = f.Name()
			}
			if f, ferr := os.OpenFile(filepath.Join(dir, runIDStr+".stderr.log"),
				os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); ferr == nil {
				stderrFile = f
				res.StderrPath = f.Name()
			}
		}
	}

	if stdoutFile != nil {
		cmd.Stdout = io.MultiWriter(stdoutCap, stdoutFile)
	} else {
		cmd.Stdout = stdoutCap
	}
	if stderrFile != nil {
		cmd.Stderr = io.MultiWriter(stderrCap, stderrFile)
	} else {
		cmd.Stderr = stderrCap
	}
	defer func() {
		if stdoutFile != nil {
			_ = stdoutFile.Close()
		}
		if stderrFile != nil {
			_ = stderrFile.Close()
		}
	}()

	err := cmd.Start()
	if err != nil {
		res.FinishedAt = time.Now()
		res.State = StateFailed
		res.StderrTail = err.Error()
		res.ExitCode = -1
		return res
	}
	// 将任务进程 PID 写入固定目录，结束（正常/失败/取消/超时）后清理。
	// 写文件失败不影响任务执行（best-effort，仅忽略错误）；
	// 先落盘再触发 OnStarted，保证回调中可读取 PID 文件。
	pidPath := writeTaskPID(spec.PIDDir, spec.TaskID, cmd.Process.Pid)
	if pidPath != "" {
		defer func() { _ = os.Remove(pidPath) }()
	}
	// 启动成功，回调 PID（用于 manager 心跳上报）
	if spec.OnStarted != nil && cmd.Process != nil {
		spec.OnStarted(int32(cmd.Process.Pid))
	}

	// 等待
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()

	select {
	case werr := <-wait:
		res.FinishedAt = time.Now()
		res.StdoutTail = stdout.String()
		res.StderrTail = stderr.String()
		if werr == nil {
			res.State = StateSucceeded
			res.ExitCode = 0
			return res
		}
		// 超时？
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			res.State = StateTimeout
			res.ExitCode = exitCodeOf(werr)
			return res
		}
		// 取消？
		if errors.Is(ctx.Err(), context.Canceled) {
			res.State = StateCanceled
			res.ExitCode = exitCodeOf(werr)
			return res
		}
		res.State = StateFailed
		res.ExitCode = exitCodeOf(werr)
		return res
	case <-runCtx.Done():
		// 主动 kill 整个进程组
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-wait // 等待真正退出
		res.FinishedAt = time.Now()
		res.StdoutTail = stdout.String()
		res.StderrTail = stderr.String()
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			res.State = StateTimeout
		} else {
			res.State = StateCanceled
		}
		res.ExitCode = -1
		return res
	}
}

// writeTaskPID 将任务主进程 PID 写入 <pidDir>/<TaskID>.pid，返回文件路径；
// 目录为空、TaskID 为空或写文件失败时返回空字符串（best-effort，不阻断任务执行）。
func writeTaskPID(pidDir, taskID string, pid int) string {
	if pidDir == "" || taskID == "" || pid <= 0 {
		return ""
	}
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		return ""
	}
	path := filepath.Join(pidDir, sanitizeTaskID(taskID)+".pid")
	if err := os.WriteFile(path, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		return ""
	}
	return path
}

func exitCodeOf(err error) int32 {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			return int32(ws.ExitStatus())
		}
	}
	return -1
}

// capWriter 限制 buffer 上限：超过 max 时滚动保留尾部 max 字节
type capWriter struct {
	mu  sync.Mutex
	buf *bytes.Buffer
	max int
}

func (w *capWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.buf.Write(p); err != nil {
		return 0, err
	}
	if w.buf.Len() > w.max {
		// 截断到 max
		extra := w.buf.Len() - w.max
		_ = w.buf.Next(extra)
	}
	return len(p), nil
}

var _ io.Writer = (*capWriter)(nil)

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := [20]byte{}
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// sanitizeTaskID 把 TaskID 用作目录名时的不安全字符替换掉，防止 ".." / "/" 之类穿越或破坏目录树。
// 仅保留 [A-Za-z0-9_.-]，其余替换为 "_"；同时阻止连续两个 "." 形成 ".."。
func sanitizeTaskID(s string) string {
	if s == "" {
		return "_"
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		switch {
		case b >= 'a' && b <= 'z',
			b >= 'A' && b <= 'Z',
			b >= '0' && b <= '9',
			b == '_', b == '-':
			out = append(out, b)
		case b == '.':
			if len(out) > 0 && out[len(out)-1] == '.' {
				out = append(out, '_')
			} else {
				out = append(out, b)
			}
		default:
			out = append(out, '_')
		}
	}
	return string(out)
}

// keep fmt referenced (used in error formatting paths in the future)
var _ = fmt.Sprintf
