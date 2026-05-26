// Copyright (c) Secr.
//
// callback_hook.go — 回调方式（CallbackHook）业务用例。
//
// 设计要点：
//   - 配置以 pretty JSON 落库；同步计算 SHA-256(hash) 用于去重。
//   - Create 时若 hash 已存在，直接返回既有 hook（幂等语义）。
//   - Update 不允许跨 type 改类型（避免 binding 语义飘移）；
//     更新 config 时重新计算 hash，若与其它记录冲突则报错（不静默合并）。
//   - Delete 会级联清理 task_callback_bindings 中相关行，再删 hook 本身。
package biz

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// CallbackHook 相关业务错误
var (
	ErrCallbackHookNotFound  = errors.New("callback_hook.not_found")
	ErrCallbackHookNameReq   = errors.New("callback_hook.name_required")
	ErrCallbackHookTypeBad   = errors.New("callback_hook.type_invalid")
	ErrCallbackHookConfigBad = errors.New("callback_hook.config_invalid")
	ErrCallbackHookHashDup   = errors.New("callback_hook.hash_duplicate")    // Update 时 hash 与其它记录冲突
	ErrCallbackHookTypeFixed = errors.New("callback_hook.type_immutable")    // Update 时不允许改 type
)

// HookHTTPConfig HTTP 类型回调配置（落库前转 pretty JSON）
type HookHTTPConfig struct {
	URL  string `json:"url"`
	Auth string `json:"auth"` // ""(none) | bearer | basic
	Cred string `json:"cred"` // bearer: token；basic: "user:pass"
}

// HookMySQLConfig MySQL 类型回调配置
type HookMySQLConfig struct {
	DSN string `json:"dsn"`
	SQL string `json:"sql"`
}

// CallbackHookUsecase 回调方式用例
type CallbackHookUsecase struct {
	hooks    *data.CallbackHookRepo
	bindings *data.TaskCallbackBindingRepo
	audit    *audit.Recorder
	now      func() time.Time
}

// NewCallbackHookUsecase 构造（供 wire 装配）
func NewCallbackHookUsecase(
	hooks *data.CallbackHookRepo,
	bindings *data.TaskCallbackBindingRepo,
	ar *audit.Recorder,
) *CallbackHookUsecase {
	return &CallbackHookUsecase{
		hooks:    hooks,
		bindings: bindings,
		audit:    ar,
		now:      time.Now,
	}
}

// CreateHookRequest 新建参数
type CreateHookRequest struct {
	Name     string
	Type     string // http | mysql
	HTTP     *HookHTTPConfig
	MySQL    *HookMySQLConfig
	Operator string
	// hook 自带的默认重试策略；**不参与 hash 计算**。0 表示未设置（回退全局默认）。
	MaxRetryNum              int32
	RetryIntervalMillisecond int32
}

// CreateOrReuse 新建 hook：若 pretty JSON 的 hash 已存在，直接返回既有记录（同时不报错）。
//
// 返回值：(hook, created)
//   - created=true  表示本次新建了一条记录
//   - created=false 表示命中已有 hash，复用既有记录（前端可据此提示"已存在同名配置"）
func (uc *CallbackHookUsecase) CreateOrReuse(ctx context.Context, req *CreateHookRequest) (*data.CallbackHook, bool, error) {
	if req == nil {
		return nil, false, ErrInvalidParam
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, false, ErrCallbackHookNameReq
	}
	pretty, hash, err := buildHookConfigJSON(req.Type, req.HTTP, req.MySQL)
	if err != nil {
		return nil, false, err
	}
	// 复用：hash 命中直接返回（不更新 name，保留首次创建时的命名）
	if existed, err := uc.hooks.FindByHash(ctx, hash); err != nil {
		return nil, false, err
	} else if existed != nil {
		return existed, false, nil
	}
	now := uc.now()
	h := &data.CallbackHook{
		Name:                     name,
		Type:                     strings.ToLower(strings.TrimSpace(req.Type)),
		ConfigJSON:               pretty,
		Hash:                     hash,
		MaxRetryNum:              clampRetryNum(req.MaxRetryNum),
		RetryIntervalMillisecond: clampRetryInterval(req.RetryIntervalMillisecond),
		CreatedAt:                now,
		UpdatedAt:                now,
	}
	if err := uc.hooks.Create(ctx, h); err != nil {
		// 并发场景：Create 与 FindByHash 之间被另一个事务插入 → 唯一索引冲突再回查一次
		if again, err2 := uc.hooks.FindByHash(ctx, hash); err2 == nil && again != nil {
			return again, false, nil
		}
		return nil, false, err
	}
	_ = uc.audit.Record(ctx, req.Operator, audit.ActionCallbackHookCreate, audit.TargetCallbackHook,
		hookAuditID(h.ID), map[string]any{
			"hook_id": h.ID,
			"name":    h.Name,
			"type":    h.Type,
			"hash":    h.Hash,
		})
	return h, true, nil
}

