package ws

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.uber.org/zap"
)

// Server WebSocket 服务器
type Server struct {
	addr       string
	token      string
	useSSL     bool
	certPEM    string
	keyPEM     string
	sessions   *SessionManager
	log        *zap.Logger
	httpServer *http.Server
	// ossp 注入"获取最新 OSS 配置"的能力，供 log_upload handler 使用。
	// nil 表示当前实例不支持 log_upload，会以 error 帧拒绝。
	ossp OSSConfigProvider

	// 由 Start 创建，关闭通知 Start 退出（Shutdown 路径）
	stopOnce chan struct{}
}

// NewServer 创建 WS 服务器（明文 ws://）
func NewServer(addr, token string, maxSessions int, log *zap.Logger) *Server {
	return &Server{
		addr:     addr,
		token:    token,
		sessions: NewSessionManager(maxSessions),
		log:      log,
	}
}

// NewServerTLS 创建启用 TLS 的 WS 服务器（wss://）。
// certPEM / keyPEM 为 PEM 格式字符串；任一为空时退化为明文 ws。
func NewServerTLS(addr, token string, maxSessions int, certPEM, keyPEM string, log *zap.Logger) *Server {
	s := NewServer(addr, token, maxSessions, log)
	if certPEM != "" && keyPEM != "" {
		s.useSSL = true
		s.certPEM = certPEM
		s.keyPEM = keyPEM
	}
	return s
}

// SetOSSProvider 注入 OSS 配置 provider；多次调用安全。
func (s *Server) SetOSSProvider(p OSSConfigProvider) { s.ossp = p }

// Addr 返回当前监听地址（用于 Manager 比对）
func (s *Server) Addr() string { return s.addr }

// Token 返回当前 token（用于 Manager 比对）
func (s *Server) Token() string { return s.token }

// UseSSL / CertPEM / KeyPEM 用于 Manager 在 ApplyConfig 时比对增量
func (s *Server) UseSSL() bool    { return s.useSSL }
func (s *Server) CertPEM() string { return s.certPEM }
func (s *Server) KeyPEM() string  { return s.keyPEM }

// Start 启动 WS 服务器；ctx 取消或调用 Stop() 都会优雅关闭。
func (s *Server) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.handleWS)

	s.httpServer = &http.Server{
		Addr:              s.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.stopOnce = make(chan struct{})

	go func() {
		select {
		case <-ctx.Done():
		case <-s.stopOnce:
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.httpServer.Shutdown(shutdownCtx)
	}()

	if s.useSSL {
		s.log.Info("websocket server starting (wss)", zap.String("addr", s.addr))
		cert, err := tls.X509KeyPair([]byte(s.certPEM), []byte(s.keyPEM))
		if err != nil {
			return fmt.Errorf("ws tls keypair: %w", err)
		}
		ln, err := tls.Listen("tcp", s.addr, &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		})
		if err != nil {
			return fmt.Errorf("ws tls listen %s: %w", s.addr, err)
		}
		if err := s.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("ws server: %w", err)
		}
		return nil
	}

	s.log.Info("websocket server starting", zap.String("addr", s.addr))
	if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("ws server: %w", err)
	}
	return nil
}

// Stop 主动关闭 WS 服务器（用于配置变更时切换到新实例）。
// 多次调用安全：仅首次触发 Shutdown，后续为 no-op。
func (s *Server) Stop() {
	if s == nil || s.stopOnce == nil {
		return
	}
	defer func() { _ = recover() }() // close 多次保护
	select {
	case <-s.stopOnce:
		// already closed
	default:
		close(s.stopOnce)
	}
}

// 防止 unused import（net 仅在某些扩展点用到）
var _ = net.Listen

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	// 验证 token
	token := r.URL.Query().Get("token")
	if token == "" {
		token = r.Header.Get("X-WS-Token")
	}
	if token != s.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"*"},
	})
	if err != nil {
		s.log.Warn("ws accept failed", zap.Error(err))
		return
	}
	defer conn.CloseNow()

	sessionID := fmt.Sprintf("ws-%d", time.Now().UnixNano())
	session, err := s.sessions.Acquire(sessionID)
	if err != nil {
		wsjson.Write(r.Context(), conn, WSOutput{Type: "error", Data: err.Error()})
		conn.CloseNow()
		return
	}
	defer s.sessions.Release(sessionID)

	s.log.Info("ws session opened", zap.String("session_id", sessionID),
		zap.Int32("active", s.sessions.ActiveCount()))

	s.serveSession(r.Context(), conn, session)

	s.log.Info("ws session closed", zap.String("session_id", sessionID),
		zap.Int32("active", s.sessions.ActiveCount()))
}

