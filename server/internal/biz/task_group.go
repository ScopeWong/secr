package biz

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// 任务组业务错误
var (
	ErrTaskGroupNotFound     = errors.New("task_group.not_found")
	ErrTaskGroupNameRequired = errors.New("task_group.name_required")
	ErrTaskGroupInvalidState = errors.New("task_group.invalid_state")
	ErrTaskGroupEmpty        = errors.New("task_group.empty")
)

// audit action / target
const (
	ActionTaskGroupCreate   = "task_group_create"
	ActionTaskGroupUpdate   = "task_group_update"
	ActionTaskGroupDelete   = "task_group_delete"
	ActionTaskGroupSubmit   = "task_group_submit"
	ActionTaskGroupAttach   = "task_group_attach"
	ActionTaskGroupDetach   = "task_group_detach"
	ActionTaskGroupFinalize = "task_group_finalize"
	TargetTaskGroup         = "task_group"
)

// TaskGroupUsecase 任务组用例
//
// 解环说明：原先 TaskGroupUsecase 直接持有 *TaskUsecase 形成 TaskUsecase ↔
// TaskGroupUsecase 循环依赖（TaskUsecase 反过来持有 TGUC 用于 MaybeFinalize/Limits）。
// 现以两个细粒度接口替代：
//   - TaskScheduler （由 *TaskUsecase 实现）：仅 SubmitDraft，组提交时逐个调用
//   - *data.NodeRepo（直接持有）：取节点 IP/Hostname 用于审计
// 这样 wire 可在不引入循环的前提下顺序构造两个用例。
type TaskGroupUsecase struct {
	groups    *data.TaskGroupRepo
	tasks     *data.TaskRepo
	nodes     *data.NodeRepo
	scheduler TaskScheduler
	audit     *audit.Recorder
	now       func() time.Time
}

// NewTaskGroupUsecase 构造。
//
// scheduler 持有 *TaskUsecase 作为 TaskScheduler；nodes 直接注入 NodeRepo 取节点 IP。
// scheduler 可为 nil（测试场景）：Submit 路径会因调度缺失而记录 Failed。
func NewTaskGroupUsecase(g *data.TaskGroupRepo, tr *data.TaskRepo, nr *data.NodeRepo,
	scheduler TaskScheduler, ar *audit.Recorder) *TaskGroupUsecase {
	return &TaskGroupUsecase{
		groups: g, tasks: tr, nodes: nr, scheduler: scheduler,
		audit: ar, now: time.Now,
	}
}

// CreateTaskGroupReq 创建参数
type CreateTaskGroupReq struct {
	Name        string
	Description string
	NamespaceID int64
	CPULimit    int32 // 任务组级 CPU 上限（%），0 不限
	MemLimitMB  int32 // 任务组级内存上限（MB），0 不限
	Operator    string
}

// Create 创建任务组（始终为 draft 状态）
func (uc *TaskGroupUsecase) Create(ctx context.Context, req *CreateTaskGroupReq) (*data.TaskGroup, error) {
	if req == nil {
		return nil, ErrInvalidParam
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, ErrTaskGroupNameRequired
	}
	if req.CPULimit < 0 || req.CPULimit > 100 {
		return nil, ErrInvalidParam
	}
	if req.MemLimitMB < 0 {
		return nil, ErrInvalidParam
	}
	now := uc.now()
	g := &data.TaskGroup{
		GroupID:     "tg-" + uuid.NewString(),
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		NamespaceID: req.NamespaceID,
		State:       data.TaskGroupStateDraft,
		Operator:    req.Operator,
		CPULimit:    req.CPULimit,
		MemLimitMB:  req.MemLimitMB,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := uc.groups.Create(ctx, g); err != nil {
		return nil, err
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionTaskGroupCreate, TargetTaskGroup, g.GroupID,
		map[string]any{"name": g.Name, "namespace_id": g.NamespaceID,
			"cpu_limit": g.CPULimit, "mem_limit_mb": g.MemLimitMB})
	return g, nil
}

// UpdateTaskGroupReq 更新参数（仅 draft 可修改 name/description/namespace/limits）
type UpdateTaskGroupReq struct {
	ID          int64
	Name        string
	Description string
	NamespaceID *int64
	CPULimit    *int32
	MemLimitMB  *int32
	Operator    string
}

// Update 更新任务组（仅 draft）
func (uc *TaskGroupUsecase) Update(ctx context.Context, req *UpdateTaskGroupReq) error {
	g, err := uc.groups.FindByID(ctx, req.ID)
	if err != nil {
		return err
	}
	if g == nil {
		return ErrTaskGroupNotFound
	}
	if g.State != data.TaskGroupStateDraft {
		return ErrTaskGroupInvalidState
	}
	fields := map[string]any{}
	if name := strings.TrimSpace(req.Name); name != "" {
		fields["name"] = name
	}
	fields["description"] = strings.TrimSpace(req.Description)
	if req.NamespaceID != nil {
		fields["namespace_id"] = *req.NamespaceID
	}
	if req.CPULimit != nil {
		if *req.CPULimit < 0 || *req.CPULimit > 100 {
			return ErrInvalidParam
		}
		fields["cpu_limit"] = *req.CPULimit
	}
	if req.MemLimitMB != nil {
		if *req.MemLimitMB < 0 {
			return ErrInvalidParam
		}
		fields["mem_limit_mb"] = *req.MemLimitMB
	}
	if err := uc.groups.Update(ctx, req.ID, fields); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionTaskGroupUpdate, TargetTaskGroup, g.GroupID, fields)
	return nil
}

