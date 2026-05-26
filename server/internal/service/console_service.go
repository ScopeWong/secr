package service

import (
	"context"
	"time"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// ConsoleService 前端控制台 + OpenAPI 共用入口
//
// cfg 提供"离线判定阈值"等运行时全局配置实时读取；为 nil 时退化为 60s 兜底。
type ConsoleService struct {
	uc  *biz.NodeUsecase
	cfg biz.GlobalConfigProvider
}

// NewConsoleService 构造。cfg 为 nil 时走 60s 兜底（兼容历史装配 / 单元测试）。
func NewConsoleService(uc *biz.NodeUsecase, cfg biz.GlobalConfigProvider) *ConsoleService {
	return &ConsoleService{uc: uc, cfg: cfg}
}

type ListNodesReq struct {
	Status  *int32
	Keyword string
	Page    int
	Size    int
}

// NodeListItem 在 *data.Node 基础上注入派生字段：
//   - online：心跳是否在阈值内（在线/离线维度）
//   - disabled：是否被运维主动禁用（启用/禁用维度）
//
// 通过 embed 保留全部原有 JSON 字段，前端可同时拿到 status / online / disabled
type NodeListItem struct {
	*data.Node
	Online   bool `json:"online"`
	Disabled bool `json:"disabled"`
}

type ListNodesResp struct {
	List  []*NodeListItem `json:"list"`
	Total int64           `json:"total"`
	Page  int             `json:"page"`
	Size  int             `json:"size"`
}

func (s *ConsoleService) ListNodes(ctx context.Context, req *ListNodesReq) (*ListNodesResp, error) {
	list, total, err := s.uc.List(ctx, data.ListFilter{
		Status: req.Status, Keyword: req.Keyword, Page: req.Page, Size: req.Size,
	})
	if err != nil {
		return nil, err
	}
	threshold := s.effectiveDisableAfter(ctx)
	items := make([]*NodeListItem, 0, len(list))
	for _, n := range list {
		items = append(items, &NodeListItem{
			Node:     n,
			Online:   isOnline(n, threshold),
			Disabled: n.Status == data.NodeStatusDisabled,
		})
	}
	return &ListNodesResp{List: items, Total: total, Page: req.Page, Size: req.Size}, nil
}

// NodeDetail 节点详情（与 ListNodes 字段对齐）
type NodeDetail struct {
	*data.Node
	Online   bool `json:"online"`
	Disabled bool `json:"disabled"`
}

func (s *ConsoleService) GetNode(ctx context.Context, id int64) (*NodeDetail, error) {
	n, err := s.uc.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, nil
	}
	threshold := s.effectiveDisableAfter(ctx)
	return &NodeDetail{
		Node:     n,
		Online:   isOnline(n, threshold),
		Disabled: n.Status == data.NodeStatusDisabled,
	}, nil
}

// effectiveDisableAfter 兜底 60 秒
func (s *ConsoleService) effectiveDisableAfter(ctx context.Context) int32 {
	if s.cfg == nil {
		return 60
	}
	v := s.cfg.NodeDisableAfterSeconds(ctx)
	if v <= 0 {
		return 60
	}
	return v
}

// isOnline 在线判定：last_heartbeat_at 距今未超过阈值秒
// 即使节点被禁用，只要 agent 进程在跑、心跳还在更新，online 仍可为 true
func isOnline(n *data.Node, disableAfterSec int32) bool {
	if n == nil || n.LastHeartbeatAt.IsZero() {
		return false
	}
	return time.Since(n.LastHeartbeatAt) <= time.Duration(disableAfterSec)*time.Second
}

type EnableReq struct {
	ID       int64  `json:"id"`
	Operator string `json:"-"`
}

func (s *ConsoleService) EnableNode(ctx context.Context, req *EnableReq) error {
	return s.uc.Enable(ctx, req.ID, req.Operator)
}

type DisableReq struct {
	ID       int64  `json:"id"`
	Reason   string `json:"reason"`
	Operator string `json:"-"`
}

func (s *ConsoleService) DisableNode(ctx context.Context, req *DisableReq) error {
	return s.uc.Disable(ctx, req.ID, req.Operator, req.Reason)
}

type DeleteReq struct {
	ID       int64
	Operator string
}

func (s *ConsoleService) DeleteNode(ctx context.Context, req *DeleteReq) error {
	return s.uc.Delete(ctx, req.ID, req.Operator)
}

// 调用 biz 中可能未直接 export 的：避免编译警告
var _ = biz.ErrInvalidParam

// ToggleWSReq 开关节点 WebSocket
type ToggleWSReq struct {
	ID          int64  `json:"id"`
	WSEnabled   bool   `json:"ws_enabled"`
	WSAllowExec bool   `json:"ws_allow_exec"`
	Operator    string `json:"-"`
}

// ToggleWS 开关节点 WebSocket 功能
func (s *ConsoleService) ToggleWS(ctx context.Context, req *ToggleWSReq) error {
	return s.uc.ToggleWS(ctx, req.ID, req.WSEnabled, req.WSAllowExec, req.Operator)
}