func (s *Server) serveSession(ctx context.Context, conn *websocket.Conn, session *Session) {
	var cancel context.CancelFunc
	ctx, cancel = context.WithCancel(ctx)
	defer cancel()

	// 当前活跃的 handler 取消函数
	var handlerCancel context.CancelFunc
	// 当前活跃的 PTY 会话（仅在 type=pty 时存在），用于路由 pty_input / resize。
	var ptySession *PTYSession
	// 兜底：函数退出时确保最后一个 handler 也被取消，避免 goroutine 泄漏
	defer func() {
		if handlerCancel != nil {
			handlerCancel()
		}
		if ptySession != nil {
			ptySession.terminate()
		}
	}()
	// cancelHandler 切换 handler 前的统一清理：取消 ctx 并销毁 PTY 会话。
	cancelHandler := func() {
		if handlerCancel != nil {
			handlerCancel()
			handlerCancel = nil
		}
		if ptySession != nil {
			ptySession.terminate()
			ptySession = nil
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-session.Done:
			return
		default:
		}

		_, msgBytes, err := conn.Read(ctx)
		if err != nil {
			// 连接关闭或出错
			cancelHandler()
			return
		}

		var cmd WSCmd
		if err := json.Unmarshal(msgBytes, &cmd); err != nil {
			wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid command format"})
			continue
		}

		switch cmd.Type {
		case "ping":
			wsjson.Write(ctx, conn, WSOutput{Type: "stdout", Data: "pong"})

		case "stop":
			// 主动停止当前 handler（tail/terminal/pty）并关闭 WebSocket 连接
			cancelHandler()
			s.log.Info("ws stop received, closing connection",
				zap.String("session_id", session.ID))
			// 通知客户端已停止（best-effort，连接可能已被对端关闭）
			_ = wsjson.Write(ctx, conn, WSOutput{Type: "stopped", Data: "stopped by client"})
			// 正常关闭 WebSocket，触发外层 defer 释放 session
			_ = conn.Close(websocket.StatusNormalClosure, "stopped by client")
			return

		case "tail":
			// 取消上一个 handler
			cancelHandler()
			var payload TailPayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid tail payload"})
				continue
			}
			var hCtx context.Context
			hCtx, handlerCancel = context.WithCancel(ctx)
			go handleTail(hCtx, conn, payload, s.log)

		case "read_file":
			// 取消上一个 handler；read_file 本身是一次性的，不需要上下文驻留
			cancelHandler()
			var payload ReadFilePayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid read_file payload"})
				continue
			}
			var hCtx context.Context
			hCtx, handlerCancel = context.WithCancel(ctx)
			go handleReadFile(hCtx, conn, payload, s.log)

		case "log_upload":
			// Agent 自助把节点本地日志文件上传到对象存储；需要上层注入 OSSConfigProvider。
			cancelHandler()
			var payload LogUploadPayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid log_upload payload"})
				continue
			}
			var hCtx context.Context
			hCtx, handlerCancel = context.WithCancel(ctx)
			go handleLogUpload(hCtx, conn, payload, s.ossp, s.log)

		case "terminal":
			// 取消上一个 handler
			cancelHandler()
			var payload TerminalPayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid terminal payload"})
				continue
			}
			var hCtx context.Context
			hCtx, handlerCancel = context.WithCancel(ctx)
			go handleTerminal(hCtx, conn, payload, s.log)

		case "pty":
			// 打开常驻 PTY 会话（互斥：会取消上一个 handler）
			cancelHandler()
			var payload PTYStartPayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid pty payload"})
				continue
			}
			var hCtx context.Context
			hCtx, handlerCancel = context.WithCancel(ctx)
			ptySession = handlePTY(hCtx, conn, payload, s.log)

		case "pty_input":
			// 仅在 pty 会话存在时有效；转发到 PTY 主端 stdin
			if ptySession == nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "no pty session"})
				continue
			}
			var payload PTYInputPayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "invalid pty_input payload"})
				continue
			}
			if err := ptySession.Write(payload.Data); err != nil {
				s.log.Debug("pty write failed", zap.Error(err))
			}

		case "resize":
			var payload ResizePayload
			if err := json.Unmarshal(cmd.Payload, &payload); err != nil {
				continue
			}
			// PTY 模式下：真正调用 ioctl 修改窗口尺寸；非 PTY 模式仅记录。
			if ptySession != nil {
				if err := ptySession.Resize(payload.Cols, payload.Rows); err != nil {
					s.log.Debug("pty resize failed", zap.Error(err))
				}
			} else {
				s.log.Debug("resize received (no pty)", zap.Int("cols", payload.Cols), zap.Int("rows", payload.Rows))
			}

		default:
			wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "unknown command: " + cmd.Type})
		}
	}
}