// UpdateHookRequest 更新参数（type 不可变）
type UpdateHookRequest struct {
	ID       int64
	Name     string
	HTTP     *HookHTTPConfig
	MySQL    *HookMySQLConfig
	Operator string
	// hook 自带的默认重试策略；**不参与 hash 计算**。0 表示沿用既有值。
	MaxRetryNum              int32
	RetryIntervalMillisecond int32
}

// Update 更新一个 hook：仅允许改 name / config，不允许改 type。
//
// 若 config 变更后的新 hash 命中**其它**记录，返回 ErrCallbackHookHashDup（提示前端去引用那一条）。
// 命中**自身**则不算冲突（幂等）。
func (uc *CallbackHookUsecase) Update(ctx context.Context, req *UpdateHookRequest) (*data.CallbackHook, error) {
	if req == nil || req.ID <= 0 {
		return nil, ErrInvalidParam
	}
	h, err := uc.hooks.FindByID(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, ErrCallbackHookNotFound
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, ErrCallbackHookNameReq
	}
	// 用既有 type 计算新配置（type 不可变）
	pretty, hash, err := buildHookConfigJSON(h.Type, req.HTTP, req.MySQL)
	if err != nil {
		return nil, err
	}
	if hash != h.Hash {
		if existed, err := uc.hooks.FindByHash(ctx, hash); err != nil {
			return nil, err
		} else if existed != nil && existed.ID != h.ID {
			return nil, ErrCallbackHookHashDup
		}
	}
	h.Name = name
	h.ConfigJSON = pretty
	h.Hash = hash
	// 0 表示沿用既有值（不主动清零），便于"只改名"或"只改重试"场景互不影响。
	if req.MaxRetryNum > 0 {
		h.MaxRetryNum = clampRetryNum(req.MaxRetryNum)
	}
	if req.RetryIntervalMillisecond > 0 {
		h.RetryIntervalMillisecond = clampRetryInterval(req.RetryIntervalMillisecond)
	}
	h.UpdatedAt = uc.now()
	if err := uc.hooks.Save(ctx, h); err != nil {
		return nil, err
	}
	_ = uc.audit.Record(ctx, req.Operator, audit.ActionCallbackHookUpdate, audit.TargetCallbackHook,
		hookAuditID(h.ID), map[string]any{
			"hook_id": h.ID,
			"name":    h.Name,
			"type":    h.Type,
			"hash":    h.Hash,
		})
	return h, nil
}

// Delete 删除 hook：先清理 binding，再删 hook 本身（非事务；GORM 普通 connection 兜底）。
//
// 返回 (boundCount, error)：boundCount 为级联清理的 binding 数量，便于前端二次确认提示
// （如 "该回调方式正被 N 个任务引用，确认删除？"）。
func (uc *CallbackHookUsecase) Delete(ctx context.Context, id int64, operator string) (int64, error) {
	if id <= 0 {
		return 0, ErrInvalidParam
	}
	h, err := uc.hooks.FindByID(ctx, id)
	if err != nil {
		return 0, err
	}
	if h == nil {
		return 0, ErrCallbackHookNotFound
	}
	bound, err := uc.bindings.DeleteByHookID(ctx, id)
	if err != nil {
		return 0, err
	}
	if err := uc.hooks.DeleteByID(ctx, id); err != nil {
		return 0, err
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionCallbackHookDelete, audit.TargetCallbackHook,
		hookAuditID(id), map[string]any{
			"hook_id":      id,
			"name":         h.Name,
			"type":         h.Type,
			"bindings_del": bound,
		})
	return bound, nil
}

// Get 详情
func (uc *CallbackHookUsecase) Get(ctx context.Context, id int64) (*data.CallbackHook, error) {
	h, err := uc.hooks.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, ErrCallbackHookNotFound
	}
	return h, nil
}

// List 列表
func (uc *CallbackHookUsecase) List(ctx context.Context, f data.CallbackHookListFilter) ([]*data.CallbackHook, int64, error) {
	return uc.hooks.List(ctx, f)
}

// SearchByName 名称模糊搜索（用于前端下拉远端搜索）
func (uc *CallbackHookUsecase) SearchByName(ctx context.Context, keyword string, limit int) ([]*data.CallbackHook, error) {
	return uc.hooks.SearchByName(ctx, keyword, limit)
}

// CountReferences 统计某 hook 当前被多少 task 绑定
func (uc *CallbackHookUsecase) CountReferences(ctx context.Context, id int64) (int64, error) {
	return uc.bindings.CountByHookID(ctx, id)
}

