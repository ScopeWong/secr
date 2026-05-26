// Copyright (c) Secr.
//
// callback_hook_repo.go — 回调方式（CallbackHook）与中间表（TaskCallbackBinding）的仓储。
//
// 设计要点：
//   - hook 通过 hash 去重；新建时若 hash 已存在则直接返回既有记录（由 biz 层调用 FindByHash 决策）
//   - binding 在 hook 删除时级联清理；在 task 删除（draft）时也可清理
//   - 所有查询均使用 GORM 参数化绑定，杜绝 SQL 拼接
package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// =================== CallbackHookRepo ===================

// CallbackHookRepo 回调方式仓储
type CallbackHookRepo struct {
	db *gorm.DB
}

// NewCallbackHookRepo 构造函数（供 wire 装配）
func NewCallbackHookRepo(d *Data) *CallbackHookRepo {
	return &CallbackHookRepo{db: d.DB}
}

// Create 创建一个 hook
func (r *CallbackHookRepo) Create(ctx context.Context, h *CallbackHook) error {
	return r.db.WithContext(ctx).Create(h).Error
}

// Save 全量保存（用于 Update）
func (r *CallbackHookRepo) Save(ctx context.Context, h *CallbackHook) error {
	return r.db.WithContext(ctx).Save(h).Error
}

// FindByID 主键查找
func (r *CallbackHookRepo) FindByID(ctx context.Context, id int64) (*CallbackHook, error) {
	var h CallbackHook
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&h).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// FindByHash 通过 hash 查找（用于配置去重）
func (r *CallbackHookRepo) FindByHash(ctx context.Context, hash string) (*CallbackHook, error) {
	if hash == "" {
		return nil, nil
	}
	var h CallbackHook
	err := r.db.WithContext(ctx).Where("hash = ?", hash).First(&h).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// FindByIDs 批量取
func (r *CallbackHookRepo) FindByIDs(ctx context.Context, ids []int64) ([]*CallbackHook, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var list []*CallbackHook
	err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&list).Error
	return list, err
}

// DeleteByID 主键删除（biz 层应在事务里同步清理 binding）
func (r *CallbackHookRepo) DeleteByID(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&CallbackHook{}).Error
}

// CallbackHookListFilter 列表筛选条件
type CallbackHookListFilter struct {
	Type    string // http | mysql；空表示不限
	Keyword string // 名称模糊
	Page    int
	Size    int
}

