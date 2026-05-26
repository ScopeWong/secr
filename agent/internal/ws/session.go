package ws

import (
	"fmt"
	"sync"
	"sync/atomic"
)

// SessionManager 管理活跃的 WebSocket 会话
type SessionManager struct {
	maxSessions int32
	active      atomic.Int32
	mu          sync.Mutex
	sessions    map[string]*Session
}

// Session 单个 WS 会话
type Session struct {
	ID   string
	Done chan struct{}
}

// NewSessionManager 创建会话管理器
func NewSessionManager(maxSessions int) *SessionManager {
	if maxSessions <= 0 {
		maxSessions = 5
	}
	return &SessionManager{
		maxSessions: int32(maxSessions),
		sessions:    make(map[string]*Session),
	}
}

// Acquire 尝试获取一个会话槽位，成功返回 session，失败返回 error
func (m *SessionManager) Acquire(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active.Load() >= m.maxSessions {
		return nil, fmt.Errorf("max websocket sessions (%d) reached", m.maxSessions)
	}
	if _, exists := m.sessions[id]; exists {
		return nil, fmt.Errorf("session %s already exists", id)
	}
	s := &Session{ID: id, Done: make(chan struct{})}
	m.sessions[id] = s
	m.active.Add(1)
	return s, nil
}

// Release 释放会话槽位
func (m *SessionManager) Release(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if s, ok := m.sessions[id]; ok {
		close(s.Done)
		delete(m.sessions, id)
		m.active.Add(-1)
	}
}

// ActiveCount 当前活跃会话数
func (m *SessionManager) ActiveCount() int32 {
	return m.active.Load()
}
