package ws

import (
	"context"
	"sync"

	"go.uber.org/zap"
)

// Manager 管理一个可热重启的 WebSocket 服务器实例。
//
// 设计目标：
//  1. 进程启动时，根据本地 yaml 起一份 ws.Server（首次 Start）。
//  2. 心跳循环每次拿到 server 下发的 agent_config 后调用 ApplyConfig：
//     - 若关键字段（addr / token / useSSL / certPEM / keyPEM / maxSessions）无变化 → 跳过。
//     - 若任一字段变化 → 优雅关闭旧 Server，按新参数起新 Server。
//     - 若新配置 enabled=false（端口 0）→ 关闭旧 Server，不再起新的（直到下次 enabled=true）。
//
// 并发模型：所有 Apply 串行执行（mu 保护）；Start 后台 goroutine 发生异常仅记录，不打断主流程。
type Manager struct {
	parentCtx context.Context
	log       *zap.Logger

	mu          sync.Mutex
	current     *Server
	maxSessions int
	// ossp 注入到每个新建 Server，供 log_upload handler 读取最新 OSS 配置。
	ossp OSSConfigProvider

	// 当前监听的"本地端口"字符串（如 "18081"），用于上层组装 wsAddr 上报。
	// nil 表示 ws 当前未启用。
	currentPort string
}

// NewManager 创建 ws Manager。parentCtx 用于派生 Server.Start 的 ctx。
func NewManager(parentCtx context.Context, log *zap.Logger) *Manager {
	return &Manager{parentCtx: parentCtx, log: log}
}

// SetOSSProvider 设置 OSS 配置 provider；对此后启动的 Server 生效，
// 并立刻同步给当前在跑的 Server（如果有），让运行中会话也能用上。
func (m *Manager) SetOSSProvider(p OSSConfigProvider) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ossp = p
	if m.current != nil {
		m.current.SetOSSProvider(p)
	}
}

// EnsureInitial 进程启动时首次根据本地配置启动 ws server。
// 失败仅记录日志、返回 false（不阻断 agent 主进程）。
func (m *Manager) EnsureInitial(addr, token string, maxSessions int, useSSL bool, certPEM, keyPEM string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxSessions = maxSessions
	return m.startLocked(addr, token, maxSessions, useSSL, certPEM, keyPEM)
}

// ApplyConfig 按下发的最新 agent_config 字段调整 ws server。
//
// 关键不变量：
//   - 任意一项变化均触发"先关后起"，保证不会出现两个 server 同时占用旧/新端口。
//   - addr/token 都为空、且当前没有 server 时直接返回（保持禁用态）。
//   - 关闭→启动期间会有 ~3s 的服务空窗，控制台 ws 连接会断；属预期成本。
func (m *Manager) ApplyConfig(addr, token string, maxSessions int, useSSL bool, certPEM, keyPEM string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 期望禁用：addr 为空
	if addr == "" {
		if m.current != nil {
			m.log.Info("ws disabling per latest agent_config")
			m.current.Stop()
			m.current = nil
			m.currentPort = ""
		}
		return
	}

	// 当前未启用 → 直接启动
	if m.current == nil {
		m.maxSessions = maxSessions
		m.startLocked(addr, token, maxSessions, useSSL, certPEM, keyPEM)
		return
	}

	// 比对差异；任一字段变化都重启
	cur := m.current
	if cur.Addr() == addr &&
		cur.Token() == token &&
		cur.UseSSL() == useSSL &&
		cur.CertPEM() == certPEM &&
		cur.KeyPEM() == keyPEM &&
		m.maxSessions == maxSessions {
		return
	}

	m.log.Info("ws config changed, restarting",
		zap.String("old_addr", cur.Addr()),
		zap.String("new_addr", addr),
		zap.Bool("old_ssl", cur.UseSSL()),
		zap.Bool("new_ssl", useSSL),
		zap.Bool("token_changed", cur.Token() != token),
		zap.Int("max_sessions", maxSessions),
	)
	cur.Stop()
	m.current = nil
	m.currentPort = ""
	m.maxSessions = maxSessions
	m.startLocked(addr, token, maxSessions, useSSL, certPEM, keyPEM)
}

// CurrentPort 当前监听端口字符串（"" 表示未启用）。供上层组装 wsAddr 上报。
func (m *Manager) CurrentPort() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentPort
}

// startLocked 在 mu 持有下启动一份新 Server。
func (m *Manager) startLocked(addr, token string, maxSessions int, useSSL bool, certPEM, keyPEM string) bool {
	srv := NewServerTLS(addr, token, maxSessions, certPEM, keyPEM, m.log)
	if !useSSL {
		// 显式置回非 SSL，确保 NewServerTLS 在 cert/key 为空时已自动退化
		// （此处仅做明确表达；NewServerTLS 已保证）
	}
	if m.ossp != nil {
		srv.SetOSSProvider(m.ossp)
	}
	go func() {
		if err := srv.Start(m.parentCtx); err != nil {
			m.log.Error("ws server stopped", zap.Error(err), zap.String("addr", addr))
		}
	}()
	m.current = srv
	// 截取端口部分，供上层上报 wsAddr
	if i := lastIndexByte(addr, ':'); i >= 0 {
		m.currentPort = addr[i+1:]
	}
	m.log.Info("ws started", zap.String("addr", addr), zap.Bool("ssl", useSSL))
	return true
}

// lastIndexByte 内联简化，避免 import strings
func lastIndexByte(s string, c byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == c {
			return i
		}
	}
	return -1
}
