// Copyright (c) Secr.
//
// openapi_adapter_task.go — TaskService Adapter（控制台单任务 CRUD / 提交 / 取消 / Rerun / Runs / DraftFree）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

type TaskServiceAdapter struct {
	openapipb.UnimplementedTaskServiceServer
	tasks *service.ConsoleTaskService
	// groups 用于 DraftFree 列表（service 把它放在 TaskGroupService 里，便于复用 repo）
	groups *service.TaskGroupService
}

func NewTaskServiceAdapter(t *service.ConsoleTaskService, g *service.TaskGroupService) *TaskServiceAdapter {
	return &TaskServiceAdapter{tasks: t, groups: g}
}

func (a *TaskServiceAdapter) List(ctx context.Context, in *openapipb.ListTasksReq) (*openapipb.ListTasksResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.tasks.List(ctx, &service.ListTasksReq{
		State: in.State, Keyword: in.Keyword, NodeID: in.NodeId,
		NamespaceID: in.NamespaceId, GroupID: in.GroupId,
		Page: page, Size: size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.Task, 0, len(resp.List))
	for _, item := range resp.List {
		out = append(out, taskListItemToProto(item))
	}
	return &openapipb.ListTasksResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}

func (a *TaskServiceAdapter) Get(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.Task, error) {
	t, err := a.tasks.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, server.ErrNotFound("task.not_found")
	}
	return taskDataToProto(t), nil
}

func (a *TaskServiceAdapter) Create(ctx context.Context, in *openapipb.CreateTaskReq) (*openapipb.Task, error) {
	t, err := a.tasks.Create(ctx, &service.CreateTaskReq{
		Name:         in.Name,
		Cmd:          in.Cmd,
		CPULimit:     in.CpuLimit,
		MemLimitMB:   in.MemLimitMb,
		TimeoutSec:   in.TimeoutSec,
		TargetMode:   in.TargetMode,
		TargetNodeID: in.TargetNodeId,
		NamespaceID:  in.NamespaceId,
		GroupID:      in.GroupId,
		Draft:        in.Draft,
		Metadata:     in.Metadata,
		Operator:     operatorOf(ctx),
		// M11：新版回调方式列表（hook 复用 + 临时新建混合）
		Callbacks: callbackConfigsToService(in.Callbacks),
	})
	if err != nil {
		return nil, err
	}
	return taskDataToProto(t), nil
}

// callbackConfigsToService 把 proto CallbackConfig 列表转 service.CallbackConfigReq；
// oneof 拆出 mysql / http 子结构，由 service 层进一步转 biz.CallbackConfigInput。
func callbackConfigsToService(in []*openapipb.CallbackConfig) []service.CallbackConfigReq {
	if len(in) == 0 {
		return nil
	}
	out := make([]service.CallbackConfigReq, 0, len(in))
	for _, c := range in {
		if c == nil {
			continue
		}
		item := service.CallbackConfigReq{
			Name: c.GetName(),
			Type: c.GetCallbackType(),
		}
		// hook_id 在 proto 中是 string（便于前端 select 控件），转 int64
		if s := c.GetId(); s != "" {
			if v, err := parseInt64(s); err == nil {
				item.HookID = v
			}
		}
		if m := c.GetMysql(); m != nil {
			item.MySQL = &service.CallbackMySQLConfig{
				DSN: buildMySQLDSN(m),
				SQL: m.GetSqlTemplate(),
			}
		}
		if h := c.GetHttp(); h != nil {
			item.HTTP = &service.CallbackHTTPConfig{
				URL: h.GetCallbackUrl(), Auth: h.GetCallbackAuth(), Cred: h.GetCallbackCred(),
			}
		}
		out = append(out, item)
	}
	return out
}

func (a *TaskServiceAdapter) Submit(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.Task, error) {
	t, err := a.tasks.SubmitDraft(ctx, in.Id, operatorOf(ctx))
	if err != nil {
		return nil, err
	}
	return taskDataToProto(t), nil
}

func (a *TaskServiceAdapter) Cancel(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.tasks.Cancel(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *TaskServiceAdapter) Rerun(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.Task, error) {
	t, err := a.tasks.Rerun(ctx, in.Id, operatorOf(ctx))
	if err != nil {
		return nil, err
	}
	return taskDataToProto(t), nil
}

func (a *TaskServiceAdapter) DeleteDraft(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.tasks.DeleteDraft(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// Suspend 挂起任务（Agent 对运行中进程 SIGSTOP）。
func (a *TaskServiceAdapter) Suspend(ctx context.Context, in *openapipb.TaskControlReq) (*openapipb.OK, error) {
	if err := a.tasks.Suspend(ctx, in.TaskId, in.RunId, operatorOf(ctx), in.Reason, in.Level); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// Resume 恢复任务（Agent 对已挂起进程 SIGCONT）。
func (a *TaskServiceAdapter) Resume(ctx context.Context, in *openapipb.TaskControlReq) (*openapipb.OK, error) {
	if err := a.tasks.Resume(ctx, in.TaskId, in.RunId, operatorOf(ctx), in.Reason, in.Level); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// Kill 终止任务进程（service→SIGTERM 可捕获；system→SIGKILL）。
func (a *TaskServiceAdapter) Kill(ctx context.Context, in *openapipb.TaskControlReq) (*openapipb.OK, error) {
	if err := a.tasks.Kill(ctx, in.TaskId, in.RunId, operatorOf(ctx), in.Reason, in.Level); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// BulkClean M8.3：按状态批量清理独立任务（group_id=0）。
func (a *TaskServiceAdapter) BulkClean(ctx context.Context, in *openapipb.BulkCleanTasksReq) (*openapipb.BulkCleanTasksResp, error) {
	out, err := a.tasks.BulkClean(ctx, &service.BulkCleanReq{
		States:           in.States,
		IncludeInstances: in.IncludeInstances,
		Operator:         operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return &openapipb.BulkCleanTasksResp{
		DeletedTasks: out.DeletedTasks,
		DeletedRuns:  out.DeletedRuns,
	}, nil
}

// Runs 通过 TaskID（字符串 biz id）查询，因此这里先 Get(int64) 拿到 TaskID 再查 runs。
func (a *TaskServiceAdapter) Runs(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.ListRunsResp, error) {
	t, err := a.tasks.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, server.ErrNotFound("task.not_found")
	}
	resp, err := a.tasks.Runs(ctx, t.TaskID)
	if err != nil {
		return nil, err
	}
	runs := make([]*openapipb.TaskRun, 0, len(resp.List))
	for _, r := range resp.List {
		runs = append(runs, taskRunToProto(r))
	}
	return &openapipb.ListRunsResp{List: runs, Total: resp.Total}, nil
}

func (a *TaskServiceAdapter) DraftFree(ctx context.Context, in *openapipb.ListDraftFreeTasksReq) (*openapipb.ListDraftFreeTasksResp, error) {
	op := in.Operator
	if op == "" {
		op = operatorOf(ctx)
	}
	resp, err := a.groups.ListDraftFreeTasks(ctx, &service.ListDraftFreeTasksReq{
		Operator: op, Limit: int(in.Limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.Task, 0, len(resp.List))
	for _, t := range resp.List {
		out = append(out, taskDataToProto(t))
	}
	return &openapipb.ListDraftFreeTasksResp{List: out}, nil
}
