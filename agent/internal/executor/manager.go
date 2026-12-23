package executor

import (
	"context"
	"sync"
	"syscall"
	"time"
)

// RunningInfo 运行中任务的轻量元信息（用于心跳上报）
type RunningInfo struct {
	TaskID    string
	Name      string
	PID       int32
	RunID     int64
	StartedAt time.Time
}

type runningEntry struct {
	info   RunningInfo
	cancel context.CancelFunc
}

// Manager 跟踪正在运行的任务（用于取消 / 计数 / 心跳上报）
type Manager struct {
	mu      sync.Mutex
	running map[string]*runningEntry // taskID -> entry
}

func NewManager() *Manager {
	return &Manager{running: map[string]*runningEntry{}}
}

// Begin 标记一个任务开始（兼容旧调用：仅记录 taskID）
// 返回该任务专属 ctx；调用方应在结束时调用 done()。
func (m *Manager) Begin(parent context.Context, taskID string) (context.Context, context.CancelFunc) {
	return m.BeginWithInfo(parent, RunningInfo{TaskID: taskID, StartedAt: time.Now()})
}

// BeginWithInfo 标记开始，并记录 name/run_id 等元信息
func (m *Manager) BeginWithInfo(parent context.Context, info RunningInfo) (context.Context, context.CancelFunc) {
	if info.StartedAt.IsZero() {
		info.StartedAt = time.Now()
	}
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.running[info.TaskID] = &runningEntry{info: info, cancel: cancel}
	m.mu.Unlock()
	return ctx, func() {
		m.End(info.TaskID)
		cancel()
	}
}

// SetPID 在任务进程启动后回填 PID，便于心跳上报排查
func (m *Manager) SetPID(taskID string, pid int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.running[taskID]; ok {
		e.info.PID = pid
	}
}

// End 标记结束
func (m *Manager) End(taskID string) {
	m.mu.Lock()
	delete(m.running, taskID)
	m.mu.Unlock()
}

// Cancel 取消某个任务
func (m *Manager) Cancel(taskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.running[taskID]
	if !ok {
		return false
	}
	e.cancel()
	delete(m.running, taskID)
	return true
}

// Signal 对运行中任务的进程发送信号。
//
// 参数 group 决定作用域：
//   - true（系统进程级）：先 `kill(-pid)` 发给整个进程组（任务常经 `sh -c` 拉起子进程，
//     只停父进程会留下孤儿），进程组不存在时退化为单进程；
//   - false（服务业务级，默认）：只发给任务主进程，由服务自己决定是否级联到子进程。
//     这是"透传给服务"的关键：信号可被捕获，级联策略属于业务语义，平台不越权决定。
//
// 返回值：
//   - false：该 task_id 不在运行集合中（未启动 / 已结束）或 PID 尚未回填，
//     调用方据此回报 process_not_found，而不是假装成功；
//   - true：信号已投递给操作系统（进程已在退出边缘属竞态，不影响语义）。
//
// 为什么用 PID 而不是 ctx：SIGSTOP/SIGCONT/SIGTSTP 只能作用于进程，Go 的 context
// 无法表达"冻结"。PID 由 SetPID 在进程启动后回填，未回填时视为不可控。
func (m *Manager) Signal(taskID string, sig syscall.Signal, group bool) (int32, bool) {
	m.mu.Lock()
	e, ok := m.running[taskID]
	var pid int32
	if ok {
		pid = e.info.PID
	}
	m.mu.Unlock()
	if !ok || pid <= 0 {
		return pid, false
	}
	if group {
		if err := syscall.Kill(-int(pid), sig); err == nil {
			return pid, true
		}
	}
	if err := syscall.Kill(int(pid), sig); err != nil {
		return pid, false
	}
	return pid, true
}

// Count 当前并发数
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.running)
}

// Has 是否在跑
func (m *Manager) Has(taskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.running[taskID]
	return ok
}

// Snapshot 拷贝当前运行中任务的元信息（用于心跳上报）
func (m *Manager) Snapshot() []RunningInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RunningInfo, 0, len(m.running))
	for _, e := range m.running {
		out = append(out, e.info)
	}
	return out
}
