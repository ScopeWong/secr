package service

import (
	"context"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// TaskGroupService 任务组控制台服务
type TaskGroupService struct {
	uc     *biz.TaskGroupUsecase
	taskUC *biz.TaskUsecase
	tasks  *data.TaskRepo
}

func NewTaskGroupService(uc *biz.TaskGroupUsecase, taskUC *biz.TaskUsecase, tasks *data.TaskRepo) *TaskGroupService {
	return &TaskGroupService{uc: uc, taskUC: taskUC, tasks: tasks}
}

// CreateTaskGroupReq 创建参数
type CreateTaskGroupReq struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	NamespaceID int64  `json:"namespace_id,omitempty"`
	CPULimit    int32  `json:"cpu_limit,omitempty"`     // 任务组级 CPU 上限（%），0 不限
	MemLimitMB  int32  `json:"mem_limit_mb,omitempty"`  // 任务组级内存上限（MB），0 不限
	Operator    string `json:"-"`
}

func (s *TaskGroupService) Create(ctx context.Context, req *CreateTaskGroupReq) (*data.TaskGroup, error) {
	return s.uc.Create(ctx, &biz.CreateTaskGroupReq{
		Name:        req.Name,
		Description: req.Description,
		NamespaceID: req.NamespaceID,
		CPULimit:    req.CPULimit,
		MemLimitMB:  req.MemLimitMB,
		Operator:    req.Operator,
	})
}

// UpdateTaskGroupReq 更新
type UpdateTaskGroupReq struct {
	ID          int64  `json:"-"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	NamespaceID *int64 `json:"namespace_id,omitempty"`
	CPULimit    *int32 `json:"cpu_limit,omitempty"`
	MemLimitMB  *int32 `json:"mem_limit_mb,omitempty"`
	Operator    string `json:"-"`
}

func (s *TaskGroupService) Update(ctx context.Context, req *UpdateTaskGroupReq) error {
	return s.uc.Update(ctx, &biz.UpdateTaskGroupReq{
		ID:          req.ID,
		Name:        req.Name,
		Description: req.Description,
		NamespaceID: req.NamespaceID,
		CPULimit:    req.CPULimit,
		MemLimitMB:  req.MemLimitMB,
		Operator:    req.Operator,
	})
}

func (s *TaskGroupService) Delete(ctx context.Context, id int64, operator string) error {
	return s.uc.Delete(ctx, id, operator)
}

// ListTaskGroupsReq 列表
type ListTaskGroupsReq struct {
	State       string
	Keyword     string
	NamespaceID *int64
	Page        int
	Size        int
}

type ListTaskGroupsResp struct {
	List  []*data.TaskGroup `json:"list"`
	Total int64             `json:"total"`
	Page  int               `json:"page"`
	Size  int               `json:"size"`
}

func (s *TaskGroupService) List(ctx context.Context, req *ListTaskGroupsReq) (*ListTaskGroupsResp, error) {
	list, total, err := s.uc.List(ctx, data.TaskGroupFilter{
		State: req.State, Keyword: req.Keyword, NamespaceID: req.NamespaceID,
		Page: req.Page, Size: req.Size,
	})
	if err != nil {
		return nil, err
	}
	return &ListTaskGroupsResp{List: list, Total: total, Page: req.Page, Size: req.Size}, nil
}

func (s *TaskGroupService) Get(ctx context.Context, id int64) (*biz.TaskGroupDetail, error) {
	return s.uc.Get(ctx, id)
}

// AttachReq 关联已存在的 draft 任务
type AttachReq struct {
	ID       int64   `json:"-"`
	TaskIDs  []int64 `json:"task_ids"`
	Operator string  `json:"-"`
}

type AttachResp struct {
	Attached int64 `json:"attached"`
}

func (s *TaskGroupService) Attach(ctx context.Context, req *AttachReq) (*AttachResp, error) {
	n, err := s.uc.Attach(ctx, &biz.AttachReq{GroupID: req.ID, TaskIDs: req.TaskIDs, Operator: req.Operator})
	if err != nil {
		return nil, err
	}
	return &AttachResp{Attached: n}, nil
}

// DetachReq 单条解除
type DetachReq struct {
	ID       int64
	TaskID   int64
	Operator string
}

func (s *TaskGroupService) Detach(ctx context.Context, req *DetachReq) error {
	return s.uc.Detach(ctx, &biz.DetachReq{GroupID: req.ID, TaskID: req.TaskID, Operator: req.Operator})
}

// AddTaskReq 在任务组下新建 draft 任务（直接复用 task biz）
type AddTaskReq struct {
	GroupID      int64  `json:"-"`
	Name         string `json:"name"`
	Cmd          string `json:"cmd"`
	CPULimit     int32  `json:"cpu_limit"`
	MemLimitMB   int32  `json:"mem_limit_mb"`
	TimeoutSec   int32  `json:"timeout_sec"`
	TargetMode   string `json:"target_mode"`
	TargetNodeID string `json:"target_node_id,omitempty"`
	CallbackURL  string `json:"callback_url,omitempty"`
	CallbackAuth string `json:"callback_auth,omitempty"`
	CallbackCred string `json:"callback_cred,omitempty"`
	Operator     string `json:"-"`
}

func (s *TaskGroupService) AddTask(ctx context.Context, req *AddTaskReq) (*data.Task, error) {
	// 校验 group 存在 + draft（biz 层 Create 不会校验 group_id；这里查一下取 namespace_id）
	g, err := s.uc.Get(ctx, req.GroupID)
	if err != nil {
		return nil, err
	}
	if g == nil || g.TaskGroup == nil {
		return nil, biz.ErrTaskGroupNotFound
	}
	if g.State != data.TaskGroupStateDraft {
		return nil, biz.ErrTaskGroupInvalidState
	}
	return s.taskUC.Create(ctx, &biz.CreateTaskRequest{
		Name:         req.Name,
		Cmd:          req.Cmd,
		CPULimit:     req.CPULimit,
		MemLimitMB:   req.MemLimitMB,
		TimeoutSec:   req.TimeoutSec,
		TargetMode:   req.TargetMode,
		TargetNodeID: req.TargetNodeID,
		NamespaceID:  g.NamespaceID,
		GroupID:      req.GroupID,
		Draft:        true,
		Operator:     req.Operator,
		CallbackURL:  req.CallbackURL,
		CallbackAuth: req.CallbackAuth,
		CallbackCred: req.CallbackCred,
	})
}

func (s *TaskGroupService) Submit(ctx context.Context, id int64, operator string) (*biz.SubmitResult, error) {
	return s.uc.Submit(ctx, id, operator)
}

// ListDraftFreeTasks 列出可关联的 draft 任务（未归属任何 group）
type ListDraftFreeTasksReq struct {
	Operator string
	Limit    int
}
type ListDraftFreeTasksResp struct {
	List []*data.Task `json:"list"`
}

func (s *TaskGroupService) ListDraftFreeTasks(ctx context.Context, req *ListDraftFreeTasksReq) (*ListDraftFreeTasksResp, error) {
	list, err := s.tasks.ListDraftFreeByOperator(ctx, req.Operator, req.Limit)
	if err != nil {
		return nil, err
	}
	return &ListDraftFreeTasksResp{List: list}, nil
}
