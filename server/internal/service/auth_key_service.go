package service

import (
	"context"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// AuthKeyService 控制台 Auth Key 接口
type AuthKeyService struct {
	uc *biz.AuthKeyUsecase
}

// NewAuthKeyService 构造
func NewAuthKeyService(uc *biz.AuthKeyUsecase) *AuthKeyService { return &AuthKeyService{uc: uc} }

// CreateAuthKeyReq 入参
type CreateAuthKeyReq struct {
	Name     string `json:"name"`
	Scope    string `json:"scope"`
	Operator string `json:"-"`
}

// AuthKeyDTO 列表/创建出参
type AuthKeyDTO struct {
	*data.AuthKey
	// 仅 Create 时填充
	Key string `json:"key,omitempty"`
}

// Create 创建
func (s *AuthKeyService) Create(ctx context.Context, req *CreateAuthKeyReq) (*AuthKeyDTO, error) {
	out, err := s.uc.Create(ctx, &biz.CreateAuthKeyReq{
		Name: req.Name, Scope: req.Scope, Operator: req.Operator,
	})
	if err != nil {
		return nil, err
	}
	return &AuthKeyDTO{AuthKey: out.AuthKey, Key: out.Key}, nil
}

// List 列表
func (s *AuthKeyService) List(ctx context.Context) ([]*AuthKeyDTO, error) {
	rows, err := s.uc.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*AuthKeyDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, &AuthKeyDTO{AuthKey: r})
	}
	return out, nil
}

// SetStatus 启用/禁用
func (s *AuthKeyService) SetStatus(ctx context.Context, id int64, status, operator string) error {
	return s.uc.SetStatus(ctx, id, status, operator)
}

// Delete 删除
func (s *AuthKeyService) Delete(ctx context.Context, id int64, operator string) error {
	return s.uc.Delete(ctx, id, operator)
}

// Verify 仅供 HTTP 中间件使用
func (s *AuthKeyService) Verify(ctx context.Context, plaintext string) (*data.AuthKey, error) {
	rec, err := s.uc.Verify(ctx, plaintext)
	if err != nil {
		return nil, err
	}
	return rec, nil
}


