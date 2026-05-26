// Copyright (c) Secr.
//
// openapi_adapter_clustertask.go — ClusterTaskService Adapter（集群级任务列表 / 详情 / 安装 agent）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

type ClusterTaskServiceAdapter struct {
	openapipb.UnimplementedClusterTaskServiceServer
	svc *service.ClusterTaskService
}

func NewClusterTaskServiceAdapter(s *service.ClusterTaskService) *ClusterTaskServiceAdapter {
	return &ClusterTaskServiceAdapter{svc: s}
}

func (a *ClusterTaskServiceAdapter) List(ctx context.Context, in *openapipb.ListClusterTasksReq) (*openapipb.ListClusterTasksResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.List(ctx, &service.ListClusterTasksReq{
		Kind: in.Kind, Status: in.Status, Page: page, Size: size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.ClusterTask, 0, len(resp.List))
	for _, t := range resp.List {
		out = append(out, dataClusterTaskToProtoTyped(t))
	}
	return &openapipb.ListClusterTasksResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}

func (a *ClusterTaskServiceAdapter) Get(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.ClusterTask, error) {
	t, err := a.svc.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, server.ErrNotFound("cluster_task.not_found")
	}
	return dataClusterTaskToProtoTyped(t), nil
}

func (a *ClusterTaskServiceAdapter) InstallAgent(ctx context.Context, in *openapipb.InstallAgentReq) (*openapipb.InstallAgentResp, error) {
	resp, err := a.svc.SubmitInstallAgent(ctx, &service.InstallAgentReq{
		Host:       in.Host,
		Port:       int(in.Port),
		User:       in.User,
		Password:   in.Password,
		PrivateKey: in.PrivateKey,
		InstallDir: in.InstallDir,
		Operator:   operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return &openapipb.InstallAgentResp{TaskId: resp.TaskID}, nil
}
