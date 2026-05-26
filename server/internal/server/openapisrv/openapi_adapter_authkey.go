// Copyright (c) Secr.
//
// openapi_adapter_authkey.go — AuthKeyService Adapter（API Key 列表 / 创建 / 启停 / 删除）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/service"
)

type AuthKeyServiceAdapter struct {
	openapipb.UnimplementedAuthKeyServiceServer
	svc *service.AuthKeyService
}

func NewAuthKeyServiceAdapter(s *service.AuthKeyService) *AuthKeyServiceAdapter {
	return &AuthKeyServiceAdapter{svc: s}
}

func authKeyToProto(k *service.AuthKeyDTO) *openapipb.AuthKey {
	if k == nil || k.AuthKey == nil {
		return nil
	}
	return &openapipb.AuthKey{
		Id:         k.ID,
		Name:       k.Name,
		Status:     k.Status,
		Scope:      k.Scope,
		Key:        k.Key, // 仅 Create 时非空
		KeyPrefix:  k.KeyPrefix,
		CreatedAt:  fmtTime(k.CreatedAt),
		LastUsedAt: fmtTimePtr(k.LastUsedAt),
	}
}

func (a *AuthKeyServiceAdapter) List(ctx context.Context, _ *openapipb.Empty) (*openapipb.ListAuthKeysResp, error) {
	rows, err := a.svc.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.AuthKey, 0, len(rows))
	for _, r := range rows {
		out = append(out, authKeyToProto(r))
	}
	return &openapipb.ListAuthKeysResp{List: out, Total: int64(len(out))}, nil
}

func (a *AuthKeyServiceAdapter) Create(ctx context.Context, in *openapipb.CreateAuthKeyReq) (*openapipb.AuthKey, error) {
	dto, err := a.svc.Create(ctx, &service.CreateAuthKeyReq{
		Name: in.Name, Scope: in.Scope, Operator: operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return authKeyToProto(dto), nil
}

func (a *AuthKeyServiceAdapter) Enable(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.SetStatus(ctx, in.Id, "active", operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *AuthKeyServiceAdapter) Disable(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.SetStatus(ctx, in.Id, "disabled", operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *AuthKeyServiceAdapter) Delete(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.Delete(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}
