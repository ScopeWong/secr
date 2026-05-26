// Copyright (c) Secr.
//
// openapi_adapter_taskgroup.go — TaskGroupService Adapter（任务组 CRUD / Attach / Detach / AddTask / Submit）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

type TaskGroupServiceAdapter struct {
	openapipb.UnimplementedTaskGroupServiceServer
	svc *service.TaskGroupService
}

func NewTaskGroupServiceAdapter(s *service.TaskGroupService) *TaskGroupServiceAdapter {
	return &TaskGroupServiceAdapter{svc: s}
}

func (a *TaskGroupServiceAdapter) List(ctx context.Context, in *openapipb.ListTaskGroupsReq) (*openapipb.ListTaskGroupsResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.List(ctx, &service.ListTaskGroupsReq{
		State: in.State, Keyword: in.Keyword, NamespaceID: in.NamespaceId,
		Page: page, Size: size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.TaskGroup, 0, len(resp.List))
	for _, g := range resp.List {
		out = append(out, taskGroupToProto(g))
	}
	return &openapipb.ListTaskGroupsResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}

func (a *TaskGroupServiceAdapter) Create(ctx context.Context, in *openapipb.CreateTaskGroupReq) (*openapipb.TaskGroup, error) {
	g, err := a.svc.Create(ctx, &service.CreateTaskGroupReq{
		Name: in.Name, Description: in.Description, NamespaceID: in.NamespaceId,
		CPULimit: in.CpuLimit, MemLimitMB: in.MemLimitMb,
		Operator: operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return taskGroupToProto(g), nil
}

func (a *TaskGroupServiceAdapter) Get(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.TaskGroupDetail, error) {
	d, err := a.svc.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if d == nil || d.TaskGroup == nil {
		return nil, server.ErrNotFound("task_group.not_found")
	}
	tasks := make([]*openapipb.Task, 0, len(d.Tasks))
	for _, t := range d.Tasks {
		tasks = append(tasks, taskDataToProto(t))
	}
	return &openapipb.TaskGroupDetail{
		Id:          d.ID,
		GroupId:     d.GroupID,
		Name:        d.Name,
		Description: d.Description,
		NamespaceId: d.NamespaceID,
		State:       d.State,
		Operator:    d.Operator,
		CpuLimit:    d.CPULimit,
		MemLimitMb:  d.MemLimitMB,
		SubmittedAt: fmtTimePtr(d.SubmittedAt),
		FinishedAt:  fmtTimePtr(d.FinishedAt),
		CreatedAt:   fmtTime(d.CreatedAt),
		UpdatedAt:   fmtTime(d.UpdatedAt),
		Tasks:       tasks,
	}, nil
}

func (a *TaskGroupServiceAdapter) Update(ctx context.Context, in *openapipb.UpdateTaskGroupReq) (*openapipb.OK, error) {
	if err := a.svc.Update(ctx, &service.UpdateTaskGroupReq{
		ID:          in.Id,
		Name:        in.Name,
		Description: in.Description,
		NamespaceID: in.NamespaceId,
		CPULimit:    in.CpuLimit,
		MemLimitMB:  in.MemLimitMb,
		Operator:    operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *TaskGroupServiceAdapter) Delete(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.Delete(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *TaskGroupServiceAdapter) Attach(ctx context.Context, in *openapipb.AttachTaskGroupReq) (*openapipb.AttachTaskGroupResp, error) {
	resp, err := a.svc.Attach(ctx, &service.AttachReq{
		ID: in.Id, TaskIDs: in.TaskIds, Operator: operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return &openapipb.AttachTaskGroupResp{Attached: resp.Attached}, nil
}

func (a *TaskGroupServiceAdapter) Detach(ctx context.Context, in *openapipb.DetachTaskGroupReq) (*openapipb.OK, error) {
	if err := a.svc.Detach(ctx, &service.DetachReq{
		ID: in.Id, TaskID: in.TaskId, Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *TaskGroupServiceAdapter) AddTask(ctx context.Context, in *openapipb.AddTaskInGroupReq) (*openapipb.Task, error) {
	t, err := a.svc.AddTask(ctx, &service.AddTaskReq{
		GroupID:      in.Id,
		Name:         in.Name,
		Cmd:          in.Cmd,
		CPULimit:     in.CpuLimit,
		MemLimitMB:   in.MemLimitMb,
		TimeoutSec:   in.TimeoutSec,
		TargetMode:   in.TargetMode,
		TargetNodeID: in.TargetNodeId,
		CallbackURL:  in.CallbackUrl,
		CallbackAuth: in.CallbackAuth,
		CallbackCred: in.CallbackCred,
		Operator:     operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return taskDataToProto(t), nil
}

func (a *TaskGroupServiceAdapter) Submit(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.SubmitTaskGroupResp, error) {
	r, err := a.svc.Submit(ctx, in.Id, operatorOf(ctx))
	if err != nil {
		return nil, err
	}
	failed := make([]*openapipb.SubmitFailure, 0, len(r.Failed))
	for _, f := range r.Failed {
		failed = append(failed, &openapipb.SubmitFailure{TaskId: f.TaskID, Reason: f.Reason})
	}
	submitted := r.Submitted
	if submitted == nil {
		submitted = []int64{}
	}
	return &openapipb.SubmitTaskGroupResp{
		Group:     dataTaskGroupToProto(r.Group),
		Submitted: submitted,
		Failed:    failed,
	}, nil
}
