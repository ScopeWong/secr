package biz

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// Task 业务错误
var (
	ErrTaskNotFound        = errors.New("task.not_found")
	ErrTaskInvalidState    = errors.New("task.invalid_state")
	ErrTaskNoAvailableNode = errors.New("task.no_available_node")
	ErrTaskTargetNodeBad   = errors.New("task.target_node_bad")
	ErrTaskCmdRequired     = errors.New("task.cmd_required")
	ErrTaskNameRequired    = errors.New("task.name_required")
	ErrTaskCallbackBad     = errors.New("task.callback_invalid")
	ErrTaskNamespaceReq    = errors.New("task.namespace_required")
	ErrTaskMetadataBad     = errors.New("task.metadata_invalid")
	ErrTaskMetadataTooLong = errors.New("task.metadata_too_long")
	// ErrTaskDispatchUnsupported 未装配流式下发通道（dispatcher=nil），无法下发控制指令。
	ErrTaskDispatchUnsupported = errors.New("task.dispatch_unsupported")
)

// CreateTaskRequest 创建任务参数
type CreateTaskRequest struct {
	Name         string
	Cmd          string
	CPULimit     int32
	MemLimitMB   int32
	TimeoutSec   int32
	TargetMode   string
	TargetNodeID string
	NamespaceID  int64 // 0 表示不限定命名空间（兼容旧逻辑）
	GroupID      int64 // 0 表示独立任务；>0 表示归属任务组（创建即为 draft）
	Draft        bool  // true 表示仅落库为 draft，不立即调度
	Operator     string

	// M4：终态回调（旧字段，兼容老路径；新接口请走 Callbacks 字段）
	CallbackURL  string
	CallbackAuth string // ""(none) | bearer | basic
	CallbackCred string

	// M10：回调模式扩展（http / mysql；空字符串按 http 兼容）
	CallbackMode     string
	CallbackMySQLDSN string
	CallbackMySQLSQL string

	// M6：任务元数据（JSON 字符串；上限由全局配置 task_metadata_max_bytes 控制）
	Metadata string

	// M11：回调方式（hook）。每项支持两种来源：
	//   - HookID > 0  ：直接复用既有 hook
	//   - HookID = 0  ：以 Name + Type + (HTTP/MySQL) 临时创建（走 hash 去重，命中则复用）
	// 同一任务可绑定多个 hook；hookUC 为 nil 时整段忽略。
	Callbacks []CallbackConfigInput
}

// CallbackConfigInput Create/Update 时携带的单条回调配置
type CallbackConfigInput struct {
	HookID int64
	Name   string
	Type   string // http | mysql
	HTTP   *HookHTTPConfig
	MySQL  *HookMySQLConfig
}

// TaskExecResult Agent 上报的执行结果
type TaskExecResult struct {
	TaskID     string
	NodeID     string
	State      string // succeeded / failed / canceled / timeout
	ExitCode   int32
	StdoutTail string
	StderrTail string
	// M9：Agent 节点本地日志文件绝对路径（任务执行时落盘）
	StdoutPath string
	StderrPath string
	StartedAt  *time.Time
	FinishedAt *time.Time
	// 终态时由 agent 合并后回填的最终 metadata（JSON object 字符串）。
	// 为空 / 非合法 JSON object / 超过 task_metadata_max_bytes 时跳过 task.metadata 写库（仅记审计）。
	Metadata string
}

// AlertTrigger 用于在 task 终态时触发告警（最小依赖：注入函数即可）
type AlertTrigger func(ctx context.Context, a *Alert) error

// TaskUsecase 任务用例
type TaskUsecase struct {
	tasks     *data.TaskRepo
	runs      *data.TaskRunRepo
	nodes     *data.NodeRepo
	sched     *Recommender
	audit     *audit.Recorder
	callback  *CallbackDispatcher
	alertFn   AlertTrigger
	now       func() time.Time
	maxTail   int // stdout/stderr tail 截断字节数
	asyncSend bool

	// 通过构造函数显式注入；wire 自动绑定具体实现：
	//   - nsBinding: *NamespaceUsecase 实现 NamespaceBindingProvider
	//   - groupGW:   *TaskGroupUsecase 实现 TaskGroupGateway（与之配对的反向接口
	//                TaskScheduler 由本 *TaskUsecase 实现，wire.Bind 完成绑定）
	//   - cfg:       *GlobalConfigUsecase 实现 ConfigProvider
	//   - dispatcher: 流式下发器（service 适配 SubscriberHub），nil 时降级为
	//                 "调度成功但不主动 push"，仅 D3 路径上 agent 主动拉取生效；
	//                 生产装配链由 wire 末尾通过 SetDispatcher 闭环（避免反向 import）。
	// 任意字段为 nil 表示该能力降级（命名空间任务调度报 ErrNamespaceNotFound、组级
	// 钳制/终态聚合跳过、metadata 上限走 DefaultTaskMetadataMaxBytes）。
	nsBinding  NamespaceBindingProvider
	groupGW    TaskGroupGateway
	acp        AgentConfigProvider
	dispatcher TaskDispatcher

	// M11：回调方式（hook）相关；用于按 binding 表分发回调。
	//   - hookUC 为 nil 时整个 hook 通道降级（保留旧 task.CallbackURL 内联回调路径）
	hookUC *CallbackHookUsecase
}

// NewTaskUsecase 构造（callback / alertFn / nsBinding / groupGW / cfg / hookUC 均可为 nil）。
//
// 注意：groupGW 用于消除 TaskUsecase ↔ TaskGroupUsecase 循环依赖：
//   - TaskUsecase 仅依赖 TaskGroupGateway 接口（轻量，子任务终态时回调 + 取组限额）
//   - TaskGroupUsecase 反向依赖 TaskScheduler 接口（由 *TaskUsecase 实现）
//
// wire 通过 wire.Bind 自动完成接口与具体类型的绑定。
func NewTaskUsecase(t *data.TaskRepo, r *data.TaskRunRepo, n *data.NodeRepo, s *Recommender,
	ar *audit.Recorder, cb *CallbackDispatcher, alertFn AlertTrigger,
	nsBinding NamespaceBindingProvider, groupGW TaskGroupGateway, acp AgentConfigProvider,
	hookUC *CallbackHookUsecase) *TaskUsecase {
	return &TaskUsecase{
		tasks:     t,
		runs:      r,
		nodes:     n,
		sched:     s,
		audit:     ar,
		callback:  cb,
		alertFn:   alertFn,
		now:       time.Now,
		maxTail:   4096,
		asyncSend: true,
		nsBinding: nsBinding,
		groupGW:   groupGW,
		acp:       acp,
		hookUC:    hookUC,
	}
}