// Delete 删除任务组
// 策略：仅 draft 可删；删除时同时清空所有 draft 子任务（state=draft，归属本组的）
func (uc *TaskGroupUsecase) Delete(ctx context.Context, id int64, operator string) error {
	g, err := uc.groups.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if g == nil {
		return ErrTaskGroupNotFound
	}
	if g.State != data.TaskGroupStateDraft {
		return ErrTaskGroupInvalidState
	}
	// 查 draft 子任务
	tasks, err := uc.tasks.ListByGroupID(ctx, id)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if t.State == data.TaskStateDraft {
			_ = uc.tasks.DeleteByID(ctx, t.ID)
		} else {
			// 非 draft 的子任务保留但解除关联
			_, _ = uc.tasks.DetachFromGroup(ctx, t.ID, id)
		}
	}
	if err := uc.groups.DeleteByID(ctx, id); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, ActionTaskGroupDelete, TargetTaskGroup, g.GroupID, nil)
	return nil
}

// TaskGroupDetail 任务组详情
type TaskGroupDetail struct {
	*data.TaskGroup
	Tasks []*data.Task `json:"tasks"`
}

// Get 详情（含子任务）
func (uc *TaskGroupUsecase) Get(ctx context.Context, id int64) (*TaskGroupDetail, error) {
	g, err := uc.groups.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrTaskGroupNotFound
	}
	tasks, err := uc.tasks.ListByGroupID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &TaskGroupDetail{TaskGroup: g, Tasks: tasks}, nil
}

// List 列表
func (uc *TaskGroupUsecase) List(ctx context.Context, f data.TaskGroupFilter) ([]*data.TaskGroup, int64, error) {
	return uc.groups.List(ctx, f)
}

// AttachReq 关联已有 draft 任务到任务组
type AttachReq struct {
	GroupID  int64
	TaskIDs  []int64
	Operator string
}

// Attach 把若干 draft 任务关联到本组
// 仅当 group 为 draft 状态、task state=draft 且未关联其他 group 时生效
func (uc *TaskGroupUsecase) Attach(ctx context.Context, req *AttachReq) (int64, error) {
	g, err := uc.groups.FindByID(ctx, req.GroupID)
	if err != nil {
		return 0, err
	}
	if g == nil {
		return 0, ErrTaskGroupNotFound
	}
	if g.State != data.TaskGroupStateDraft {
		return 0, ErrTaskGroupInvalidState
	}
	if len(req.TaskIDs) == 0 {
		return 0, nil
	}
	n, err := uc.tasks.AttachToGroup(ctx, req.TaskIDs, req.GroupID)
	if err != nil {
		return 0, err
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionTaskGroupAttach, TargetTaskGroup, g.GroupID,
		map[string]any{"task_ids": req.TaskIDs, "attached": n})
	return n, nil
}

// Detach 把任务从本组中移除（仅 draft 任务）
type DetachReq struct {
	GroupID  int64
	TaskID   int64
	Operator string
}

func (uc *TaskGroupUsecase) Detach(ctx context.Context, req *DetachReq) error {
	g, err := uc.groups.FindByID(ctx, req.GroupID)
	if err != nil {
		return err
	}
	if g == nil {
		return ErrTaskGroupNotFound
	}
	if g.State != data.TaskGroupStateDraft {
		return ErrTaskGroupInvalidState
	}
	ok, err := uc.tasks.DetachFromGroup(ctx, req.TaskID, req.GroupID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrTaskInvalidState
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionTaskGroupDetach, TargetTaskGroup, g.GroupID,
		map[string]any{"task_id": req.TaskID})
	return nil
}

