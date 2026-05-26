package data

import (
	"context"
	"time"
)

// Auth Key 状态
const (
	AuthKeyStatusActive   = "active"
	AuthKeyStatusDisabled = "disabled"
)

// Auth Key 作用域
const (
	AuthKeyScopeLogin = "login"
	AuthKeyScopeAPI   = "api"
	AuthKeyScopeBoth  = "both"
)

// AuthKey 用于登录与第三方 OpenAPI 调用的认证密钥。
//
// 安全约束：
//   - 数据库中只保存 Hash（非可逆），明文仅在 Create 时返回一次；
//   - KeyPrefix 是明文前 8 位的明文短前缀，方便用户在列表里识别；
//   - 不与 Agent 上行（/agent/v1/*）共享凭据，Agent 仍走原配置 token。
type AuthKey struct {
	ID         int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Name       string    `gorm:"type:varchar(64);not null;uniqueIndex" json:"name"`
	KeyHash    string    `gorm:"type:varchar(128);not null;uniqueIndex;column:key_hash" json:"-"`
	KeyPrefix  string    `gorm:"type:varchar(16);not null;index;column:key_prefix" json:"key_prefix"`
	Status     string    `gorm:"type:varchar(16);not null;default:'active';index" json:"status"`
	Scope      string    `gorm:"type:varchar(16);not null;default:'both'" json:"scope"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// AuthKeyRepo 仓储接口
type AuthKeyRepo interface {
	Create(ctx context.Context, k *AuthKey) error
	List(ctx context.Context) ([]*AuthKey, error)
	FindByID(ctx context.Context, id int64) (*AuthKey, error)
	// FindActiveByHash 仅返回 status=active 的记录；用于鉴权快速通道
	FindActiveByHash(ctx context.Context, hash string) (*AuthKey, error)
	UpdateStatus(ctx context.Context, id int64, status string) error
	TouchLastUsed(ctx context.Context, id int64, ts time.Time) error
	Delete(ctx context.Context, id int64) error
}

type authKeyRepo struct{ d *Data }

// NewAuthKeyRepo 构造仓储
func NewAuthKeyRepo(d *Data) AuthKeyRepo { return &authKeyRepo{d: d} }

func (r *authKeyRepo) Create(ctx context.Context, k *AuthKey) error {
	return r.d.DB.WithContext(ctx).Create(k).Error
}

func (r *authKeyRepo) List(ctx context.Context) ([]*AuthKey, error) {
	var out []*AuthKey
	err := r.d.DB.WithContext(ctx).Order("id DESC").Find(&out).Error
	return out, err
}

func (r *authKeyRepo) FindByID(ctx context.Context, id int64) (*AuthKey, error) {
	var out AuthKey
	err := r.d.DB.WithContext(ctx).First(&out, id).Error
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *authKeyRepo) FindActiveByHash(ctx context.Context, hash string) (*AuthKey, error) {
	var out AuthKey
	err := r.d.DB.WithContext(ctx).
		Where("key_hash = ? AND status = ?", hash, AuthKeyStatusActive).
		First(&out).Error
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *authKeyRepo) UpdateStatus(ctx context.Context, id int64, status string) error {
	return r.d.DB.WithContext(ctx).
		Model(&AuthKey{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "updated_at": time.Now()}).Error
}

func (r *authKeyRepo) TouchLastUsed(ctx context.Context, id int64, ts time.Time) error {
	return r.d.DB.WithContext(ctx).
		Model(&AuthKey{}).Where("id = ?", id).
		Update("last_used_at", ts).Error
}

func (r *authKeyRepo) Delete(ctx context.Context, id int64) error {
	return r.d.DB.WithContext(ctx).Delete(&AuthKey{}, id).Error
}