// SetAsyncSend 测试时关掉，方便同步断言
func (uc *TaskUsecase) SetAsyncSend(v bool) { uc.asyncSend = v }

// SetGroupGateway wire 装配阶段使用：解决 TaskUsecase ↔ TaskGroupUsecase 反向依赖
// 时的初始化顺序问题。生产代码不应在运行期调用此方法。
//
// 设计权衡：尽管 wire.Bind 能完成接口绑定，但 *TaskGroupUsecase 自身又持有
// TaskScheduler（即 *TaskUsecase），构造参数互相依赖会让 wire 报循环。把组网关
// 改为"先构造 TaskUsecase（groupGW=nil）→ 再构造 TaskGroupUsecase（持有 TaskUsecase
// 作为 TaskScheduler）→ 最后回填 groupGW"是 wire 推荐的标准解法。
func (uc *TaskUsecase) SetGroupGateway(gw TaskGroupGateway) {
	uc.groupGW = gw
}

// SetDispatcher wire 装配末尾使用：把流式下发器（agentsrv.SubscriberHub +
// service.AgentService 适配）注入。延后注入的原因与 SetGroupGateway 一致——
// dispatcher 实现位于 server 层，依赖 service.AgentService；TaskUsecase 又被
// AgentService 间接持有，构造期无法同时存在。
func (uc *TaskUsecase) SetDispatcher(d TaskDispatcher) {
	uc.dispatcher = d
}

// effectiveMetadataMax 当前生效上限
func (uc *TaskUsecase) effectiveMetadataMax(ctx context.Context) int32 {
	if uc.acp != nil {
		if v := uc.acp.TaskMetadataMaxBytes(ctx); v > 0 {
			return v
		}
	}
	return DefaultTaskMetadataMaxBytes
}

