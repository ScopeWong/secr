package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// TaskRepo 任务仓储
type TaskRepo struct {
	db *gorm.DB
}

func NewTaskRepo(d *Data) *TaskRepo { return &TaskRepo{db: d.DB} }

// Create 创建任务
func (r *TaskRepo) Create(ctx context.Context, t *Task) error {
	return r.db.WithContext(ctx).Create(t).Error
}

// Save 保存
func (r *TaskRepo) Save(ctx context.Context, t *Task) error {
	return r.db.WithContext(ctx).Save(t).Error
}

// DeleteByID 主键删除（仅供 draft 删除使用）
func (r *TaskRepo) DeleteByID(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&Task{}).Error
}

// BulkDeleteByStates 按状态批量删除"独立任务"（group_id=0）。
//
// M8.3 一键清理：仅作用于不属于任何任务组的任务，避免误删任务组下的子任务
// 导致组聚合状态错乱。任务组级别的清理应走任务组管理页独立入口。
//
// 行为：
//   - states 为空 → 不做任何删除，返回 (nil, nil)
//   - 仅匹配 group_id=0 AND state IN states 的任务
//   - 返回实际删除的任务对象（含 ID / TaskID / GroupID / NamespaceID 等关键字段），
//     供上层做 audit + 级联 hook binding / task_runs 清理
//   - 不级联 task_runs（由 TaskUsecase.BulkClean 上层决定是否清理）
func (r *TaskRepo) BulkDeleteByStates(ctx context.Context, states []string) ([]*Task, error) {
	if len(states) == 0 {
		return nil, nil
	}
	// 先查全量信息再删，事务外两步走（接受并发可能导致少量漂移；本接口仅供
	// 人工"清理"操作使用，无强一致性要求）。
	var list []*Task
	if err := r.db.WithContext(ctx).Model(&Task{}).
		Where("group_id = ? AND state IN ?", int64(0), states).
		Find(&list).Error; err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(list))
	for _, t := range list {
		ids = append(ids, t.ID)
	}
	if err := r.db.WithContext(ctx).
		Where("id IN ?", ids).
		Delete(&Task{}).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// DeleteRunsByTaskIDs 按 task_id 业务 ID 列表批量删除 TaskRun 实例。
