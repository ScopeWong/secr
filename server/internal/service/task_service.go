package service

import (
	"context"
	"time"

	agentpb "github.com/secr/server/api/gen/agent/v1"
	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// TaskDispatch / AgentReportReq 等通信契约 DTO 来自 agentpb 包（与 agent 端共享，
// 由 api/agent/v1/agent.proto 通过 protoc 生成）。
//
// 注意：
//   - JSON 命名一律 snake_case（proto 字段名），与历史保持一致。
//   - 新增字段必须先改 server/api/agent/v1/agent.proto 后重新 protoc，再使用。
type (
	TaskDispatch   = agentpb.TaskDispatch
	AgentReportReq = agentpb.TaskReportReq
)

// HeartbeatRespExt M3 心跳响应扩展：增加 dispatch
//
// 注：业务代码主流程已直接用 agentpb.HeartbeatResp（service.HeartbeatResp alias），
// 本结构仅保留向后兼容，避免外部测试代码引用断裂。
type HeartbeatRespExt struct {
	Interval int             `json:"interval"`
	Tasks    []*TaskDispatch `json:"tasks,omitempty"`
}

// AgentTaskService Agent 任务相关
type AgentTaskService struct {
	taskUC *biz.TaskUsecase
}

func NewAgentTaskService(uc *biz.TaskUsecase) *AgentTaskService {
	return &AgentTaskService{taskUC: uc}
}

// FetchPending 心跳里调用，获取要下发的任务
func (s *AgentTaskService) FetchPending(ctx context.Context, nodeID string, limit int) ([]*TaskDispatch, error) {
	pending, err := s.taskUC.FetchPendingForNode(ctx, nodeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*TaskDispatch, 0, len(pending))
	for _, p := range pending {
		out = append(out, &TaskDispatch{
			TaskId:      p.Task.TaskID,
			Name:        p.Task.Name,
			RunId:       p.RunID,
			Cmd:         p.Task.Cmd,
			CpuLimit:    p.Task.CPULimit,
			MemLimitMb:  p.Task.MemLimitMB,
			TimeoutSec:  p.Task.TimeoutSec,
			Metadata:    p.Task.Metadata,
			NamespaceId: p.Task.NamespaceID,
		})
	}
	return out, nil
}

// Report 上报执行结果
func (s *AgentTaskService) Report(ctx context.Context, req *AgentReportReq) error {
	res := &biz.TaskExecResult{
		TaskID:     req.GetTaskId(),
		State:      req.GetState(),
		ExitCode:   req.GetExitCode(),
		StdoutTail: req.GetStdoutTail(),
		StderrTail: req.GetStderrTail(),
		StdoutPath: req.GetStdoutPath(),
		StderrPath: req.GetStderrPath(),
		Metadata:   req.GetMetadata(),
	}
	if req.GetStartedAt() > 0 {
		t := time.Unix(req.GetStartedAt(), 0)
		res.StartedAt = &t
	}
	if req.GetFinishedAt() > 0 {
		t := time.Unix(req.GetFinishedAt(), 0)
		res.FinishedAt = &t
	}
	return s.taskUC.ReportRunResult(ctx, req.GetRunId(), res)
}

// =================== Console Task ===================

// ConsoleTaskService 控制台任务
type ConsoleTaskService struct {
	uc     *biz.TaskUsecase
	groups *data.TaskGroupRepo // 用于在列表里注入 group_name
}

func NewConsoleTaskService(uc *biz.TaskUsecase, groups *data.TaskGroupRepo) *ConsoleTaskService {
	return &ConsoleTaskService{uc: uc, groups: groups}
}

// CreateTaskReq 创建参数
type CreateTaskReq struct {
	Name         string `json:"name"`
	Cmd          string `json:"cmd"`
	CPULimit     int32  `json:"cpu_limit"`
	MemLimitMB   int32  `json:"mem_limit_mb"`
	TimeoutSec   int32  `json:"timeout_sec"`
	TargetMode   string `json:"target_mode"`
	TargetNodeID string `json:"target_node_id,omitempty"`
	NamespaceID  int64  `json:"namespace_id,omitempty"`
	GroupID      int64  `json:"group_id,omitempty"`
	Draft        bool   `json:"draft,omitempty"`
	// 旧 task 内联回调字段（保留兼容，新前端走 Callbacks 字段）
	CallbackURL  string `json:"callback_url,omitempty"`
	CallbackAuth string `json:"callback_auth,omitempty"`
	CallbackCred string `json:"callback_cred,omitempty"`
	// M10：MySQL 回调
	CallbackMode     string `json:"callback_mode,omitempty"` // "" / http / mysql
	CallbackMySQLDSN string `json:"callback_mysql_dsn,omitempty"`
	CallbackMySQLSQL string `json:"callback_mysql_sql,omitempty"`
	Metadata         string `json:"metadata,omitempty"` // M6：任务 metadata（JSON 字符串）

	// M11：新版回调方式列表（每项支持 hook_id 复用或临时配置新建）。
	// 与旧 CallbackURL 字段同时存在时两者都会生效（新旧并存兜底）。
	Callbacks []CallbackConfigReq `json:"callbacks,omitempty"`

	Operator string `json:"-"`
}

// CallbackConfigReq 单条回调配置请求（task 创建 / 更新时使用）
type CallbackConfigReq struct {
	HookID int64                `json:"hook_id,omitempty"` // > 0 复用既有 hook
	Name   string               `json:"name,omitempty"`    // HookID = 0 时必填
	Type   string               `json:"type,omitempty"`    // http | mysql
	HTTP   *CallbackHTTPConfig  `json:"http,omitempty"`
	MySQL  *CallbackMySQLConfig `json:"mysql,omitempty"`
}

// CallbackHTTPConfig HTTP 回调配置
type CallbackHTTPConfig struct {
	URL  string `json:"url"`
	Auth string `json:"auth,omitempty"`
	Cred string `json:"cred,omitempty"`
}

// CallbackMySQLConfig MySQL 回调配置
type CallbackMySQLConfig struct {
	DSN string `json:"dsn"`
	SQL string `json:"sql"`
}

func (s *ConsoleTaskService) Create(ctx context.Context, req *CreateTaskReq) (*data.Task, error) {
	// 控制台入口：必须指定命名空间。任务下发节点将从命名空间绑定的启用节点中推荐。
	// （Agent 内部 / 任务组等其它入口走 biz 层，不受该约束影响。）
	if req.GroupID == 0 && req.NamespaceID <= 0 {
		return nil, biz.ErrTaskNamespaceReq
	}
	return s.uc.Create(ctx, &biz.CreateTaskRequest{
		Name:             req.Name,
		Cmd:              req.Cmd,
		CPULimit:         req.CPULimit,
		MemLimitMB:       req.MemLimitMB,
		TimeoutSec:       req.TimeoutSec,
		TargetMode:       req.TargetMode,
		TargetNodeID:     req.TargetNodeID,
		NamespaceID:      req.NamespaceID,
		GroupID:          req.GroupID,
		Draft:            req.Draft,
		CallbackURL:      req.CallbackURL,
		CallbackAuth:     req.CallbackAuth,
		CallbackCred:     req.CallbackCred,
		CallbackMode:     req.CallbackMode,
		CallbackMySQLDSN: req.CallbackMySQLDSN,
		CallbackMySQLSQL: req.CallbackMySQLSQL,
		Metadata:         req.Metadata,
		Operator:         req.Operator,
		Callbacks:        toBizCallbackInputs(req.Callbacks),
	})
}

// toBizCallbackInputs 把 service DTO 转 biz 输入
func toBizCallbackInputs(in []CallbackConfigReq) []biz.CallbackConfigInput {
	if len(in) == 0 {
		return nil
	}
	out := make([]biz.CallbackConfigInput, 0, len(in))
	for _, c := range in {
		item := biz.CallbackConfigInput{
			HookID: c.HookID,
			Name:   c.Name,
			Type:   c.Type,
		}
		if c.HTTP != nil {
			item.HTTP = &biz.HookHTTPConfig{URL: c.HTTP.URL, Auth: c.HTTP.Auth, Cred: c.HTTP.Cred}
		}
		if c.MySQL != nil {
			item.MySQL = &biz.HookMySQLConfig{DSN: c.MySQL.DSN, SQL: c.MySQL.SQL}
		}
		out = append(out, item)
	}
	return out
}

// ListTasksReq 列表请求
type ListTasksReq struct {
	State       string
	Keyword     string
	NodeID      string
	NamespaceID *int64
	GroupID     *int64
	Page        int
	Size        int
}

// TaskListItem 列表项：在 Task 基础上增加 group_name 便于前端展示"是否绑定任务组"。
type TaskListItem struct {
	*data.Task
	GroupName string `json:"group_name,omitempty"`
}

// ListTasksResp 列表响应
type ListTasksResp struct {
	List  []*TaskListItem `json:"list"`
	Total int64           `json:"total"`
	Page  int             `json:"page"`
	Size  int             `json:"size"`
}

func (s *ConsoleTaskService) List(ctx context.Context, req *ListTasksReq) (*ListTasksResp, error) {
	list, total, err := s.uc.List(ctx, data.TaskListFilter{
		State: req.State, Keyword: req.Keyword, NodeID: req.NodeID,
		NamespaceID: req.NamespaceID, GroupID: req.GroupID,
		Page: req.Page, Size: req.Size,
	})
	if err != nil {
		return nil, err
	}
	// 收集需要查询的 group ids
	gset := make(map[int64]struct{})
	for _, t := range list {
		if t.GroupID > 0 {
			gset[t.GroupID] = struct{}{}
		}
	}
	gname := make(map[int64]string, len(gset))
	if s.groups != nil {
		for id := range gset {
			if g, e := s.groups.FindByID(ctx, id); e == nil && g != nil {
				gname[id] = g.Name
			}
		}
	}
	out := make([]*TaskListItem, 0, len(list))
	for _, t := range list {
		item := &TaskListItem{Task: t}
		if t.GroupID > 0 {
			item.GroupName = gname[t.GroupID]
		}
		out = append(out, item)
	}
	return &ListTasksResp{List: out, Total: total, Page: req.Page, Size: req.Size}, nil
}

func (s *ConsoleTaskService) Get(ctx context.Context, id int64) (*data.Task, error) {
	return s.uc.Get(ctx, id)
}

func (s *ConsoleTaskService) Cancel(ctx context.Context, id int64, operator string) error {
	return s.uc.Cancel(ctx, id, operator)
}

// Suspend 挂起任务：下发 SIGSTOP 指令并把状态置 suspended。
func (s *ConsoleTaskService) Suspend(ctx context.Context, taskID string, runID int64, operator, reason, level string) error {
	return s.uc.Suspend(ctx, taskID, runID, operator, reason, level)
}

// Resume 恢复任务：下发 SIGCONT 指令并把状态置 running。
func (s *ConsoleTaskService) Resume(ctx context.Context, taskID string, runID int64, operator, reason, level string) error {
	return s.uc.Resume(ctx, taskID, runID, operator, reason, level)
}

// Kill 终止任务进程（signal 级别由 level 决定，不改任务状态）。
func (s *ConsoleTaskService) Kill(ctx context.Context, taskID string, runID int64, operator, reason, level string) error {
	return s.uc.Kill(ctx, taskID, runID, operator, reason, level)
}

func (s *ConsoleTaskService) Rerun(ctx context.Context, id int64, operator string) (*data.Task, error) {
	return s.uc.Rerun(ctx, id, operator)
}

// SubmitDraft 提交单个 draft 任务
func (s *ConsoleTaskService) SubmitDraft(ctx context.Context, id int64, operator string) (*data.Task, error) {
	return s.uc.SubmitDraft(ctx, id, operator, nil)
}

// DeleteDraft 删除 draft 任务
func (s *ConsoleTaskService) DeleteDraft(ctx context.Context, id int64, operator string) error {
	return s.uc.DeleteDraft(ctx, id, operator)
}

// BulkCleanReq 一键清理参数（M8.3）。
//
// States：要清理的任务状态白名单（终态居多，例如 succeeded / failed / canceled /
// timeout / draft）。空切片视为 noop。
// IncludeInstances：是否同步删除关联的 task_run 实例（按业务 task_id）。
type BulkCleanReq struct {
	States           []string `json:"states"`
	IncludeInstances bool     `json:"include_instances"`
	Operator         string   `json:"-"`
}

// BulkCleanResp 一键清理结果。
type BulkCleanResp struct {
	DeletedTasks int64 `json:"deleted_tasks"`
	DeletedRuns  int64 `json:"deleted_runs"`
}

// BulkClean M8.3：按状态批量清理独立任务（group_id=0）。
func (s *ConsoleTaskService) BulkClean(ctx context.Context, req *BulkCleanReq) (*BulkCleanResp, error) {
	if req == nil {
		return &BulkCleanResp{}, nil
	}
	dt, dr, err := s.uc.BulkClean(ctx, req.States, req.IncludeInstances, req.Operator)
	if err != nil {
		return nil, err
	}
	return &BulkCleanResp{DeletedTasks: dt, DeletedRuns: dr}, nil
}

// ListRunsResp run 列表
type ListRunsResp struct {
	List  []*data.TaskRun `json:"list"`
	Total int64           `json:"total"`
}

func (s *ConsoleTaskService) Runs(ctx context.Context, taskID string) (*ListRunsResp, error) {
	list, err := s.uc.ListRuns(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return &ListRunsResp{List: list, Total: int64(len(list))}, nil
}