// Create 创建并立即调度（成功返回已经 scheduled 的 Task）
// 当 req.Draft 或 req.GroupID > 0 时，仅落库为 draft，不调度
func (uc *TaskUsecase) Create(ctx context.Context, req *CreateTaskRequest) (*data.Task, error) {
	if req == nil {
		return nil, ErrInvalidParam
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, ErrTaskNameRequired
	}
	if strings.TrimSpace(req.Cmd) == "" {
		return nil, ErrTaskCmdRequired
	}
	mode := req.TargetMode
	if mode == "" {
		mode = data.TargetModeAuto
	}
	if mode != data.TargetModeAuto && mode != data.TargetModeManual {
		return nil, ErrInvalidParam
	}
	// 校验回调参数
	if req.CallbackURL != "" {
		if !strings.HasPrefix(req.CallbackURL, "http://") &&
			!strings.HasPrefix(req.CallbackURL, "https://") {
			return nil, ErrTaskCallbackBad
		}
		switch req.CallbackAuth {
		case data.CallbackAuthNone, data.CallbackAuthBearer, data.CallbackAuthBasic:
		default:
			return nil, ErrTaskCallbackBad
		}
	}
	// 校验 callback mode（M10）：仅允许 ""(=http) / http / mysql
	cbMode := strings.TrimSpace(req.CallbackMode)
	switch cbMode {
	case "", data.CallbackModeHTTP, data.CallbackModeMySQL:
	default:
		return nil, ErrTaskCallbackBad
	}
	if cbMode == data.CallbackModeMySQL {
		// MySQL 模式必须同时提供 dsn + sql；DSN 走 driver 解析、不在这里做格式校验
		if strings.TrimSpace(req.CallbackMySQLDSN) == "" || strings.TrimSpace(req.CallbackMySQLSQL) == "" {
			return nil, ErrTaskCallbackBad
		}
	}

	// 校验 metadata：必须为合法 JSON object（或为空字符串），且字节数受限
	metadata := strings.TrimSpace(req.Metadata)
	if metadata != "" {
		if int32(len(metadata)) > uc.effectiveMetadataMax(ctx) {
			return nil, ErrTaskMetadataTooLong
		}
		if !isJSONObject(metadata) {
			return nil, ErrTaskMetadataBad
		}
	}

	// draft 模式：归属任务组、或显式指定 draft，落库不调度
	asDraft := req.Draft || req.GroupID > 0

	// 命名空间限定：解析允许的节点 ID 集合（仅非 draft 时立即调度需要）
	var nsAllowed []int64
	if !asDraft && req.NamespaceID > 0 {
		if uc.nsBinding == nil {
			return nil, ErrNamespaceNotFound
		}
		ids, exists, err := uc.nsBinding.BindingNodeIDs(ctx, req.NamespaceID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNamespaceNotFound
		}
		nsAllowed = ids
	}

	now := uc.now()
	t := &data.Task{
		TaskID:       "task-" + uuid.NewString(),
		Name:         req.Name,
		Cmd:          req.Cmd,
		CPULimit:     req.CPULimit,
		MemLimitMB:   req.MemLimitMB,
		TimeoutSec:   req.TimeoutSec,
		TargetMode:   mode,
		TargetNodeID: req.TargetNodeID,
		NamespaceID:  req.NamespaceID,
		GroupID:      req.GroupID,
		Operator:     req.Operator,
		CallbackURL:  req.CallbackURL,
		CallbackAuth: req.CallbackAuth,
		CallbackCred: req.CallbackCred,
		// M10：MySQL 回调模式
		CallbackMode:     cbMode,
		CallbackMySQLDSN: strings.TrimSpace(req.CallbackMySQLDSN),
		CallbackMySQLSQL: req.CallbackMySQLSQL,
		Metadata:         metadata,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	if asDraft {
		t.State = data.TaskStateDraft
		if err := uc.tasks.Create(ctx, t); err != nil {
			return nil, err
		}
		if err := uc.resolveAndBindCallbacks(ctx, t.TaskID, req.Operator, req.Callbacks); err != nil {
			return nil, err
		}
		_ = uc.audit.Record(ctx, req.Operator, audit.ActionTaskCreate, audit.TargetTask, t.TaskID,
			map[string]any{
				"name":         t.Name,
				"task_id":      t.TaskID,
				"draft":        true,
				"group_id":     t.GroupID,
				"namespace_id": t.NamespaceID,
				"target_mode":  t.TargetMode,
				"cpu_limit":    t.CPULimit,
				"mem_limit_mb": t.MemLimitMB,
				"timeout_sec":  t.TimeoutSec,
				"hooks":        len(req.Callbacks),
			})
		return t, nil
	}

	// 调度
	var picked *data.Node
	var err error
	if mode == data.TargetModeManual {
		picked, err = uc.sched.PickManual(ctx, req.TargetNodeID)
		if err != nil {
			return nil, err
		}
		if picked == nil {
			return nil, ErrTaskTargetNodeBad
		}
		// 如果限定命名空间，校验该节点在绑定列表
		if req.NamespaceID > 0 {
			ok := false
			for _, id := range nsAllowed {
				if id == picked.ID {
					ok = true
					break
				}
			}
			if !ok {
				return nil, ErrTaskTargetNodeBad
			}
		}
	} else {
		if req.NamespaceID > 0 {
			picked, err = uc.sched.PickAutoIn(ctx, nsAllowed)
		} else {
			picked, err = uc.sched.PickAuto(ctx)
		}
		if err != nil {
			return nil, err
		}
		if picked == nil {
			return nil, ErrTaskNoAvailableNode
		}
	}

	t.ScheduledNodeID = picked.NodeID
	t.State = data.TaskStateScheduled
	if err := uc.tasks.Create(ctx, t); err != nil {
		return nil, err
	}
	if err := uc.resolveAndBindCallbacks(ctx, t.TaskID, req.Operator, req.Callbacks); err != nil {
		return nil, err
	}
	_ = uc.audit.Record(ctx, req.Operator, audit.ActionTaskCreate, audit.TargetTask, t.TaskID,
		map[string]any{
			"name":         t.Name,
			"task_id":      t.TaskID,
			"node_id":      picked.NodeID,
			"node_ip":      picked.IP,
			"hostname":     picked.Hostname,
			"mode":         mode,
			"namespace_id": t.NamespaceID,
			"group_id":     t.GroupID,
			"cpu_limit":    t.CPULimit,
			"mem_limit_mb": t.MemLimitMB,
			"timeout_sec":  t.TimeoutSec,
			"callback":     t.CallbackURL != "",
			"hooks":        len(req.Callbacks),
		})
	// PR-Subscribe：调度成功后立即通过 dispatcher 通知 hub 拉 push（D2=B 在线检查 +
	// D3=A 走 FetchPendingForNode 的 CAS scheduled→running 仍生效）。
	uc.notifyDispatcher(ctx, picked.NodeID)
	return t, nil
}

// SubmitDraft 把单个 draft 任务提交：执行调度并切换到 scheduled
// 用于"未提交任务"页或任务组单条手动提交
func (uc *TaskUsecase) SubmitDraft(ctx context.Context, id int64, operator string,
	overrideNamespaceID *int64) (*data.Task, error) {
	t, err := uc.tasks.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrTaskNotFound
	}
	if t.State != data.TaskStateDraft {
		return nil, ErrTaskInvalidState
	}
	// 命名空间继承（任务组 submit 时统一覆盖）
	nsID := t.NamespaceID
	if overrideNamespaceID != nil {
		nsID = *overrideNamespaceID
	}
	var nsAllowed []int64
	if nsID > 0 {
		if uc.nsBinding == nil {
			return nil, ErrNamespaceNotFound
		}
		ids, exists, err := uc.nsBinding.BindingNodeIDs(ctx, nsID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNamespaceNotFound
		}
		nsAllowed = ids
	}

	mode := t.TargetMode
	var picked *data.Node
	if mode == data.TargetModeManual {
		picked, err = uc.sched.PickManual(ctx, t.TargetNodeID)
		if err != nil {
			return nil, err
		}
		if picked == nil {
			return nil, ErrTaskTargetNodeBad
		}
		if nsID > 0 {
			ok := false
			for _, id := range nsAllowed {
				if id == picked.ID {
					ok = true
					break
				}
			}
			if !ok {
				return nil, ErrTaskTargetNodeBad
			}
		}
	} else {
		if nsID > 0 {
			picked, err = uc.sched.PickAutoIn(ctx, nsAllowed)
		} else {
			picked, err = uc.sched.PickAuto(ctx)
		}
		if err != nil {
			return nil, err
		}
		if picked == nil {
			return nil, ErrTaskNoAvailableNode
		}
	}

	now := uc.now()
	// 任务组级资源钳制：子任务请求大于组限时，降到 min(task, group)
	cpuLim, memLim := t.CPULimit, t.MemLimitMB
	if t.GroupID > 0 && uc.groupGW != nil {
		gCPU, gMem := uc.groupGW.Limits(ctx, t.GroupID)
		cpuLim, memLim = clampLimit(cpuLim, gCPU), clampLimit(memLim, gMem)
	}
	ok, err := uc.tasks.UpdateState(ctx, t.ID, data.TaskStateScheduled,
		[]string{data.TaskStateDraft},
		map[string]any{
			"scheduled_node_id": picked.NodeID,
			"namespace_id":      nsID,
			"cpu_limit":         cpuLim,
			"mem_limit_mb":      memLim,
			"updated_at":        now,
		})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrTaskInvalidState
	}
	t.State = data.TaskStateScheduled
	t.ScheduledNodeID = picked.NodeID
	t.CPULimit = cpuLim
	t.MemLimitMB = memLim
	t.NamespaceID = nsID
	_ = uc.audit.Record(ctx, operator, audit.ActionTaskCreate, audit.TargetTask, t.TaskID,
		map[string]any{
			"submit_draft": true,
			"task_id":      t.TaskID,
			"node_id":      picked.NodeID,
			"node_ip":      picked.IP,
			"hostname":     picked.Hostname,
			"namespace_id": nsID,
			"group_id":     t.GroupID,
			"cpu_limit":    cpuLim,
			"mem_limit_mb": memLim,
			"timeout_sec":  t.TimeoutSec,
		})
	// PR-Subscribe：通知 dispatcher 拉 push 该节点 pending 任务
	uc.notifyDispatcher(ctx, picked.NodeID)
	return t, nil
}

