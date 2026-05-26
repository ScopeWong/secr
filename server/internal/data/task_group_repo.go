package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// TaskGroupRepo 任务组仓储
type TaskGroupRepo struct {
	db *gorm.DB
}

func NewTaskGroupRepo(d *Data) *TaskGroupRepo { return &TaskGroupRepo{db: d.DB} }

// Create 创建任务组
func (r *TaskGroupRepo) Create(ctx context.Context, g *TaskGroup) error {
	return r.db.WithContext(ctx).Create(g).Error
}

// FindByID 主键查
func (r *TaskGroupRepo) FindByID(ctx context.Context, id int64) (*TaskGroup, error) {
	var g TaskGroup
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&g).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// FindByGroupID 业务 id 查
func (r *TaskGroupRepo) FindByGroupID(ctx context.Context, groupID string) (*TaskGroup, error) {
	var g TaskGroup
	err := r.db.WithContext(ctx).Where("group_id = ?", groupID).First(&g).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// Update 部分更新
func (r *TaskGroupRepo) Update(ctx context.Context, id int64, fields map[string]any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["updated_at"] = time.Now()
	return r.db.WithContext(ctx).Model(&TaskGroup{}).Where("id = ?", id).Updates(fields).Error
}

// DeleteByID 删除
func (r *TaskGroupRepo) DeleteByID(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&TaskGroup{}).Error
}

// UpdateStateIf 仅当当前 state 在 fromStates 中时才把组推进到 toState；
// 同时写入 finished_at（若提供）。用于 MaybeFinalize 的并发安全推进。
func (r *TaskGroupRepo) UpdateStateIf(ctx context.Context, id int64, toState string,
	fromStates []string, finishedAt *time.Time) error {
	fields := map[string]any{
		"state":      toState,
		"updated_at": time.Now(),
	}
	if finishedAt != nil {
		fields["finished_at"] = finishedAt
	}
	q := r.db.WithContext(ctx).Model(&TaskGroup{}).Where("id = ?", id)
	if len(fromStates) > 0 {
		q = q.Where("state IN ?", fromStates)
	}
	return q.Updates(fields).Error
}

// TaskGroupFilter 过滤
type TaskGroupFilter struct {
	State       string
	NamespaceID *int64
	Keyword     string
	Page        int
	Size        int
}

// List 分页列表
func (r *TaskGroupRepo) List(ctx context.Context, f TaskGroupFilter) ([]*TaskGroup, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&TaskGroup{})
	if f.State != "" {
		q = q.Where("state = ?", f.State)
	}
	if f.NamespaceID != nil {
		q = q.Where("namespace_id = ?", *f.NamespaceID)
	}
	if f.Keyword != "" {
		kw := "%" + f.Keyword + "%"
		q = q.Where("name LIKE ? OR group_id LIKE ?", kw, kw)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*TaskGroup
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

// CountByNamespaceID 统计命名空间下的任务组数（用于命名空间删除时校验）
func (r *TaskGroupRepo) CountByNamespaceID(ctx context.Context, namespaceID int64) (int64, error) {
	var cnt int64
	err := r.db.WithContext(ctx).Model(&TaskGroup{}).
		Where("namespace_id = ?", namespaceID).Count(&cnt).Error
	return cnt, err
}
