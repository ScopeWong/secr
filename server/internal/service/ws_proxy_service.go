package service

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/secr/server/internal/data"
	"go.uber.org/zap"
)

// WSProxyService WebSocket 代理服务（前端 ↔ Server ↔ Agent）
type WSProxyService struct {
	nodeRepo *data.NodeRepo
	gcRepo   *data.GlobalConfigRepo
	log      *zap.Logger
	sessions sync.Map // map[int64]*atomic.Int32 — 按 nodeID 统计活跃会话数
}

// NewWSProxyService 创建 WS 代理服务
func NewWSProxyService(nodeRepo *data.NodeRepo, gcRepo *data.GlobalConfigRepo, log *zap.Logger) *WSProxyService {
	return &WSProxyService{nodeRepo: nodeRepo, gcRepo: gcRepo, log: log}
}

// getActiveCount 获取节点当前活跃 WS 数
func (s *WSProxyService) getActiveCount(nodeID int64) int32 {
	val, ok := s.sessions.Load(nodeID)
	if !ok {
		return 0
	}
	return val.(*atomic.Int32).Load()
}

// incActive 增加节点活跃 WS 数
func (s *WSProxyService) incActive(nodeID int64) {
	val, _ := s.sessions.LoadOrStore(nodeID, &atomic.Int32{})
	val.(*atomic.Int32).Add(1)
}

// decActive 减少节点活跃 WS 数
func (s *WSProxyService) decActive(nodeID int64) {
	val, ok := s.sessions.Load(nodeID)
	if ok {
		val.(*atomic.Int32).Add(-1)
	}
}

// ServeWS 处理前端 WebSocket 连接，代理到 Agent
func (s *WSProxyService) ServeWS(w http.ResponseWriter, r *http.Request, nodeDBID int64) {
	ctx := r.Context()

	// 1. 检查节点
	node, err := s.nodeRepo.FindByID(ctx, nodeDBID)
	if err != nil || node == nil {
		http.Error(w, "node not found", http.StatusNotFound)
		return
	}
	if !node.WSEnabled {
		http.Error(w, "websocket not enabled for this node", http.StatusForbidden)
		return
	}
	if node.WSAddr == "" {
		http.Error(w, "node websocket address not available", http.StatusServiceUnavailable)
		return
	}

	// 2. 检查会话数限制
	maxWS := int32(5) // 默认值
	if gc, err := s.gcRepo.Get(ctx); err == nil && gc != nil && gc.MaxWSPerNode > 0 {
		maxWS = gc.MaxWSPerNode
	}
	if s.getActiveCount(nodeDBID) >= maxWS {
		http.Error(w, fmt.Sprintf("max websocket sessions (%d) reached for this node", maxWS), http.StatusTooManyRequests)
		return
	}

	// 3. 接受前端 WS 连接
	frontConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"*"},
	})
	if err != nil {
		s.log.Warn("frontend ws accept failed", zap.Error(err))
		return
	}
	defer frontConn.CloseNow()

	s.incActive(nodeDBID)
	defer s.decActive(nodeDBID)

	// 4. 拨号到 Agent WS
	agentURL := fmt.Sprintf("ws://%s/ws?token=%s", node.WSAddr, s.gcRepo.GetWsToken())
	agentConn, _, err := websocket.Dial(ctx, agentURL, &websocket.DialOptions{})
	if err != nil {
		s.log.Warn("dial agent ws failed", zap.Error(err), zap.String("ws_addr", node.WSAddr))
		wsjson.Write(ctx, frontConn, map[string]any{"type": "error", "data": "cannot connect to agent websocket"})
		return
	}
	defer agentConn.CloseNow()

	s.log.Info("ws proxy established",
		zap.Int64("node_id", nodeDBID),
		zap.String("ws_addr", node.WSAddr))

	// 5. 双向转发
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// 前端 → Agent
	go func() {
		defer cancel()
		for {
			msgType, msgBytes, err := frontConn.Read(ctx)
			if err != nil {
				return
			}
			if err := agentConn.Write(ctx, msgType, msgBytes); err != nil {
				return
			}
		}
	}()

	// Agent → 前端
	go func() {
		defer cancel()
		for {
			msgType, msgBytes, err := agentConn.Read(ctx)
			if err != nil {
				return
			}
			if err := frontConn.Write(ctx, msgType, msgBytes); err != nil {
				return
			}
		}
	}()

	<-ctx.Done()
	s.log.Info("ws proxy closed", zap.Int64("node_id", nodeDBID))
}