// DeleteDraft 删除一个 draft 任务（仅 draft 状态可删）
func (uc *TaskUsecase) DeleteDraft(ctx context.Context, id int64, operator string) error {
	t, err := uc.tasks.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if t == nil {
		return ErrTaskNotFound
	}
	if t.State != data.TaskStateDraft {
		return ErrTaskInvalidState
	}
	if err := uc.tasks.DeleteByID(ctx, id); err != nil {
		return err
	}
	// 级联清理 hook binding（hookUC 为 nil 时 noop）
	if uc.hookUC != nil {
		_, _ = uc.hookUC.DeleteBindingsByTaskID(ctx, t.TaskID)
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionTaskCancel, audit.TargetTask, t.TaskID,
		map[string]any{
			"task_id":      t.TaskID,
			"draft_delete": true,
			"group_id":     t.GroupID,
			"namespace_id": t.NamespaceID,
		})
	return nil
}

// BulkClean 按状态批量清理"独立任务"（M8.3 一键清理）。
//
// 设计要点：
//   - 仅作用于 group_id=0 的独立任务；任务组下的子任务由组管理页负责。
//   - states 白名单由前端勾选，常见组合：终态任务（succeeded / failed / canceled / timeout）
//     与 draft；运行中状态（pending / scheduled / running）一般不应允许清理，
//     由前端 UI 限制；biz 层不强校验状态合法性以保留灵活性。
//   - includeInstances=true 时级联删除 task_runs（按业务 task_id 列表批量）。
//   - 删除后逐条做 hook binding 级联清理 + 一条聚合审计日志。
//   - 全程不在事务内：清理操作允许部分成功，避免大批量回滚导致前端体验差；
//     返回值反映实际删除数。
//
// 返回：
//   - deletedTasks: 实际删除的任务条数
//   - deletedRuns:  级联删除的 task_run 条数（includeInstances=false 时恒为 0）
func (uc *TaskUsecase) BulkClean(ctx context.Context, states []string, includeInstances bool, operator string) (deletedTasks int64, deletedRuns int64, err error) {
	if len(states) == 0 {
		return 0, 0, nil
	}
	deleted, err := uc.tasks.BulkDeleteByStates(ctx, states)
	if err != nil {
		return 0, 0, err
	}
	if len(deleted) == 0 {
		return 0, 0, nil
	}
	deletedTasks = int64(len(deleted))

	// 级联清理 hook binding（hookUC 为 nil 时整体 noop）
	if uc.hookUC != nil {
		for _, t := range deleted {
			_, _ = uc.hookUC.DeleteBindingsByTaskID(ctx, t.TaskID)
		}
	}

	// 级联 task_runs：按业务 task_id 批量删除
	if includeInstances && uc.runs != nil {
		taskIDs := make([]string, 0, len(deleted))
		for _, t := range deleted {
			taskIDs = append(taskIDs, t.TaskID)
		}
		if n, e := uc.runs.DeleteRunsByTaskIDs(ctx, taskIDs); e == nil {
			deletedRuns = n
		}
	}

	// 聚合审计：单条记录全部被删任务的关键属性，detail 控制在合理体积内
	taskIDList := make([]string, 0, len(deleted))
	for _, t := range deleted {
		taskIDList = append(taskIDList, t.TaskID)
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionTaskCancel, audit.TargetTask, "bulk_clean",
		map[string]any{
			"states":            states,
			"include_instances": includeInstances,
			"deleted_tasks":     deletedTasks,
			"deleted_runs":      deletedRuns,
			"task_ids":          taskIDList,
		})
	return deletedTasks, deletedRuns, nil
}

// Get 获取详情
func (uc *TaskUsecase) Get(ctx context.Context, id int64) (*data.Task, error) {
	t, err := uc.tasks.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrTaskNotFound
	}
	return t, nil
}

// List 列表
func (uc *TaskUsecase) List(ctx context.Context, f data.TaskListFilter) ([]*data.Task, int64, error) {
	return uc.tasks.List(ctx, f)
}

// Cancel 取消
func (uc *TaskUsecase) Cancel(ctx context.Context, id int64, operator string) error {
	t, err := uc.tasks.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if t == nil {
		return ErrTaskNotFound
	}
	if data.IsTerminal(t.State) {
		return ErrTaskInvalidState
	}
	now := uc.now()
	ok, err := uc.tasks.UpdateState(ctx, t.ID, data.TaskStateCanceled,
		[]string{data.TaskStatePending, data.TaskStateScheduled, data.TaskStateRunning},
		map[string]any{"finished_at": &now})
	if err != nil {
		return err
	}
	if !ok {
		return ErrTaskInvalidState
	}
	var nodeIP, hostname string
	if t.ScheduledNodeID != "" {
		if n, e := uc.nodes.FindByNodeID(ctx, t.ScheduledNodeID); e == nil && n != nil {
			nodeIP = n.IP
			hostname = n.Hostname
		}
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionTaskCancel, audit.TargetTask, t.TaskID,
		map[string]any{
			"task_id":      t.TaskID,
			"node_id":      t.ScheduledNodeID,
			"node_ip":      nodeIP,
			"hostname":     hostname,
			"namespace_id": t.NamespaceID,
			"group_id":     t.GroupID,
			"prev_state":   t.State,
		})

	// 取消也是终态，触发回调
	t.State = data.TaskStateCanceled
	t.FinishedAt = &now
	uc.fireTerminalSideEffects(ctx, t)
	return nil
}

// Suspend 挂起任务：把指令下发给运行节点，agent 对进程发 SIGSTOP。
//
// 只允许 scheduled/running 两个状态：scheduled 表示已下发但 agent 可能还没 fork 进程，
// agent 侧按"待启动即标记挂起"处理（进程起来后立即 STOP，或直接推迟启动）。
//
// 顺序很重要：**先下发、后改状态**——下发失败（节点离线 / 队列满）直接返回错误，
// 库里状态保持不变，避免出现"显示已挂起、进程还在跑"。
func (uc *TaskUsecase) Suspend(ctx context.Context, taskID string, runID int64, operator, reason, level string) error {
	return uc.control(ctx, taskID, runID, operator, reason, level, true)
}

