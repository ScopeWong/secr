package ws

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/creack/pty"
	"go.uber.org/zap"
)

// PTYSession 表示一个常驻 PTY 会话；由 server.go 在收到 "pty" 指令时创建，
// 后续 pty_input / resize 指令通过 Write / Resize 转发到该会话。
//
// 线程模型：
//   - run() 在自己的 goroutine 内同步运行（exec + 拷贝 PTY → WS），直到子进程退出或 ctx 取消；
//   - Write / Resize / Close 可被 server 主循环 goroutine 安全调用（mu 保护）。
type PTYSession struct {
	mu      sync.Mutex
	ptmx    *os.File  // PTY master FD
	cmd     *exec.Cmd // 子进程
	closed  bool
	conn    *websocket.Conn
	log     *zap.Logger
	exited  chan struct{}
}

// newPTYSession 仅构造，不启动。run() 内部完成 fork + 阻塞读。
func newPTYSession(conn *websocket.Conn, log *zap.Logger) *PTYSession {
	return &PTYSession{
		conn:   conn,
		log:    log,
		exited: make(chan struct{}),
	}
}

// run 启动 shell，建立 PTY，并把 PTY 输出实时回写到 WS。
// 阻塞直到 ctx 结束 / 进程退出 / WS 写失败。
func (s *PTYSession) run(ctx context.Context, payload PTYStartPayload) {
	defer close(s.exited)

	shell := chooseShell(payload.Shell)
	// `-i` 让 bash/zsh 视为交互式 shell，使 PS1、alias 等生效。
	// 对 sh 等不支持 -i 的退化为不传。
	args := []string{}
	if isInteractiveCapable(shell) {
		args = append(args, "-i")
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = append(os.Environ(),
		"TERM=xterm-256color",
	)
	if payload.Cwd != "" {
		clean := filepath.Clean(payload.Cwd)
		// 路径必须存在且是目录，否则不要 fork（fork 后才报 chdir 失败更难调试）
		if fi, err := os.Stat(clean); err == nil && fi.IsDir() {
			cmd.Dir = clean
		} else {
			_ = wsjson.Write(ctx, s.conn, WSOutput{Type: "error", Data: "invalid cwd: " + payload.Cwd})
			return
		}
	}
	// 单独进程组，便于 stop 时整组 kill
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	winSize := &pty.Winsize{Cols: 80, Rows: 24}
	if payload.Cols > 0 {
		winSize.Cols = uint16(payload.Cols)
	}
	if payload.Rows > 0 {
		winSize.Rows = uint16(payload.Rows)
	}

	ptmx, err := pty.StartWithSize(cmd, winSize)
	if err != nil {
		_ = wsjson.Write(ctx, s.conn, WSOutput{Type: "error", Data: "start pty failed: " + err.Error()})
		return
	}

	s.mu.Lock()
	s.ptmx = ptmx
	s.cmd = cmd
	s.mu.Unlock()

	_ = wsjson.Write(ctx, s.conn, WSOutput{Type: "pty_ready", Data: shell})
	s.log.Info("pty session started",
		zap.String("shell", shell),
		zap.Int("pid", cmd.Process.Pid),
		zap.Uint16("cols", winSize.Cols),
		zap.Uint16("rows", winSize.Rows),
	)

	// 当 ctx 被取消（用户 stop / 连接关闭 / 切换到其他 handler），
	// 主动 SIGHUP 整个进程组以便 ptmx Read 立刻返回 EIO。
	stopCh := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
		case <-stopCh:
			return
		}
		s.terminate()
	}()
	defer close(stopCh)

	// 拷贝 PTY → WS。逐次读取并按 stdout 分片下发。
	// 使用较大 buffer 减少 WS 帧数；但仍以读取到的字节为单位发，避免分块过大延迟。
	buf := make([]byte, 8*1024)
	for {
		n, rerr := ptmx.Read(buf)
		if n > 0 {
			// PTY 输出可能含非法 UTF-8 / 控制字符；JSON 编码会做处理。
			if werr := wsjson.Write(ctx, s.conn, WSOutput{Type: "stdout", Data: string(buf[:n])}); werr != nil {
				s.log.Debug("ws write failed, stopping pty", zap.Error(werr))
				s.terminate()
				break
			}
		}
		if rerr != nil {
			// 子进程退出 / fd 关闭 → EOF / EIO，均视为正常退出
			if !errors.Is(rerr, io.EOF) {
				s.log.Debug("pty read ended", zap.Error(rerr))
			}
			break
		}
	}

	exitCode := 0
	if werr := cmd.Wait(); werr != nil {
		if exitErr, ok := werr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	_ = wsjson.Write(ctx, s.conn, WSOutput{Type: "exit", ExitCode: exitCode})
	s.log.Info("pty session exited", zap.Int("exit_code", exitCode))
}

// Write 把前端 pty_input.data 透传到 PTY 主端 stdin
func (s *PTYSession) Write(data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ptmx == nil {
		return errors.New("pty not ready")
	}
	_, err := s.ptmx.Write([]byte(data))
	return err
}

// Resize 真正调用 ioctl 修改 PTY 窗口大小（让 vim/top 等正确感知尺寸）
func (s *PTYSession) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ptmx == nil || cols <= 0 || rows <= 0 {
		return nil
	}
	return pty.Setsize(s.ptmx, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// terminate 关闭 PTY 主端、kill 子进程组。run() 中的 Read 会立即返回。
// 多次调用安全。
func (s *PTYSession) terminate() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	ptmx := s.ptmx
	cmd := s.cmd
	s.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		// kill 整个进程组（Setsid 时 pid==pgid）
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	if ptmx != nil {
		_ = ptmx.Close()
	}
}

// chooseShell 选择交互 shell：payload.Shell > $SHELL > bash > sh
func chooseShell(preferred string) string {
	if preferred != "" {
		if _, err := exec.LookPath(preferred); err == nil {
			return preferred
		}
	}
	if env := os.Getenv("SHELL"); env != "" {
		if _, err := exec.LookPath(env); err == nil {
			return env
		}
	}
	for _, c := range []string{"bash", "zsh", "sh"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return "/bin/sh"
}

// isInteractiveCapable 判断 shell 是否接受 -i 参数
func isInteractiveCapable(shellPath string) bool {
	base := filepath.Base(shellPath)
	switch base {
	case "bash", "zsh", "fish", "sh":
		return true
	}
	return false
}

// handlePTY server 入口：启动一个 PTY 会话并阻塞，直至会话退出。
// session 通过返回值暴露给主循环，让 pty_input / resize 能拿到引用。
func handlePTY(ctx context.Context, conn *websocket.Conn, payload PTYStartPayload, log *zap.Logger) *PTYSession {
	s := newPTYSession(conn, log)
	go s.run(ctx, payload)
	return s
}