// FindByIDs 批量取 hook（service 层装配响应用）
func (uc *CallbackHookUsecase) FindByIDs(ctx context.Context, ids []int64) ([]*data.CallbackHook, error) {
	return uc.hooks.FindByIDs(ctx, ids)
}

// BindToTask 把若干 hook 关联到 task（已绑定的跳过；返回新增数量）
func (uc *CallbackHookUsecase) BindToTask(ctx context.Context, taskIDStr string, hookIDs []int64) (int64, error) {
	return uc.bindings.BindHooks(ctx, taskIDStr, hookIDs)
}

// ListBindingsByTaskID 列出某任务绑定的 hook ids
func (uc *CallbackHookUsecase) ListBindingsByTaskID(ctx context.Context, taskIDStr string) ([]int64, error) {
	return uc.bindings.ListHookIDsByTaskID(ctx, taskIDStr)
}

// DeleteBindingsByTaskID 删除某任务的全部绑定（task 删除时调用）
func (uc *CallbackHookUsecase) DeleteBindingsByTaskID(ctx context.Context, taskIDStr string) (int64, error) {
	return uc.bindings.DeleteByTaskID(ctx, taskIDStr)
}

// ============================================================
// 工具函数：pretty JSON 构造 + SHA-256 hash
// ============================================================

// buildHookConfigJSON 校验输入并生成 (pretty_json, hash)。
//
// - type=http  要求 HTTP.URL 非空，URL 必须 http(s)://；auth ∈ {"", bearer, basic}
// - type=mysql 要求 MySQL.DSN / MySQL.SQL 都非空
// - 其它 type 一律拒绝
//
// pretty JSON 使用 2 空格缩进；落库字符串本身的 SHA-256（hex）作为 hash。
func buildHookConfigJSON(typ string, http *HookHTTPConfig, mysql *HookMySQLConfig) (string, string, error) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case data.CallbackModeHTTP:
		if http == nil {
			return "", "", ErrCallbackHookConfigBad
		}
		url := strings.TrimSpace(http.URL)
		if url == "" {
			return "", "", ErrCallbackHookConfigBad
		}
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			return "", "", ErrCallbackHookConfigBad
		}
		switch http.Auth {
		case data.CallbackAuthNone, data.CallbackAuthBearer, data.CallbackAuthBasic:
		default:
			return "", "", ErrCallbackHookConfigBad
		}
		// 落库时归一化：trim url / auth
		normalized := HookHTTPConfig{
			URL:  url,
			Auth: http.Auth,
			Cred: http.Cred,
		}
		pretty, err := marshalPretty(normalized)
		if err != nil {
			return "", "", err
		}
		return pretty, hashOf(pretty), nil

	case data.CallbackModeMySQL:
		if mysql == nil {
			return "", "", ErrCallbackHookConfigBad
		}
		dsn := strings.TrimSpace(mysql.DSN)
		sqlText := strings.TrimSpace(mysql.SQL)
		if dsn == "" || sqlText == "" {
			return "", "", ErrCallbackHookConfigBad
		}
		normalized := HookMySQLConfig{
			DSN: dsn,
			SQL: mysql.SQL, // SQL 内部保留空白，便于模板可读性
		}
		pretty, err := marshalPretty(normalized)
		if err != nil {
			return "", "", err
		}
		return pretty, hashOf(pretty), nil

	default:
		return "", "", ErrCallbackHookTypeBad
	}
}

// marshalPretty 2-space 缩进 JSON 序列化
func marshalPretty(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// hashOf 64 位 hex SHA-256
func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// hookAuditID 把 hook.id 格式化为审计 target_id（string）
func hookAuditID(id int64) string {
	// audit target_id 列宽 64，用 "hook:<id>" 形式便于全文检索
	return "hook:" + int64ToStr(id)
}

// int64ToStr 不引 strconv，复用 fmt 太重；这里手撸一个轻量版本
func int64ToStr(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// Callback 重试参数合法范围（防止前端误传过大值打爆调度器）
const (
	callbackRetryNumMax      int32 = 10
	callbackRetryIntervalMax int32 = 60_000 // 60s
)

// clampRetryNum 收敛 max_retry_num 到合法范围；<=0 视为未设置（返回 0，下游回退默认）。
func clampRetryNum(n int32) int32 {
	if n <= 0 {
		return 0
	}
	if n > callbackRetryNumMax {
		return callbackRetryNumMax
	}
	return n
}

// clampRetryInterval 收敛 retry_interval_millisecond 到合法范围；<=0 视为未设置。
func clampRetryInterval(ms int32) int32 {
	if ms <= 0 {
		return 0
	}
	if ms > callbackRetryIntervalMax {
		return callbackRetryIntervalMax
	}
	return ms
}