// Kill 终止任务进程：下发 kill 指令（service→SIGTERM / system→SIGKILL），不改任务状态。
//
// 与 Cancel 的区别：Cancel 是业务取消（置 canceled + ctx 取消）；Kill 只让进程退出，
// 状态交给 agent 上报收敛——SIGTERM 后服务可能还要几秒优雅退出，过早判终态会失真。
func (uc *TaskUsecase) Kill(ctx context.Context, taskID string, runID int64, operator, reason, level string) error {
	if taskID == "" {
		return ErrTaskNotFound
	}
	if reason == "" {
		reason = "USER_KILL"
	}
	t, err := uc.tasks.FindByTaskID(ctx, taskID)
	if err != nil {
		return err
	}
	if t == nil {
		return ErrTaskNotFound
	}
	if t.State != data.TaskStateScheduled && t.State != data.TaskStateRunning && t.State != data.TaskStateSuspended {
		return ErrTaskInvalidState
	}
	if uc.dispatcher == nil {
		return ErrTaskDispatchUnsupported
	}
	if t.ScheduledNodeID == "" {
		return ErrTaskNoAvailableNode
	}
	level = NormalizeControlLevel(level)
	if err := uc.dispatcher.PushTaskControl(ctx, t.ScheduledNodeID, t.TaskID, runID, "kill", reason, level); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionTaskKill, audit.TargetTask, t.TaskID,
		map[string]any{
			"task_id":      t.TaskID,
			"node_id":      t.ScheduledNodeID,
			"run_id":       runID,
			"reason":       reason,
			"level":        level,
			"prev_state":   t.State,
			"namespace_id": t.NamespaceID,
			"group_id":     t.GroupID,
		})
	return nil
}

// Resume 恢复任务：下发 resume 指令，agent 对进程发 SIGCONT。
func (uc *TaskUsecase) Resume(ctx context.Context, taskID string, runID int64, operator, reason, level string) error {
	return uc.control(ctx, taskID, runID, operator, reason, level, false)
}

// control 挂起/恢复的公共实现。
func (uc *TaskUsecase) control(ctx context.Context, taskID string, runID int64, operator, reason, level string, suspend bool) error {
	if taskID == "" {
		return ErrTaskNotFound
	}
	if reason == "" {
		if suspend {
			reason = "USER_SUSPEND"
		} else {
			reason = "USER_RESUME"
		}
	}
	t, err := uc.tasks.FindByTaskID(ctx, taskID)
	if err != nil {
		return err
	}
	if t == nil {
		return ErrTaskNotFound
	}

	var (
		action    = "suspend"
		toState   = data.TaskStateSuspended
		fromState = []string{data.TaskStateScheduled, data.TaskStateRunning}
		auditAct  = audit.ActionTaskSuspend
	)
	if !suspend {
		action = "resume"
		toState = data.TaskStateRunning
		fromState = []string{data.TaskStateSuspended}
		auditAct = audit.ActionTaskResume
	}
	if t.State != fromState[0] && (len(fromState) == 1 || t.State != fromState[1]) {
		return ErrTaskInvalidState
	}
	if uc.dispatcher == nil {
		return ErrTaskDispatchUnsupported
	}
	if t.ScheduledNodeID == "" {
		return ErrTaskNoAvailableNode
	}
	level = NormalizeControlLevel(level)
	if err := uc.dispatcher.PushTaskControl(ctx, t.ScheduledNodeID, t.TaskID, runID, action, reason, level); err != nil {
		return err
	}

	now := uc.now()
	fields := map[string]any{"updated_at": now}
	if suspend {
		// 挂起不是终态：不写 finished_at，保留 started_at 供恢复后继续计时。
		fields["state"] = data.TaskStateSuspended
	} else {
		fields["state"] = data.TaskStateRunning
	}
	ok, err := uc.tasks.UpdateState(ctx, t.ID, toState, fromState, fields)
	if err != nil {
		return err
	}
	if !ok {
		return ErrTaskInvalidState
	}
	t.State = toState
	_ = uc.audit.Record(ctx, operator, auditAct, audit.TargetTask, t.TaskID,
		map[string]any{
			"task_id":      t.TaskID,
			"node_id":      t.ScheduledNodeID,
			"run_id":       runID,
			"reason":       reason,
			"level":        level,
			"prev_state":   fromState[0],
			"namespace_id": t.NamespaceID,
			"group_id":     t.GroupID,
		})
	return nil
}

// Rerun 基于已结束的任务重跑：保留参数 + 重新调度 + 复用 task_id（新 run）
// 简化策略：仅当当前 task 处于终态才允许；rerun 后任务状态回到 scheduled
func (uc *TaskUsecase) Rerun(ctx context.Context, id int64, operator string) (*data.Task, error) {
	t, err := uc.tasks.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrTaskNotFound
	}
	if !data.IsTerminal(t.State) {
		return nil, ErrTaskInvalidState
	}

	var picked *data.Node
	if t.TargetMode == data.TargetModeManual {
		picked, err = uc.sched.PickManual(ctx, t.TargetNodeID)
		if err != nil {
			return nil, err
		}
		if picked == nil {
			return nil, ErrTaskTargetNodeBad
		}
	} else {
		picked, err = uc.sched.PickAuto(ctx)
		if err != nil {
			return nil, err
		}
		if picked == nil {
			return nil, ErrTaskNoAvailableNode
		}
	}

	now := uc.now()
	ok, err := uc.tasks.UpdateState(ctx, t.ID, data.TaskStateScheduled,
		[]string{data.TaskStateSucceeded, data.TaskStateFailed, data.TaskStateCanceled, data.TaskStateTimeout},
		map[string]any{
			"scheduled_node_id": picked.NodeID,
			"exit_code":         0,
			"started_at":        nil,
			"finished_at":       nil,
			"updated_at":        now,
		})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrTaskInvalidState
	}
	t.State = data.TaskStateScheduled
	t.ScheduledNodeID = picked.NodeID
	_ = uc.audit.Record(ctx, operator, audit.ActionTaskRerun, audit.TargetTask, t.TaskID,
		map[string]any{
			"task_id":      t.TaskID,
			"node_id":      picked.NodeID,
			"node_ip":      picked.IP,
			"hostname":     picked.Hostname,
			"namespace_id": t.NamespaceID,
			"group_id":     t.GroupID,
		})
	// PR-Subscribe：rerun 调度后通知 dispatcher 拉 push
	uc.notifyDispatcher(ctx, picked.NodeID)
	return t, nil
}

