package biz

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// AuthKeyUsecase Auth Key 业务用例。
//
// 设计要点：
//   - 创建 key：生成 32 字节随机熵 → hex(64) 作为明文 key；前 8 位作为前缀展示。
//     仅 Create() 返回 plaintext，之后任何接口都不再返回。
//   - 校验 key：调用方传明文，本层做 sha256 + 查 active 索引。
//     SQL 用参数化（FindActiveByHash 内部已是参数绑定，安全）。
type AuthKeyUsecase struct {
	repo  data.AuthKeyRepo
	audit *audit.Recorder
}

// NewAuthKeyUsecase 构造
func NewAuthKeyUsecase(repo data.AuthKeyRepo, rec *audit.Recorder) *AuthKeyUsecase {
	return &AuthKeyUsecase{repo: repo, audit: rec}
}

// 业务错误
var (
	ErrAuthKeyNotFound = errors.New("auth_key.not_found")
	ErrAuthKeyBadName  = errors.New("auth_key.bad_name")
	ErrAuthKeyBadScope = errors.New("auth_key.bad_scope")
	ErrAuthKeyInvalid  = errors.New("auth_key.invalid")
)

// CreateReq 创建参数
type CreateAuthKeyReq struct {
	Name     string
	Scope    string
	Operator string
}

// CreatedAuthKey 创建结果，明文仅这次返回
type CreatedAuthKey struct {
	*data.AuthKey
	// 明文 key（仅创建时返回）
	Key string `json:"key"`
}

// Create 生成新 key
func (uc *AuthKeyUsecase) Create(ctx context.Context, req *CreateAuthKeyReq) (*CreatedAuthKey, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 64 {
		return nil, ErrAuthKeyBadName
	}
	scope := req.Scope
	switch scope {
	case "", data.AuthKeyScopeBoth:
		scope = data.AuthKeyScopeBoth
	case data.AuthKeyScopeAPI, data.AuthKeyScopeLogin:
		// ok
	default:
		return nil, ErrAuthKeyBadScope
	}

	plaintext, err := generatePlaintextKey()
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	hash := hashKey(plaintext)
	prefix := plaintext[:8]

	rec := &data.AuthKey{
		Name:      name,
		KeyHash:   hash,
		KeyPrefix: prefix,
		Status:    data.AuthKeyStatusActive,
		Scope:     scope,
	}
	if err := uc.repo.Create(ctx, rec); err != nil {
		return nil, err
	}
	_ = uc.audit.Record(ctx, req.Operator, "auth_key_create", "auth_key",
		fmt.Sprintf("%d", rec.ID), map[string]any{"name": name, "scope": scope})

	return &CreatedAuthKey{AuthKey: rec, Key: plaintext}, nil
}

// List 返回所有 key（不含明文，不含 hash）
func (uc *AuthKeyUsecase) List(ctx context.Context) ([]*data.AuthKey, error) {
	return uc.repo.List(ctx)
}

// SetStatus 启用/禁用
func (uc *AuthKeyUsecase) SetStatus(ctx context.Context, id int64, status, operator string) error {
	if status != data.AuthKeyStatusActive && status != data.AuthKeyStatusDisabled {
		return ErrAuthKeyBadScope
	}
	if _, err := uc.repo.FindByID(ctx, id); err != nil {
		return ErrAuthKeyNotFound
	}
	if err := uc.repo.UpdateStatus(ctx, id, status); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, "auth_key_set_status", "auth_key",
		fmt.Sprintf("%d", id), map[string]any{"status": status})
	return nil
}

// Delete 删除
func (uc *AuthKeyUsecase) Delete(ctx context.Context, id int64, operator string) error {
	if _, err := uc.repo.FindByID(ctx, id); err != nil {
		return ErrAuthKeyNotFound
	}
	if err := uc.repo.Delete(ctx, id); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, "auth_key_delete", "auth_key",
		fmt.Sprintf("%d", id), nil)
	return nil
}

// Verify 校验明文 key 是否合法（active）。返回匹配到的记录。
//
// 注意：明文不写日志、不返回上层。校验成功时异步 touch last_used_at。
func (uc *AuthKeyUsecase) Verify(ctx context.Context, plaintext string) (*data.AuthKey, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return nil, ErrAuthKeyInvalid
	}
	rec, err := uc.repo.FindActiveByHash(ctx, hashKey(plaintext))
	if err != nil || rec == nil {
		return nil, ErrAuthKeyInvalid
	}
	// 异步更新 last_used_at（同步也行，但为了不阻塞鉴权热路径，开 goroutine）
	go func(id int64) {
		bg, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = uc.repo.TouchLastUsed(bg, id, time.Now())
	}(rec.ID)
	return rec, nil
}

// hashKey 单向散列；这里用 sha256，足以防止 DB 泄漏直接逆推。
func hashKey(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// generatePlaintextKey 32 字节随机 → 64 hex 字符
func generatePlaintextKey() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
