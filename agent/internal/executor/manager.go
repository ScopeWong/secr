package executor

import (
	"context"
	"sync"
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
