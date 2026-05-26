// Copyright (c) Secr.
//
// callback_hook_service.go — 回调方式管理服务层（M11）。
//
// 设计：
//   - 仅做 DTO 转换与参数适配，业务逻辑放在 *biz.CallbackHookUsecase；
//   - List/Search 接口返回 *data.CallbackHook 原表结构，由 adapter 层负责转 proto；
//   - Test 接口对 HTTP/MySQL 配置做"试连"校验，复用 biz 层 PingMySQLDSN / 简单 GET 探测。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// CallbackHookService 回调方式管理
type CallbackHookService struct {
	uc *biz.CallbackHookUsecase
}

// NewCallbackHookService 构造
func NewCallbackHookService(uc *biz.CallbackHookUsecase) *CallbackHookService {
	return &CallbackHookService{uc: uc}
}

// CreateHookReq 新建参数（与 biz.CreateHookRequest 对齐）
type CreateHookReq struct {
	Name                     string               `json:"name"`
	Type                     string               `json:"type"`
	HTTP                     *CallbackHTTPConfig  `json:"http,omitempty"`
	MySQL                    *CallbackMySQLConfig `json:"mysql,omitempty"`
	MaxRetryNum              int32                `json:"max_retry_num,omitempty"`
	RetryIntervalMillisecond int32                `json:"retry_interval_millisecond,omitempty"`
	Operator                 string               `json:"-"`
}

// CreateHookResp 新建响应
type CreateHookResp struct {
	Hook    *data.CallbackHook `json:"hook"`
	Created bool                   `json:"created"` // false 表示命中 hash 复用了既有记录
}

// Create 新建（或命中 hash 复用）
func (s *CallbackHookService) Create(ctx context.Context, req *CreateHookReq) (*CreateHookResp, error) {
	h, created, err := s.uc.CreateOrReuse(ctx, &biz.CreateHookRequest{
		Name:                     req.Name,
		Type:                     req.Type,
		HTTP:                     toBizHTTP(req.HTTP),
		MySQL:                    toBizMySQL(req.MySQL),
		MaxRetryNum:              req.MaxRetryNum,
		RetryIntervalMillisecond: req.RetryIntervalMillisecond,
		Operator:                 req.Operator,
	})
	if err != nil {
		return nil, err
	}
	return &CreateHookResp{Hook: h, Created: created}, nil
}

// UpdateHookReq 更新参数
type UpdateHookReq struct {
	ID                       int64                `json:"-"`
	Name                     string               `json:"name"`
	HTTP                     *CallbackHTTPConfig  `json:"http,omitempty"`
	MySQL                    *CallbackMySQLConfig `json:"mysql,omitempty"`
	MaxRetryNum              int32                `json:"max_retry_num,omitempty"`
	RetryIntervalMillisecond int32                `json:"retry_interval_millisecond,omitempty"`
	Operator                 string               `json:"-"`
}

// Update 更新（type 不可变）
func (s *CallbackHookService) Update(ctx context.Context, req *UpdateHookReq) (*data.CallbackHook, error) {
	return s.uc.Update(ctx, &biz.UpdateHookRequest{
		ID:                       req.ID,
		Name:                     req.Name,
		HTTP:                     toBizHTTP(req.HTTP),
		MySQL:                    toBizMySQL(req.MySQL),
		MaxRetryNum:              req.MaxRetryNum,
		RetryIntervalMillisecond: req.RetryIntervalMillisecond,
		Operator:                 req.Operator,
	})
}

// DeleteResp 删除响应
type DeleteHookResp struct {
	BoundCount int64 `json:"bound_count"` // 级联清理的 binding 数量
}

// Delete 删除（级联清理 binding）
func (s *CallbackHookService) Delete(ctx context.Context, id int64, operator string) (*DeleteHookResp, error) {
	n, err := s.uc.Delete(ctx, id, operator)
	if err != nil {
		return nil, err
	}
	return &DeleteHookResp{BoundCount: n}, nil
}

// Get 详情
func (s *CallbackHookService) Get(ctx context.Context, id int64) (*data.CallbackHook, error) {
	return s.uc.Get(ctx, id)
}

// ListHooksReq 列表请求
type ListHooksReq struct {
	Type    string
	Keyword string
	Page    int
	Size    int
}

// ListHooksResp 列表响应
type ListHooksResp struct {
	List  []*data.CallbackHook `json:"list"`
	Total int64                    `json:"total"`
	Page  int                      `json:"page"`
	Size  int                      `json:"size"`
}

// List 分页列表
func (s *CallbackHookService) List(ctx context.Context, req *ListHooksReq) (*ListHooksResp, error) {
	list, total, err := s.uc.List(ctx, data.CallbackHookListFilter{
		Type: req.Type, Keyword: req.Keyword,
		Page: req.Page, Size: req.Size,
	})
	if err != nil {
		return nil, err
	}
	return &ListHooksResp{List: list, Total: total, Page: req.Page, Size: req.Size}, nil
}