// notifyDispatcher 调度成功后调用：先做 D2 在线检查（避免无效 NotifyNode），
// 再调用 dispatcher.NotifyNode 让流式通道把 pending 任务拉给 agent。
//
// dispatcher 为 nil（测试 / 旧装配）时直接 noop；NotifyNode 内部异常由实现侧
// 自己 swallow，不冒泡到调用方（任务已落 scheduled，不希望因为推送失败回滚）。
func (uc *TaskUsecase) notifyDispatcher(ctx context.Context, nodeID string) {
	if uc.dispatcher == nil || nodeID == "" {
		return
	}
	// D2=B：流不在线时不做 push（任务保持 scheduled，等节点重连后由 D3 路径补救）
	if !uc.dispatcher.IsNodeOnline(nodeID) {
		return
	}
	uc.dispatcher.NotifyNode(ctx, nodeID)
}

// FetchPendingForNode Agent 通过心跳/拉取调用：获取要下发的任务
func (uc *TaskUsecase) FetchPendingForNode(ctx context.Context, nodeID string, limit int) ([]*PendingTask, error) {
	if nodeID == "" {
		return nil, ErrInvalidParam
	}
	tasks, err := uc.tasks.FetchPendingForNode(ctx, nodeID, limit)
	if err != nil {
		return nil, err
	}
	var out []*PendingTask
	now := uc.now()
	for _, t := range tasks {
		ok, err := uc.tasks.UpdateState(ctx, t.ID, data.TaskStateRunning,
			[]string{data.TaskStateScheduled},
			map[string]any{"started_at": &now})
		if err != nil || !ok {
			continue
		}
		run := &data.TaskRun{
			TaskID:      t.TaskID,
			NodeID:      nodeID,
			NamespaceID: t.NamespaceID,
			GroupID:     t.GroupID,
			Source:      sourceOfTask(t),
			State:       data.TaskStateRunning,
			StartedAt:   &now,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := uc.runs.Create(ctx, run); err != nil {
			continue
		}
		_ = uc.nodes.IncRunningTasks(ctx, nodeID, 1)
		out = append(out, &PendingTask{Task: t, RunID: run.ID})
	}
	return out, nil
}

// PendingTask 给 Agent 下发的载荷
type PendingTask struct {
	Task  *data.Task
	RunID int64
}

// ReportRunResult Agent 上报执行结果（终态）
func (uc *TaskUsecase) ReportRunResult(ctx context.Context, runID int64, res *TaskExecResult) error {
	if res == nil || res.TaskID == "" {
		return ErrInvalidParam
	}
	switch res.State {
	case data.TaskStateSucceeded, data.TaskStateFailed, data.TaskStateCanceled, data.TaskStateTimeout:
	default:
		return ErrTaskInvalidState
	}
	t, err := uc.tasks.FindByTaskID(ctx, res.TaskID)
	if err != nil {
		return err
	}
	if t == nil {
		return ErrTaskNotFound
	}

	var run *data.TaskRun
	if runID > 0 {
		run = &data.TaskRun{ID: runID}
	} else {
		run, err = uc.runs.FindLatestByTaskID(ctx, res.TaskID)
		if err != nil {
			return err
		}
	}

	now := uc.now()
	finished := res.FinishedAt
	if finished == nil {
		finished = &now
	}

	stdoutTail := truncateTail(res.StdoutTail, uc.maxTail)
	stderrTail := truncateTail(res.StderrTail, uc.maxTail)

	if run != nil {
		updates := map[string]any{
			"exit_code":   res.ExitCode,
			"stdout_tail": stdoutTail,
			"stderr_tail": stderrTail,
			"finished_at": finished,
		}
		// M9：日志文件路径如有则一并写入（复用现有 stdout_url/stderr_url 列）
		if res.StdoutPath != "" {
			updates["stdout_url"] = res.StdoutPath
		}
		if res.StderrPath != "" {
			updates["stderr_url"] = res.StderrPath
		}
		_, _ = uc.runs.UpdateState(ctx, run.ID, res.State,
			[]string{data.TaskStateRunning, data.TaskStateScheduled},
			updates)
	}

	ok, err := uc.tasks.UpdateState(ctx, t.ID, res.State,
		[]string{data.TaskStateRunning, data.TaskStateScheduled},
		buildTaskTerminalUpdates(res, finished))
	if err != nil {
		return err
	}
	if t.ScheduledNodeID != "" {
		_ = uc.nodes.IncRunningTasks(ctx, t.ScheduledNodeID, -1)
	}
	if !ok {
		// 任务已被取消等：不视为错误，但取消的回调已在 Cancel 路径触发
		return nil
	}
	// 反查节点 IP，便于审计追溯
	var nodeIP, hostname string
	if t.ScheduledNodeID != "" {
		if n, e := uc.nodes.FindByNodeID(ctx, t.ScheduledNodeID); e == nil && n != nil {
			nodeIP = n.IP
			hostname = n.Hostname
		}
	}
	var effectiveRunID int64 = runID
	if run != nil {
		effectiveRunID = run.ID
	}
	_ = uc.audit.Record(ctx, "system", audit.ActionTaskFinish, audit.TargetTask, t.TaskID,
		map[string]any{
			"task_id":      t.TaskID,
			"run_id":       effectiveRunID,
			"node_id":      t.ScheduledNodeID,
			"node_ip":      nodeIP,
			"hostname":     hostname,
			"namespace_id": t.NamespaceID,
			"group_id":     t.GroupID,
			"state":        res.State,
			"exit_code":    res.ExitCode,
		})

	t.State = res.State
	t.ExitCode = res.ExitCode
	t.FinishedAt = finished
	uc.fireTerminalSideEffects(ctx, t)

	// 任务组完成态推进：若该子任务隶属任务组，则触发可能的组终态聚合
	if t.GroupID > 0 && uc.groupGW != nil {
		uc.groupGW.MaybeFinalize(ctx, t.GroupID)
	}
	return nil
}

// fireTerminalSideEffects 终态副作用：回调 + 失败/超时告警
func (uc *TaskUsecase) fireTerminalSideEffects(ctx context.Context, t *data.Task) {
	uc.fireTerminalSideEffectsWithReason(ctx, t, "")
}

// fireTerminalSideEffectsWithReason 终态副作用变体：reason 用于 dispatch_failed 等需要附带原因的场景
func (uc *TaskUsecase) fireTerminalSideEffectsWithReason(ctx context.Context, t *data.Task, reason string) {
	// 回调
	if uc.callback != nil {
		p := uc.buildCallbackPayload(ctx, t)
		// 用解耦的 ctx，避免请求 ctx 取消导致回调流程中断
		bgCtx := context.Background()

		// 1) 旧路径：task 自身携带 CallbackURL / MySQL 字段时仍走原逻辑
		if t.CallbackURL != "" || strings.TrimSpace(t.CallbackMySQLSQL) != "" {
			if uc.asyncSend {
				go uc.callback.Send(bgCtx, t, p)
			} else {
				uc.callback.Send(bgCtx, t, p)
			}
		}

		// 2) 新路径：M11 hook + binding 表分发
		if uc.hookUC != nil {
			uc.dispatchHookCallbacks(bgCtx, t, p)
		}
	}

	// 失败 / 超时告警
	if uc.alertFn != nil {
		baseMsg := "task_id=" + t.TaskID + " node=" + t.ScheduledNodeID
		if reason != "" {
			baseMsg += " reason=" + reason
		}
		switch t.State {
		case data.TaskStateFailed:
			// dispatch_failed 是 failed 终态的细分场景，由 MarkDispatchFailedForNode 透传 reason 来识别
			eventType := data.AlertEventTaskFailed
			titlePrefix := "Task failed: "
			if reason != "" && strings.HasPrefix(reason, "dispatch_failed") {
				eventType = data.AlertEventTaskDispatchFailed
				titlePrefix = "Task dispatch failed: "
			}
			_ = uc.alertFn(ctx, &Alert{
				EventType: eventType,
				TargetID:  t.TaskID,
				Title:     renderTemplate(titlePrefix+t.Name, t.Metadata),
				Message:   renderTemplate(baseMsg, t.Metadata),
				Severity:  "warn",
			})
		case data.TaskStateTimeout:
			_ = uc.alertFn(ctx, &Alert{
				EventType: data.AlertEventTaskTimeout,
				TargetID:  t.TaskID,
				Title:     renderTemplate("Task timeout: "+t.Name, t.Metadata),
				Message:   renderTemplate(baseMsg, t.Metadata),
				Severity:  "warn",
			})
		}
	}
}

// dispatchHookCallbacks 按 binding 表把 payload 投递给该 task 绑定的全部 hook。
//
// 任意单条 hook 失败不影响其它 hook 投递；每条独立写 CallbackLog。
// 在 asyncSend=true 时为每条 hook 起独立 goroutine（语义与旧路径保持一致）。
func (uc *TaskUsecase) dispatchHookCallbacks(ctx context.Context, t *data.Task, p *CallbackPayload) {
	hookIDs, err := uc.hookUC.ListBindingsByTaskID(ctx, t.TaskID)
	if err != nil || len(hookIDs) == 0 {
		return
	}
	hooks, err := uc.hookUC.FindByIDs(ctx, hookIDs)
	if err != nil {
		return
	}
	for _, h := range hooks {
		hh := h
		if uc.asyncSend {
			go uc.callback.SendByHook(ctx, t, hh, p)
		} else {
			uc.callback.SendByHook(ctx, t, hh, p)
		}
	}
}

// MarkDispatchFailedForNode 把节点上仍 scheduled 的任务回滚为 failed 终态。
//
// 触发场景：节点心跳超时被 Sweeper 标为 offline 后，scheduled 状态的任务再也无法被
// agent 拉取下发。需要把这类任务推入终态以触发告警 / 回调，避免长期卡死。
//
// 行为：
//   - 仅处理 state=scheduled 的任务（pending/running 不动；running 走原有路径）；
//   - CAS 推进 scheduled → failed，并写 finished_at；
//   - 对每条成功转换的任务触发 task.dispatch_failed 告警 + 终态回调；
//   - reason 写入审计日志（如 "node_offline:nodeID"），便于追溯。
//
// 返回成功转换的任务列表（用于上层日志/计数）。
func (uc *TaskUsecase) MarkDispatchFailedForNode(ctx context.Context, nodeID, reason string) ([]*data.Task, error) {
	if nodeID == "" {
		return nil, ErrInvalidParam
	}
	tasks, err := uc.tasks.FindScheduledByNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return nil, nil
	}
	now := uc.now()
	failedReason := "dispatch_failed: " + reason
	out := make([]*data.Task, 0, len(tasks))
	for _, t := range tasks {
		ok, err := uc.tasks.UpdateState(ctx, t.ID, data.TaskStateFailed,
			[]string{data.TaskStateScheduled},
			map[string]any{
				"finished_at": &now,
				"exit_code":   -1,
			})
		if err != nil || !ok {
			// 任务已被并发推进（如刚刚被 cancel），跳过
			continue
		}
		t.State = data.TaskStateFailed
		t.FinishedAt = &now
		t.ExitCode = -1

		_ = uc.audit.Record(ctx, "system", audit.ActionTaskFinish, audit.TargetTask, t.TaskID,
			map[string]any{
				"task_id":      t.TaskID,
				"node_id":      t.ScheduledNodeID,
				"namespace_id": t.NamespaceID,
				"group_id":     t.GroupID,
				"state":        data.TaskStateFailed,
				"reason":       failedReason,
			})

		uc.fireTerminalSideEffectsWithReason(ctx, t, failedReason)

		// 任务组完成态推进
		if t.GroupID > 0 && uc.groupGW != nil {
			uc.groupGW.MaybeFinalize(ctx, t.GroupID)
		}
		out = append(out, t)
	}
	return out, nil
}