// List 分页列表
func (r *CallbackHookRepo) List(ctx context.Context, f CallbackHookListFilter) ([]*CallbackHook, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&CallbackHook{})
	if f.Type != "" {
		q = q.Where("type = ?", f.Type)
	}
	if f.Keyword != "" {
		kw := "%" + f.Keyword + "%"
		q = q.Where("name LIKE ?", kw) // 参数化 LIKE（符合 SQL 注入防护）
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*CallbackHook
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

// SearchByName 按名称模糊搜索（限制条数，用于前端下拉远端搜索）
func (r *CallbackHookRepo) SearchByName(ctx context.Context, keyword string, limit int) ([]*CallbackHook, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	q := r.db.WithContext(ctx).Model(&CallbackHook{})
	if keyword != "" {
		q = q.Where("name LIKE ?", "%"+keyword+"%")
	}
	var list []*CallbackHook
	err := q.Order("id DESC").Limit(limit).Find(&list).Error
	return list, err
}

// =================== TaskCallbackBindingRepo ===================

// TaskCallbackBindingRepo 任务 ↔ hook 中间表仓储
type TaskCallbackBindingRepo struct {
	db *gorm.DB
}

// NewTaskCallbackBindingRepo 构造函数
func NewTaskCallbackBindingRepo(d *Data) *TaskCallbackBindingRepo {
	return &TaskCallbackBindingRepo{db: d.DB}
}

// Create 创建绑定（若复合唯一冲突，会返回错误，调用方决定忽略或抛出）
func (r *TaskCallbackBindingRepo) Create(ctx context.Context, b *TaskCallbackBinding) error {
	return r.db.WithContext(ctx).Create(b).Error
}

// BindHooks 一次性绑定多个 hook 到同一个 task（已存在的跳过；返回新绑定数量）
func (r *TaskCallbackBindingRepo) BindHooks(ctx context.Context, taskIDStr string, hookIDs []int64) (int64, error) {
	if taskIDStr == "" || len(hookIDs) == 0 {
		return 0, nil
	}
	// 已存在的 hook ids（参数化 IN）
	var existed []int64
	if err := r.db.WithContext(ctx).Model(&TaskCallbackBinding{}).
		Where("task_id_str = ? AND hook_id IN ?", taskIDStr, hookIDs).
		Pluck("hook_id", &existed).Error; err != nil {
		return 0, err
	}
	existedSet := make(map[int64]struct{}, len(existed))
	for _, id := range existed {
		existedSet[id] = struct{}{}
	}
	now := time.Now()
	var toInsert []*TaskCallbackBinding
	for _, id := range hookIDs {
		if _, ok := existedSet[id]; ok {
			continue
		}
		toInsert = append(toInsert, &TaskCallbackBinding{
			TaskIDStr: taskIDStr,
			HookID:    id,
			CreatedAt: now,
		})
	}
	if len(toInsert) == 0 {
		return 0, nil
	}
	if err := r.db.WithContext(ctx).Create(&toInsert).Error; err != nil {
		return 0, err
	}
	return int64(len(toInsert)), nil
}

// ListByTaskID 列出某任务绑定的所有 hook ids（按 binding id ASC）
func (r *TaskCallbackBindingRepo) ListByTaskID(ctx context.Context, taskIDStr string) ([]*TaskCallbackBinding, error) {
	if taskIDStr == "" {
		return nil, nil
	}
	var list []*TaskCallbackBinding
	err := r.db.WithContext(ctx).
		Where("task_id_str = ?", taskIDStr).
		Order("id ASC").
		Find(&list).Error
	return list, err
}

// ListHookIDsByTaskID 仅返回 hook id 列表
func (r *TaskCallbackBindingRepo) ListHookIDsByTaskID(ctx context.Context, taskIDStr string) ([]int64, error) {
	if taskIDStr == "" {
		return nil, nil
	}
	var ids []int64
	err := r.db.WithContext(ctx).Model(&TaskCallbackBinding{}).
		Where("task_id_str = ?", taskIDStr).
		Order("id ASC").
		Pluck("hook_id", &ids).Error
	return ids, err
}

// CountByHookID 统计某 hook 被多少 task 绑定（删除前提示）
func (r *TaskCallbackBindingRepo) CountByHookID(ctx context.Context, hookID int64) (int64, error) {
	var cnt int64
	err := r.db.WithContext(ctx).Model(&TaskCallbackBinding{}).
		Where("hook_id = ?", hookID).
		Count(&cnt).Error
	return cnt, err
}

// DeleteByHookID 删除某 hook 的所有绑定（hook 删除时调用）
func (r *TaskCallbackBindingRepo) DeleteByHookID(ctx context.Context, hookID int64) (int64, error) {
	res := r.db.WithContext(ctx).Where("hook_id = ?", hookID).Delete(&TaskCallbackBinding{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DeleteByTaskID 删除某 task 的所有绑定（task 删除时调用）
func (r *TaskCallbackBindingRepo) DeleteByTaskID(ctx context.Context, taskIDStr string) (int64, error) {
	if taskIDStr == "" {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Where("task_id_str = ?", taskIDStr).Delete(&TaskCallbackBinding{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DeleteByTaskAndHook 删除单个绑定（用于 Update 任务时差异化处理）
func (r *TaskCallbackBindingRepo) DeleteByTaskAndHook(ctx context.Context, taskIDStr string, hookID int64) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("task_id_str = ? AND hook_id = ?", taskIDStr, hookID).
		Delete(&TaskCallbackBinding{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