// SearchByName 名称模糊搜索（用于前端下拉远端搜索）
func (s *CallbackHookService) SearchByName(ctx context.Context, keyword string, limit int) ([]*data.CallbackHook, error) {
	return s.uc.SearchByName(ctx, keyword, limit)
}

// TestHookReq 测试请求
type TestHookReq struct {
	Type  string               `json:"type"`
	HTTP  *CallbackHTTPConfig  `json:"http,omitempty"`
	MySQL *CallbackMySQLConfig `json:"mysql,omitempty"`
}

// TestHookResp 测试响应
type TestHookResp struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// Test 试连：HTTP 走 HEAD/GET 探测；MySQL 走 PingMySQLDSN。
// 仅做连通性 / 鉴权探测，不下发业务负载，避免污染目标系统。
func (s *CallbackHookService) Test(ctx context.Context, req *TestHookReq) (*TestHookResp, error) {
	switch strings.ToLower(strings.TrimSpace(req.Type)) {
	case data.CallbackModeHTTP:
		if req.HTTP == nil || strings.TrimSpace(req.HTTP.URL) == "" {
			return &TestHookResp{OK: false, Message: "url is required"}, nil
		}
		if err := testHTTP(ctx, req.HTTP); err != nil {
			return &TestHookResp{OK: false, Message: err.Error()}, nil
		}
		return &TestHookResp{OK: true}, nil
	case data.CallbackModeMySQL:
		if req.MySQL == nil || strings.TrimSpace(req.MySQL.DSN) == "" {
			return &TestHookResp{OK: false, Message: "dsn is required"}, nil
		}
		if err := biz.PingMySQLDSN(ctx, req.MySQL.DSN, 5*time.Second); err != nil {
			return &TestHookResp{OK: false, Message: err.Error()}, nil
		}
		return &TestHookResp{OK: true}, nil
	default:
		return nil, errors.New("unsupported type")
	}
}

// PreviewSQLReq 预览参数
type PreviewSQLReq struct {
	SQL     string `json:"sql"`
	Payload string `json:"payload,omitempty"` // 可选；JSON 对象字符串，未传时用空 payload
}

// PreviewSQLResp 预览响应
type PreviewSQLResp struct {
	Rendered string   `json:"rendered"` // 替换 ${...} 为字面量后的"展示用 SQL"（仅 UI；不可直接执行）
	Missing  []string `json:"missing"`  // 模板里存在但 payload 中找不到的路径
}

// PreviewMySQLSQL 渲染并预览 SQL 模板（仅 UI 展示；真实执行走 RenderSQLWithPayload + ?）
func (s *CallbackHookService) PreviewMySQLSQL(ctx context.Context, req *PreviewSQLReq) (*PreviewSQLResp, error) {
	if strings.TrimSpace(req.SQL) == "" {
		return nil, errors.New("sql is required")
	}
	var payload any
	if strings.TrimSpace(req.Payload) != "" {
		if err := jsonUnmarshal(req.Payload, &payload); err != nil {
			return nil, fmt.Errorf("payload not a valid JSON: %w", err)
		}
	}
	rendered, missing := biz.PreviewSQLRendered(req.SQL, payload)
	return &PreviewSQLResp{Rendered: rendered, Missing: missing}, nil
}

// ----- 内部辅助 -----

// toBizHTTP / toBizMySQL DTO -> biz
func toBizHTTP(in *CallbackHTTPConfig) *biz.HookHTTPConfig {
	if in == nil {
		return nil
	}
	return &biz.HookHTTPConfig{URL: in.URL, Auth: in.Auth, Cred: in.Cred}
}

func toBizMySQL(in *CallbackMySQLConfig) *biz.HookMySQLConfig {
	if in == nil {
		return nil
	}
	return &biz.HookMySQLConfig{DSN: in.DSN, SQL: in.SQL}
}

// testHTTP 仅做轻量连通性探测；不强求 2xx（许多回调接收方仅接受 POST 业务请求）。
// 任何 TCP/DNS/TLS 错误算失败；HTTP 状态码不影响成功判定。
func testHTTP(ctx context.Context, cfg *CallbackHTTPConfig) error {
	cli := &http.Client{Timeout: 5 * time.Second}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, cfg.URL, nil)
	if err != nil {
		return err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

// jsonUnmarshal 薄封装：避免在 PreviewMySQLSQL 中直接 import "encoding/json" 又被裁剪
func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// 引用占位（fmt 仅在错误格式化中使用）
var _ = fmt.Sprintf