// ListRuns 列出某任务的所有 run
func (uc *TaskUsecase) ListRuns(ctx context.Context, taskID string) ([]*data.TaskRun, error) {
	return uc.runs.ListByTaskID(ctx, taskID)
}

func truncateTail(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

// resolveAndBindCallbacks 解析 CallbackConfigInput 列表，按需创建/复用 hook，并写入 binding。
//
// 规则：
//   - hookUC 为 nil 直接 noop（兼容旧装配）
//   - 每条 input 二选一：
//   - HookID > 0 ：直接用该 id（不存在则报 ErrCallbackHookNotFound）
//   - HookID = 0 ：以 Name + Type + (HTTP/MySQL) 调用 CreateOrReuse 走 hash 去重
//   - 全部 input 解析完成后一次性 BindHooks（中间表去重）
//
// 返回 error 时调用方应当让整笔 Create 失败回滚（task 已落库的回滚由调用方决定；
// 这里不做事务，原因是 hook 跨 task 共享，binding 失败不应破坏 task 主表数据）。
func (uc *TaskUsecase) resolveAndBindCallbacks(ctx context.Context, taskIDStr, operator string, inputs []CallbackConfigInput) error {
	if uc.hookUC == nil || len(inputs) == 0 {
		return nil
	}
	hookIDs := make([]int64, 0, len(inputs))
	for _, in := range inputs {
		if in.HookID > 0 {
			// 校验存在
			h, err := uc.hookUC.Get(ctx, in.HookID)
			if err != nil {
				return err
			}
			hookIDs = append(hookIDs, h.ID)
			continue
		}
		// 临时创建（走 hash 去重）
		h, _, err := uc.hookUC.CreateOrReuse(ctx, &CreateHookRequest{
			Name:     in.Name,
			Type:     in.Type,
			HTTP:     in.HTTP,
			MySQL:    in.MySQL,
			Operator: operator,
		})
		if err != nil {
			return err
		}
		hookIDs = append(hookIDs, h.ID)
	}
	_, err := uc.hookUC.BindToTask(ctx, taskIDStr, hookIDs)
	return err
}

// clampLimit 用任务组级 limit 钳制子任务 limit。
// 语义：0=不限。group=0 时返回 task 原值；task=0 时返回 group 值；
// 都非 0 时返回较小者（更严格的上限优先）。
func clampLimit(taskLim, groupLim int32) int32 {
	if groupLim <= 0 {
		return taskLim
	}
	if taskLim <= 0 || groupLim < taskLim {
		return groupLim
	}
	return taskLim
}

// sourceOfTask 根据 task 是否归属任务组返回实例来源
func sourceOfTask(t *data.Task) string {
	if t == nil {
		return data.InstanceSourceTask
	}
	if t.GroupID > 0 {
		return data.InstanceSourceGroup
	}
	return data.InstanceSourceTask
}

// isJSONObject 仅判断是否合法 JSON 对象（不接受数组/字面量）
func isJSONObject(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || s[0] != '{' {
		return false
	}
	var m map[string]any
	return json.Unmarshal([]byte(s), &m) == nil
}

// parseMetadataMap 把 metadata JSON 解析为 map[string]any（顶层）；非法或为空返回 nil
func parseMetadataMap(metadata string) map[string]any {
	metadata = strings.TrimSpace(metadata)
	if metadata == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return nil
	}
	return m
}