// SubmitResult 提交结果
type SubmitResult struct {
	Group     *data.TaskGroup `json:"group"`
	Submitted []int64         `json:"submitted"` // 已提交（已 scheduled）的子任务 ID
	Failed    []SubmitFailure `json:"failed"`    // 失败列表
}

type SubmitFailure struct {
	TaskID int64  `json:"task_id"`
	Reason string `json:"reason"`
}

// Submit 提交任务组：
// - 仅 draft 状态可提交
// - 没有任何子任务则报错
// - 遍历 draft 子任务，逐个调用 SubmitDraft；命名空间使用本组的 NamespaceID（如有）
// - 全部尝试完成后：若至少有一个成功，则把组状态置为 submitted；否则保留 draft（前端可重试）
func (uc *TaskGroupUsecase) Submit(ctx context.Context, id int64, operator string) (*SubmitResult, error) {
	g, err := uc.groups.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrTaskGroupNotFound
	}
	if g.State != data.TaskGroupStateDraft {
		return nil, ErrTaskGroupInvalidState
	}
	tasks, err := uc.tasks.ListByGroupID(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return nil, ErrTaskGroupEmpty
	}

	res := &SubmitResult{Group: g, Submitted: []int64{}, Failed: []SubmitFailure{}}
	// 记录每条子任务的下发详情（节点 ID/IP/Hostname、task_id 等），便于审计追溯
	type submittedItem struct {
		ID          int64  `json:"id"`
		TaskID      string `json:"task_id"`
		NodeID      string `json:"node_id"`
		NodeIP      string `json:"node_ip"`
		Hostname    string `json:"hostname"`
		CPULimit    int32  `json:"cpu_limit"`
		MemLimitMB  int32  `json:"mem_limit_mb"`
		NamespaceID int64  `json:"namespace_id"`
	}
	submittedDetail := make([]submittedItem, 0, len(tasks))

	var nsPtr *int64
	if g.NamespaceID > 0 {
		v := g.NamespaceID
		nsPtr = &v
	}
	for _, t := range tasks {
		if t.State != data.TaskStateDraft {
			continue
		}
		nt, e := uc.scheduler.SubmitDraft(ctx, t.ID, operator, nsPtr)
		if e != nil {
			res.Failed = append(res.Failed, SubmitFailure{TaskID: t.ID, Reason: e.Error()})
			continue
		}
		res.Submitted = append(res.Submitted, t.ID)
		// 反查节点 IP（SubmitDraft 内部已写过审计；这里聚合到组级日志）
		var nodeIP, hostname string
		if nt.ScheduledNodeID != "" {
			if n, _ := uc.nodes.FindByNodeID(ctx, nt.ScheduledNodeID); n != nil {
				nodeIP = n.IP
				hostname = n.Hostname
			}
		}
		submittedDetail = append(submittedDetail, submittedItem{
			ID:          nt.ID,
			TaskID:      nt.TaskID,
			NodeID:      nt.ScheduledNodeID,
			NodeIP:      nodeIP,
			Hostname:    hostname,
			CPULimit:    nt.CPULimit,
			MemLimitMB:  nt.MemLimitMB,
			NamespaceID: nt.NamespaceID,
		})
	}

	if len(res.Submitted) > 0 {
		now := uc.now()
		_ = uc.groups.Update(ctx, g.ID, map[string]any{
			"state":        data.TaskGroupStateSubmitted,
			"submitted_at": &now,
		})
		g.State = data.TaskGroupStateSubmitted
		g.SubmittedAt = &now
		res.Group = g
	}
	_ = uc.audit.Record(ctx, operator, ActionTaskGroupSubmit, TargetTaskGroup, g.GroupID,
		map[string]any{
			"group_id":     g.GroupID,
			"name":         g.Name,
			"namespace_id": g.NamespaceID,
			"cpu_limit":    g.CPULimit,
			"mem_limit_mb": g.MemLimitMB,
			"submitted":    len(res.Submitted),
			"failed":       len(res.Failed),
			"instances":    submittedDetail,
			"failures":     res.Failed,
		})
	return res, nil
}

// ClampTaskLimits 用任务组的 cpu/mem 上限钳制子任务的资源请求
// 任务/任务组的 limit 字段语义：0 = 不限。任意一方为 0 则取另一方；都非 0 取 min。
func ClampTaskLimits(taskCPU, taskMem, groupCPU, groupMem int32) (int32, int32) {
	cpu := taskCPU
	if groupCPU > 0 && (cpu == 0 || groupCPU < cpu) {
		cpu = groupCPU
	}
	mem := taskMem
	if groupMem > 0 && (mem == 0 || groupMem < mem) {
		mem = groupMem
	}
	return cpu, mem
}

