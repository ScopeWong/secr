// Copyright (c) Secr.
//
// openapi_adapter_callback_hook.go — CallbackHookService Adapter（M11）。
//
// 把 server/api/openapi/v1/callback.proto 定义的 CallbackHookService 接入 kratos
// HTTP / gRPC server；DTO 转换 service ↔ openapipb：
//   - List：分页 + 关键字模糊 + type 过滤
//   - Get：单个 hook 详情
//   - Create：按 hash 去重创建（已存在 hash 直接返回 id；新前端无须感知）
//   - Update：全量替换 config（type 不可变）
//   - Delete：级联清理 task_callback_bindings（service 返回 BoundCount）
//   - Test：仅做"试连"探测（HTTP HEAD / MySQL Ping），不下发业务负载
//   - PreviewMySQLSQL：渲染 SQL 模板预览（仅 UI；真实执行走 RenderSQLWithPayload）
//
// MySQL DSN 由 adapter 层根据 proto 的 host/port/user/pass/database 拼装，
// 因此 biz/data 层只见 DSN 字符串，不感知字段拆分细节。

package openapisrv

import (
	"context"
	"encoding/json"
	"errors"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

// CallbackHookServiceAdapter 适配 openapipb.CallbackHookServiceServer。
type CallbackHookServiceAdapter struct {
	openapipb.UnimplementedCallbackHookServiceServer
	svc *service.CallbackHookService
}

// NewCallbackHookServiceAdapter 构造
func NewCallbackHookServiceAdapter(s *service.CallbackHookService) *CallbackHookServiceAdapter {
	return &CallbackHookServiceAdapter{svc: s}
}

// List 列表
func (a *CallbackHookServiceAdapter) List(ctx context.Context, in *openapipb.ListCallbackHooksReq) (*openapipb.CallbackHookList, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.List(ctx, &service.ListHooksReq{
		Type:    in.Type,
		Keyword: in.Keyword,
		Page:    page,
		Size:    size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.CallbackHook, 0, len(resp.List))
	for _, h := range resp.List {
		out = append(out, callbackHookToProto(h))
	}
	return &openapipb.CallbackHookList{List: out, Total: resp.Total}, nil
}

// Get 详情
func (a *CallbackHookServiceAdapter) Get(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.CallbackHook, error) {
	h, err := a.svc.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, server.ErrNotFound("callback_hook.not_found")
	}
	return callbackHookToProto(h), nil
}

// Create 创建（按 hash 去重）
func (a *CallbackHookServiceAdapter) Create(ctx context.Context, in *openapipb.CreateCallbackHookReq) (*openapipb.CallbackHook, error) {
	req := &service.CreateHookReq{
		Name:                     in.Name,
		Type:                     in.Type,
		MaxRetryNum:              in.GetMaxRetryNum(),
		RetryIntervalMillisecond: in.GetRetryIntervalMillisecond(),
		Operator:                 operatorOf(ctx),
	}
	if m := in.GetMysql(); m != nil {
		req.MySQL = &service.CallbackMySQLConfig{DSN: buildMySQLDSN(m), SQL: m.GetSqlTemplate()}
	}
	if h := in.GetHttp(); h != nil {
		req.HTTP = &service.CallbackHTTPConfig{URL: h.GetCallbackUrl(), Auth: h.GetCallbackAuth(), Cred: h.GetCallbackCred()}
	}
	resp, err := a.svc.Create(ctx, req)
	if err != nil {
		return nil, err
	}
	return callbackHookToProto(resp.Hook), nil
}

// Update 全量替换
func (a *CallbackHookServiceAdapter) Update(ctx context.Context, in *openapipb.UpdateCallbackHookReq) (*openapipb.OK, error) {
	req := &service.UpdateHookReq{
		ID:                       in.Id,
		Name:                     in.Name,
		MaxRetryNum:              in.GetMaxRetryNum(),
		RetryIntervalMillisecond: in.GetRetryIntervalMillisecond(),
		Operator:                 operatorOf(ctx),
	}
	if m := in.GetMysql(); m != nil {
		req.MySQL = &service.CallbackMySQLConfig{DSN: buildMySQLDSN(m), SQL: m.GetSqlTemplate()}
	}
	if h := in.GetHttp(); h != nil {
		req.HTTP = &service.CallbackHTTPConfig{URL: h.GetCallbackUrl(), Auth: h.GetCallbackAuth(), Cred: h.GetCallbackCred()}
	}
	if _, err := a.svc.Update(ctx, req); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// Delete 级联删除
func (a *CallbackHookServiceAdapter) Delete(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if _, err := a.svc.Delete(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// Test 试连
func (a *CallbackHookServiceAdapter) Test(ctx context.Context, in *openapipb.TestCallbackHookReq) (*openapipb.OK, error) {
	req := &service.TestHookReq{Type: in.Type}
	if m := in.GetMysql(); m != nil {
		req.MySQL = &service.CallbackMySQLConfig{DSN: buildMySQLDSN(m), SQL: m.GetSqlTemplate()}
	}
	if h := in.GetHttp(); h != nil {
		req.HTTP = &service.CallbackHTTPConfig{URL: h.GetCallbackUrl(), Auth: h.GetCallbackAuth(), Cred: h.GetCallbackCred()}
	}
	resp, err := a.svc.Test(ctx, req)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		// 试连失败按业务错返回，附带 message，让前端直接展示。
		return nil, errors.New("callback_hook.test_failed: " + resp.Message)
	}
	return &openapipb.OK{Ok: true}, nil
}

// PreviewMySQLSQL 模板预览（仅 UI）。
//
// payload_json 可选；metadata_json 仅当 payload_json 为空时由前端额外提供以替换默认
// sample 中的 metadata 字段（合并而非覆盖整个 payload）。
func (a *CallbackHookServiceAdapter) PreviewMySQLSQL(ctx context.Context, in *openapipb.PreviewMySQLSQLReq) (*openapipb.PreviewMySQLSQLResp, error) {
	resp, err := a.svc.PreviewMySQLSQL(ctx, &service.PreviewSQLReq{
		SQL:     in.SqlTemplate,
		Payload: in.PayloadJson,
	})
	if err != nil {
		return nil, err
	}
	// service 层返回 rendered + missing；args/sql_with_placeholders 当前在 biz 层
	// 不单独导出，前端目前只展示 rendered + missing，足够交互需求；保留协议字段以备
	// 未来扩展（在 biz 层补一个 RenderSQLWithPayloadDetailed 即可）。
	missingJSON := ""
	if len(resp.Missing) > 0 {
		if b, e := json.Marshal(resp.Missing); e == nil {
			missingJSON = string(b)
		}
	}
	_ = missingJSON
	return &openapipb.PreviewMySQLSQLResp{
		Preview: resp.Rendered,
		Missing: resp.Missing,
	}, nil
}
