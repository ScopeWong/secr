package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// AlertChannelRepo 告警渠道仓储
type AlertChannelRepo struct {
	db *gorm.DB
}

func NewAlertChannelRepo(d *Data) *AlertChannelRepo { return &AlertChannelRepo{db: d.DB} }

func (r *AlertChannelRepo) Create(ctx context.Context, c *AlertChannel) error {
	return r.db.WithContext(ctx).Create(c).Error
}

func (r *AlertChannelRepo) Update(ctx context.Context, id int64, fields map[string]any) error {
	fields["updated_at"] = time.Now()
	return r.db.WithContext(ctx).Model(&AlertChannel{}).
		Where("id = ?", id).Updates(fields).Error
}

func (r *AlertChannelRepo) Delete(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&AlertChannel{}).Error
}

func (r *AlertChannelRepo) FindByID(ctx context.Context, id int64) (*AlertChannel, error) {
	var c AlertChannel
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *AlertChannelRepo) List(ctx context.Context) ([]*AlertChannel, error) {
	var list []*AlertChannel
	err := r.db.WithContext(ctx).Order("id ASC").Find(&list).Error
	return list, err
}

// ListEnabled 列出启用中的渠道
func (r *AlertChannelRepo) ListEnabled(ctx context.Context) ([]*AlertChannel, error) {
	var list []*AlertChannel
	err := r.db.WithContext(ctx).Where("enabled = ?", true).Order("id ASC").Find(&list).Error
	return list, err
}

// AlertEventRepo 告警事件仓储
type AlertEventRepo struct {
	db *gorm.DB
}

func NewAlertEventRepo(d *Data) *AlertEventRepo { return &AlertEventRepo{db: d.DB} }

func (r *AlertEventRepo) Create(ctx context.Context, e *AlertEvent) error {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(e).Error
}

// HasRecent 同 (event_type, target_id) 在指定时间窗口内是否已存在（用于去重防抖）
func (r *AlertEventRepo) HasRecent(ctx context.Context, eventType, targetID string, since time.Time) (bool, error) {
	var cnt int64
	err := r.db.WithContext(ctx).Model(&AlertEvent{}).
		Where("event_type = ? AND target_id = ? AND created_at >= ? AND status = ?",
			eventType, targetID, since, "sent").
		Count(&cnt).Error
	return cnt > 0, err
}

// AlertEventFilter 列表筛选
type AlertEventFilter struct {
	EventType string
	TargetID  string
	Page      int
	Size      int
}

func (r *AlertEventRepo) List(ctx context.Context, f AlertEventFilter) ([]*AlertEvent, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&AlertEvent{})
	if f.EventType != "" {
		q = q.Where("event_type = ?", f.EventType)
	}
	if f.TargetID != "" {
		q = q.Where("target_id = ?", f.TargetID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*AlertEvent
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

// CallbackLogRepo 回调日志仓储
type CallbackLogRepo struct {
	db *gorm.DB
}

func NewCallbackLogRepo(d *Data) *CallbackLogRepo { return &CallbackLogRepo{db: d.DB} }

func (r *CallbackLogRepo) Create(ctx context.Context, c *CallbackLog) error {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now()
	}
	c.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Create(c).Error
}

func (r *CallbackLogRepo) ListByTask(ctx context.Context, taskID string) ([]*CallbackLog, error) {
	var list []*CallbackLog
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).
		Order("id DESC").Find(&list).Error
	return list, err
}