// FindByID 暴露给其他用例（如 TaskUsecase）按主键取组，用于资源钳制
func (uc *TaskGroupUsecase) FindByID(ctx context.Context, id int64) (*data.TaskGroup, error) {
	return uc.groups.FindByID(ctx, id)
}

// MaybeFinalize 当某子任务到达终态时，由 TaskUsecase 调用：
// 若组内已无非终态子任务，则按聚合规则把组推进到 succeeded / failed / partial_succeeded。
// 仅 submitted 状态的组会被推进；幂等（已是终态/draft 直接返回）。
func (uc *TaskGroupUsecase) MaybeFinalize(ctx context.Context, groupID int64) {
	if groupID <= 0 {
		return
	}
	g, err := uc.groups.FindByID(ctx, groupID)
	if err != nil || g == nil {
		return
	}
	if g.State != data.TaskGroupStateSubmitted {
		return // draft / 已终态：不动
	}
	tasks, err := uc.tasks.ListByGroupID(ctx, groupID)
	if err != nil || len(tasks) == 0 {
		return
	}
	// 仅统计提交后产生执行的子任务（非 draft）。
	// 任意一个仍在 pending/scheduled/running 表示组未完成。
	var total, succ, fail int
	for _, t := range tasks {
		if t.State == data.TaskStateDraft {
			// 提交时被跳过的 draft（极少：通常 Submit 已遍历并尝试提交）
			// 视为不参与统计但也不阻塞
			continue
		}
		if !data.IsTerminal(t.State) {
			return // 仍有未完成
		}
		total++
		switch t.State {
		case data.TaskStateSucceeded:
			succ++
		default: // failed / canceled / timeout
			fail++
		}
	}
	if total == 0 {
		return
	}
	var finalState string
	switch {
	case fail == 0:
		finalState = data.TaskGroupStateSucceeded
	case succ == 0:
		finalState = data.TaskGroupStateFailed
	default:
		finalState = data.TaskGroupStatePartialSucceeded
	}
	now := uc.now()
	// 状态机原子推进：仅当当前仍是 submitted 时更新
	if err := uc.groups.UpdateStateIf(ctx, g.ID, finalState,
		[]string{data.TaskGroupStateSubmitted}, &now); err != nil {
		return
	}
	// 汇总每条子任务的终态详情（task_id / node_id / node_ip / state / exit_code）
	type taskItem struct {
		ID       int64  `json:"id"`
		TaskID   string `json:"task_id"`
		NodeID   string `json:"node_id"`
		NodeIP   string `json:"node_ip"`
		Hostname string `json:"hostname"`
		State    string `json:"state"`
		ExitCode int32  `json:"exit_code"`
	}
	items := make([]taskItem, 0, len(tasks))
	nodeIPCache := map[string]*data.Node{}
	for _, t := range tasks {
		if t.State == data.TaskStateDraft {
			continue
		}
		var ip, host string
		if t.ScheduledNodeID != "" {
			n, ok := nodeIPCache[t.ScheduledNodeID]
			if !ok {
				if uc.nodes != nil {
					n, _ = uc.nodes.FindByNodeID(ctx, t.ScheduledNodeID)
				}
				nodeIPCache[t.ScheduledNodeID] = n
			}
			if n != nil {
				ip = n.IP
				host = n.Hostname
			}
		}
		items = append(items, taskItem{
			ID:       t.ID,
			TaskID:   t.TaskID,
			NodeID:   t.ScheduledNodeID,
			NodeIP:   ip,
			Hostname: host,
			State:    t.State,
			ExitCode: t.ExitCode,
		})
	}
	_ = uc.audit.Record(ctx, "system", ActionTaskGroupFinalize, TargetTaskGroup, g.GroupID,
		map[string]any{
			"group_id":  g.GroupID,
			"state":     finalState,
			"total":     total,
			"succeeded": succ,
			"failed":    fail,
			"instances": items,
		})
}

// =============================================================================
// TaskGroupGateway 接口实现（被 *TaskUsecase 反向持有，用于解环）
// =============================================================================

// Limits 实现 biz.TaskGroupGateway。返回组级 cpu/mem 上限；组不存在或查询失败均返回 0,0（不限）。
func (uc *TaskGroupUsecase) Limits(ctx context.Context, groupID int64) (int32, int32) {
	g, err := uc.groups.FindByID(ctx, groupID)
	if err != nil || g == nil {
		return 0, 0
	}
	return g.CPULimit, g.MemLimitMB
}

// 编译期断言：*TaskGroupUsecase 满足 TaskGroupGateway 接口。
var _ TaskGroupGateway = (*TaskGroupUsecase)(nil)
