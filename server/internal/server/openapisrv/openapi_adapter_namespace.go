// Copyright (c) Secr.
//
// openapi_adapter_namespace.go — NamespaceService Adapter（命名空间 CRUD + 节点绑定）。

package openapisrv

import (
	"context"
	"time"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

// NamespaceServiceAdapter 命名空间 CRUD + 节点绑定。
type NamespaceServiceAdapter struct {
	openapipb.UnimplementedNamespaceServiceServer
	svc *service.NamespaceService
}

func NewNamespaceServiceAdapter(s *service.NamespaceService) *NamespaceServiceAdapter {
	return &NamespaceServiceAdapter{svc: s}
}

func namespaceToProto(n *data.Namespace) *openapipb.Namespace {
	if n == nil {
		return nil
	}
	return &openapipb.Namespace{
		Id:          n.ID,
		Name:        n.Name,
		Description: n.Description,
		CreatedBy:   n.CreatedBy,
		CreatedAt:   fmtTime(n.CreatedAt),
		UpdatedAt:   fmtTime(n.UpdatedAt),
	}
}

// nodeDataToProto 给 NamespaceDetail 用的 *data.Node → *openapipb.Node 映射。
// 严格按 HeartbeatReq 嵌套结构返回（cpu/mem/disk/running_tasks/running）。
// NamespaceDetail 不持有 RunningRegistry，故 running 列表统一返回空切片（前端做了空保护）。
// online 字段无心跳阈值上下文，按"心跳时间存在则按 60s 阈值兜底"判断；
// 若需精确语义，请走 NodeService.List/Get（带 ConsoleService 注入的阈值）。
func nodeDataToProto(n *data.Node) *openapipb.Node {
	if n == nil {
		return nil
	}
	disabled := n.Status == data.NodeStatusDisabled
	online := !n.LastHeartbeatAt.IsZero() && time.Since(n.LastHeartbeatAt) <= 60*time.Second
	return dataNodeToProto(n, online, disabled, nil)
}

func (a *NamespaceServiceAdapter) List(ctx context.Context, in *openapipb.ListNamespacesReq) (*openapipb.ListNamespacesResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.List(ctx, &service.ListNamespacesReq{
		Keyword: in.Keyword, Page: page, Size: size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.Namespace, 0, len(resp.List))
	for _, n := range resp.List {
		out = append(out, namespaceToProto(n))
	}
	return &openapipb.ListNamespacesResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}

func (a *NamespaceServiceAdapter) Get(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.NamespaceDetail, error) {
	d, err := a.svc.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if d == nil || d.Namespace == nil {
		return nil, server.ErrNotFound("namespace.not_found")
	}
	nodes := make([]*openapipb.Node, 0, len(d.Nodes))
	for _, n := range d.Nodes {
		nodes = append(nodes, nodeDataToProto(n))
	}
	return &openapipb.NamespaceDetail{
		Id:          d.ID,
		Name:        d.Name,
		Description: d.Description,
		CreatedBy:   d.CreatedBy,
		CreatedAt:   fmtTime(d.CreatedAt),
		UpdatedAt:   fmtTime(d.UpdatedAt),
		Nodes:       nodes,
	}, nil
}

func (a *NamespaceServiceAdapter) Create(ctx context.Context, in *openapipb.CreateNamespaceReq) (*openapipb.Namespace, error) {
	n, err := a.svc.Create(ctx, &service.CreateNamespaceReq{
		Name: in.Name, Description: in.Description, Operator: operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return namespaceToProto(n), nil
}

func (a *NamespaceServiceAdapter) Update(ctx context.Context, in *openapipb.UpdateNamespaceReq) (*openapipb.OK, error) {
	if err := a.svc.Update(ctx, &service.UpdateNamespaceReq{
		ID: in.Id, Description: in.Description, Name: in.Name, Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *NamespaceServiceAdapter) Delete(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.Delete(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *NamespaceServiceAdapter) BindNodes(ctx context.Context, in *openapipb.BindNodesReq) (*openapipb.OK, error) {
	ids := in.NodeIds
	if ids == nil {
		ids = []int64{}
	}
	if err := a.svc.BindNodes(ctx, &service.BindNodesReq{
		ID: in.Id, NodeIDs: ids, Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}