// buildCallbackPayload 根据 task + 最新 run 组装 CallbackPayload。
//
// 设计要点：
//   - 顶层字段（task_id / state / exit_code / started_at / finished_at / duration_ms /
//     attempts / run_id / node_id / namespace_id / group_id）由 server 集中填充；
//   - metadata 仅透传 task.metadata（agent 已在终态上报前合并本地 metadata 文件），
//     **server 端不会向 metadata 注入任何系统字段**，避免污染用户业务命名空间；
//   - started_at / finished_at 统一输出 RFC3339（UTC），未填则空字符串；
//   - attempts 通过 runs.ListByTaskID 计数；run_id 取最新一次 run.id。
//     run 仓库异常时静默回退（不影响主流程回调投递），attempts/run_id 保持 0。
func (uc *TaskUsecase) buildCallbackPayload(ctx context.Context, t *data.Task) *CallbackPayload {
	p := &CallbackPayload{
		TaskID:      t.TaskID,
		State:       t.State,
		ExitCode:    t.ExitCode,
		NodeID:      t.ScheduledNodeID,
		NamespaceID: t.NamespaceID,
		GroupID:     t.GroupID,
		Metadata:    parseMetadataMap(t.Metadata),
	}
	if t.StartedAt != nil {
		p.StartedAt = t.StartedAt.UTC().Format(time.RFC3339)
	}
	if t.FinishedAt != nil {
		p.FinishedAt = t.FinishedAt.UTC().Format(time.RFC3339)
	}
	if t.StartedAt != nil && t.FinishedAt != nil {
		d := t.FinishedAt.Sub(*t.StartedAt).Milliseconds()
		if d < 0 {
			d = 0
		}
		p.DurationMs = d
	}
	// attempts / run_id 来自 task_runs 表；失败时保持 0（不阻塞回调）
	if uc.runs != nil {
		if runs, err := uc.runs.ListByTaskID(ctx, t.TaskID); err == nil && len(runs) > 0 {
			p.Attempts = int32(len(runs))
			// ListByTaskID 升序返回，最新 run 即末尾元素
			p.RunID = runs[len(runs)-1].ID
		}
	}
	return p
}

// buildTaskTerminalUpdates 组装任务终态写库的字段集。
//
// metadata 处理（需求 D）：
//   - agent 已在本地把"任务原 metadata"与"task_metadata_path_template 文件内容"做浅合并后随
//     TaskReportReq.metadata 上报；server 端**不做大小校验、不再二次合并**，仅在内容是合法
//     JSON object 字符串时直接写库覆盖 task.metadata。
//   - 内容为空 / 非合法 JSON / 非 JSON object（如数组、标量）时跳过 metadata 写入，保留任务原值。
//   - 大小上限校验仅在下发链路（Create/Update）执行，详见 TaskUsecase.effectiveMetadataMax。
func buildTaskTerminalUpdates(res *TaskExecResult, finished *time.Time) map[string]any {
	updates := map[string]any{
		"exit_code":   res.ExitCode,
		"finished_at": finished,
	}
	if md := strings.TrimSpace(res.Metadata); md != "" {
		var probe map[string]any
		if err := json.Unmarshal([]byte(md), &probe); err == nil {
			updates["metadata"] = md
		}
	}
	return updates
}

// 编译期断言：*TaskUsecase 满足 TaskScheduler 接口（被 *TaskGroupUsecase 反向持有）。
var _ TaskScheduler = (*TaskUsecase)(nil)
