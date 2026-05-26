// Copyright (c) Secr.
//
// openapi_adapter_instance.go — InstanceService Adapter（任务实例列表，对应 task_runs）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/service"
)

type InstanceServiceAdapter struct {
	openapipb.UnimplementedInstanceServiceServer
	svc *service.InstanceService
}

func NewInstanceServiceAdapter(s *service.InstanceService) *InstanceServiceAdapter {
	return &InstanceServiceAdapter{svc: s}
}

func (a *InstanceServiceAdapter) List(ctx context.Context, in *openapipb.ListInstancesReq) (*openapipb.ListInstancesResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.List(ctx, &service.ListInstancesReq{
		State: in.State, Source: in.Source, NodeID: in.NodeId,
		NamespaceID: in.NamespaceId, GroupID: in.GroupId,
		Keyword: in.Keyword, Page: page, Size: size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.Instance, 0, len(resp.List))
	for _, item := range resp.List {
		out = append(out, instanceItemToProto(item))
	}
	return &openapipb.ListInstancesResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}