//
// M8.3 一键清理可选级联：当用户勾选"同步清理实例"时调用本方法；
// 注意入参为业务 task_id（字符串）列表，需调用方先把 *Task.TaskID 抽出。
func (r *TaskRunRepo) DeleteRunsByTaskIDs(ctx context.Context, taskIDs []string) (int64, error) {
	if len(taskIDs) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).
		Where("task_id IN ?", taskIDs).
		Delete(&TaskRun{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// FindByID 主键查
func (r *TaskRepo) FindByID(ctx context.Context, id int64) (*Task, error) {
	var t Task
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// FindByTaskID 业务 ID 查
func (r *TaskRepo) FindByTaskID(ctx context.Context, taskID string) (*Task, error) {
	var t Task
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// TaskListFilter 列表筛选
type TaskListFilter struct {
	State       string
	Keyword     string // 匹配 name / task_id
	NodeID      string
	NamespaceID *int64 // 可选：按命名空间过滤
	GroupID     *int64 // 可选：按任务组过滤；传 0 的指针可表示"独立任务"
	Page        int
	Size        int
}

// List 分页列表
func (r *TaskRepo) List(ctx context.Context, f TaskListFilter) ([]*Task, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&Task{})
	if f.State != "" {
		q = q.Where("state = ?", f.State)
	}
	if f.NodeID != "" {
		q = q.Where("scheduled_node_id = ?", f.NodeID)
	}
	if f.NamespaceID != nil {
		q = q.Where("namespace_id = ?", *f.NamespaceID)
	}
	if f.GroupID != nil {
		q = q.Where("group_id = ?", *f.GroupID)
	}
	if f.Keyword != "" {
		kw := "%" + f.Keyword + "%"
		// 参数化 LIKE
		q = q.Where("name LIKE ? OR task_id LIKE ?", kw, kw)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*Task
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

// CountByNamespaceID 统计命名空间下任务数（用于删除前校验）
func (r *TaskRepo) CountByNamespaceID(ctx context.Context, namespaceID int64) (int64, error) {
	var cnt int64
	err := r.db.WithContext(ctx).Model(&Task{}).
		Where("namespace_id = ?", namespaceID).
		Count(&cnt).Error
	return cnt, err
}

// ListDraftFreeByOperator 列出"未提交（draft）且未关联任何任务组"的任务
// 供任务组创建/编辑时下拉选择"关联已存在 draft 任务"使用
func (r *TaskRepo) ListDraftFreeByOperator(ctx context.Context, operator string, limit int) ([]*Task, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := r.db.WithContext(ctx).Model(&Task{}).
		Where("state = ? AND group_id = ?", TaskStateDraft, int64(0))
	if operator != "" {
		q = q.Where("operator = ?", operator)
	}
	var list []*Task
	err := q.Order("id DESC").Limit(limit).Find(&list).Error
	return list, err
}

// ListByGroupID 列出某任务组下的所有任务
func (r *TaskRepo) ListByGroupID(ctx context.Context, groupID int64) ([]*Task, error) {
	var list []*Task
	err := r.db.WithContext(ctx).Where("group_id = ?", groupID).
		Order("id ASC").Find(&list).Error
	return list, err
}

// AttachToGroup 将一组 task IDs 关联到指定 group（仅当当前 group_id=0 且 state=draft）
// 返回成功关联条数
func (r *TaskRepo) AttachToGroup(ctx context.Context, taskIDs []int64, groupID int64) (int64, error) {
	if len(taskIDs) == 0 || groupID <= 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&Task{}).
		Where("id IN ? AND group_id = ? AND state = ?", taskIDs, int64(0), TaskStateDraft).
		Updates(map[string]any{
			"group_id":   groupID,
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DetachFromGroup 把任务从任务组中移除（仅当任务为 draft；置 group_id=0）
func (r *TaskRepo) DetachFromGroup(ctx context.Context, taskID int64, groupID int64) (bool, error) {
	res := r.db.WithContext(ctx).Model(&Task{}).
		Where("id = ? AND group_id = ? AND state = ?", taskID, groupID, TaskStateDraft).
		Updates(map[string]any{
			"group_id":   int64(0),
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// FetchPendingForNode 取出已调度到该 node 但未下发的任务（state=scheduled）
// 限定 limit 防止单次拉取过多
func (r *TaskRepo) FetchPendingForNode(ctx context.Context, nodeID string, limit int) ([]*Task, error) {
	if limit <= 0 {
		limit = 8
	}
	var list []*Task
	err := r.db.WithContext(ctx).
		Where("scheduled_node_id = ? AND state = ?", nodeID, TaskStateScheduled).
		Order("id ASC").
		Limit(limit).
		Find(&list).Error
	return list, err
}

// FindScheduledByNode 列出某节点上仍处于 scheduled 状态的任务（无 limit，扫节点离线场景使用）
// 与 FetchPendingForNode 区别：调用方需要全量回滚而非分批下发，因此不限定条数。
func (r *TaskRepo) FindScheduledByNode(ctx context.Context, nodeID string) ([]*Task, error) {
	if nodeID == "" {
		return nil, nil
	}
	var list []*Task
	err := r.db.WithContext(ctx).
		Where("scheduled_node_id = ? AND state = ?", nodeID, TaskStateScheduled).
		Order("id ASC").
		Find(&list).Error
	return list, err
}

// UpdateState 原子推进状态机：仅当当前状态在 fromStates 中才更新
// 返回是否更新成功（rowsAffected > 0）
func (r *TaskRepo) UpdateState(ctx context.Context, id int64, toState string, fromStates []string, fields map[string]any) (bool, error) {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["state"] = toState
	fields["updated_at"] = time.Now()
	q := r.db.WithContext(ctx).Model(&Task{}).Where("id = ?", id)
	if len(fromStates) > 0 {
		q = q.Where("state IN ?", fromStates)
	}
	res := q.Updates(fields)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// =================== TaskRunRepo ===================

// TaskRunRepo 任务执行记录仓储
type TaskRunRepo struct {
	db *gorm.DB
}

func NewTaskRunRepo(d *Data) *TaskRunRepo { return &TaskRunRepo{db: d.DB} }

func (r *TaskRunRepo) Create(ctx context.Context, run *TaskRun) error {
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *TaskRunRepo) Save(ctx context.Context, run *TaskRun) error {
	return r.db.WithContext(ctx).Save(run).Error
}

// FindByID 主键查找
func (r *TaskRunRepo) FindByID(ctx context.Context, id int64) (*TaskRun, error) {
	var run TaskRun
	err := r.db.WithContext(ctx).Where("id = ?", id).Take(&run).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &run, nil
}

// FindLatestByTaskID 取该任务最新一次 run
func (r *TaskRunRepo) FindLatestByTaskID(ctx context.Context, taskID string) (*TaskRun, error) {
	var run TaskRun
	err := r.db.WithContext(ctx).
		Where("task_id = ?", taskID).
		Order("id DESC").
		First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// ListByTaskID 列出该任务所有 run（升序）
func (r *TaskRunRepo) ListByTaskID(ctx context.Context, taskID string) ([]*TaskRun, error) {
	var list []*TaskRun
	err := r.db.WithContext(ctx).
		Where("task_id = ?", taskID).
		Order("id ASC").
		Find(&list).Error
	return list, err
}

// UpdateState 推进 run 状态
func (r *TaskRunRepo) UpdateState(ctx context.Context, id int64, toState string, fromStates []string, fields map[string]any) (bool, error) {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["state"] = toState
	fields["updated_at"] = time.Now()
	q := r.db.WithContext(ctx).Model(&TaskRun{}).Where("id = ?", id)
	if len(fromStates) > 0 {
		q = q.Where("state IN ?", fromStates)
	}
	res := q.Updates(fields)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// TaskRunFilter 实例（Job 实例）过滤
type TaskRunFilter struct {
	State       string
	Source      string // task | group
	NodeID      string // node_id 业务 ID
	NamespaceID *int64
	GroupID     *int64
	Keyword     string // task_id 模糊
	Page        int
	Size        int
}

// ListWithFilter 分页查询实例
func (r *TaskRunRepo) ListWithFilter(ctx context.Context, f TaskRunFilter) ([]*TaskRun, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&TaskRun{})
	if f.State != "" {
		q = q.Where("state = ?", f.State)
	}
	if f.Source != "" {
		q = q.Where("source = ?", f.Source)
	}
	if f.NodeID != "" {
		q = q.Where("node_id = ?", f.NodeID)
	}
	if f.NamespaceID != nil {
		q = q.Where("namespace_id = ?", *f.NamespaceID)
	}
	if f.GroupID != nil {
		q = q.Where("group_id = ?", *f.GroupID)
	}
	if f.Keyword != "" {
		kw := "%" + f.Keyword + "%"
		q = q.Where("task_id LIKE ?", kw)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*TaskRun
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}
