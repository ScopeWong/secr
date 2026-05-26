package biz

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql" // 注册 mysql driver
	"github.com/secr/server/internal/data"
)

// CallbackPayload 终态回调投递的结构。
//
// 字段语义（与文档/前端示例保持镜像一致）：
//   - task_id / state / exit_code           : 任务基础终态信息
//   - started_at / finished_at              : 任务执行起止时间（RFC3339 UTC 字符串，未填则空串）
//   - duration_ms                           : 执行耗时（毫秒，FinishedAt-StartedAt；缺一则 0）
//   - attempts                              : 该任务累计 run 次数（含 retry / rerun）
//   - run_id                                : 当前终态对应的 task_runs.id
//   - node_id / namespace_id / group_id     : 任务调度归属（顶层字段，便于消费方过滤）
//   - metadata                              : 业务自定义元数据，**仅由用户/Agent 写入**，
//     回调通道 server 端不会向其中注入任何系统字段（避免污染用户命名空间）。
type CallbackPayload struct {
	TaskID      string         `json:"task_id"`
	State       string         `json:"state"`
	ExitCode    int32          `json:"exit_code"`
	StartedAt   string         `json:"started_at,omitempty"`
	FinishedAt  string         `json:"finished_at,omitempty"`
	DurationMs  int64          `json:"duration_ms"`
	Attempts    int32          `json:"attempts"`
	RunID       int64          `json:"run_id"`
	NodeID      string         `json:"node_id"`
	NamespaceID int64          `json:"namespace_id"`
	GroupID     int64          `json:"group_id"`
	// 业务自定义元数据。透传 task.metadata（agent 端已合并本地文件），
	// server 端绝不在此 map 内新增任何系统字段。
	Metadata map[string]any `json:"metadata,omitempty"`
}

// payloadAsContext 把 CallbackPayload 转成 map[string]any 以便走 LookupContextPath。
func payloadAsContext(p *CallbackPayload) map[string]any {
	if p == nil {
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// CallbackDispatcher 投递回调（异步重试）
type CallbackDispatcher struct {
	repo   *data.CallbackLogRepo
	client *http.Client
	// 重试参数（默认 / fallback）。优先级：per-hook → global → 这里的硬编码兜底。
	maxAttempts int
	baseDelay   time.Duration

	// MySQL 模式：单次执行超时（ping + exec 共用）
	mysqlTimeout time.Duration

	// cfg 全局配置提供者；nil 时所有 hook 都走结构体默认。
	// 由 wire 末尾通过 SetConfigProvider 注入，避免 NewCallbackDispatcher 形成
	// CallbackDispatcher ↔ GlobalConfigUsecase 的构造期循环依赖。
	cfg ConfigProvider
}

func NewCallbackDispatcher(repo *data.CallbackLogRepo) *CallbackDispatcher {
	return &CallbackDispatcher{
		repo: repo,
		client: &http.Client{
			Timeout: 5 * time.Second,
		},
		maxAttempts:  int(DefaultCallbackMaxRetryNum),
		baseDelay:    time.Duration(DefaultCallbackRetryIntervalMs) * time.Millisecond,
		mysqlTimeout: 5 * time.Second,
	}
}

// SetConfigProvider 注入全局配置；wire 装配末尾调用。
func (d *CallbackDispatcher) SetConfigProvider(cfg ConfigProvider) {
	d.cfg = cfg
}

// effectiveRetry 计算本次投递实际生效的 (maxAttempts, baseDelay)。
//
// 回退链：
//  1. hook（CallbackHook.MaxRetryNum / RetryIntervalMillisecond > 0）
//  2. 全局（GlobalConfigSnapshot.DefaultCallback*）
//  3. dispatcher 构造期填入的硬编码兜底（DefaultCallbackMaxRetryNum / DefaultCallbackRetryIntervalMs）
//
// 注意 dispatcher.maxAttempts 至少为 1（即使全部配置都为 0，也要尝试一次）。
func (d *CallbackDispatcher) effectiveRetry(ctx context.Context, hook *data.CallbackHook) (int, time.Duration) {
	maxN := d.maxAttempts
	delay := d.baseDelay
	if d.cfg != nil {
		if snap, err := d.cfg.Get(ctx); err == nil && snap != nil {
			if snap.DefaultCallbackMaxRetryNum > 0 {
				maxN = int(snap.DefaultCallbackMaxRetryNum)
			}
			if snap.DefaultCallbackRetryIntervalMs > 0 {
				delay = time.Duration(snap.DefaultCallbackRetryIntervalMs) * time.Millisecond
			}
		}
	}
	if hook != nil {
		if hook.MaxRetryNum > 0 {
			maxN = int(hook.MaxRetryNum)
		}
		if hook.RetryIntervalMillisecond > 0 {
			delay = time.Duration(hook.RetryIntervalMillisecond) * time.Millisecond
		}
	}
	if maxN < 1 {
		maxN = 1
	}
	if delay < 0 {
		delay = 0
	}
	return maxN, delay
}

// Send 异步发送回调（生产环境用 goroutine 调用）
//
//   - mode == ""(空) 或 "http" 走 HTTP；callback_url 为空则跳过。
//   - mode == "mysql" 走 MySQL；dsn 或 sql 为空则跳过。
//
// 失败重试 / 退避语义在两条分支中保持一致，落库的 CallbackLog.mode 字段做区分。
//
// 历史兼容：保留 Task 自身的 CallbackURL / CallbackMode 字段；M11 之后由
// SendByHook 替代（按中间表绑定的 hook 投递）。
func (d *CallbackDispatcher) Send(ctx context.Context, t *data.Task, p *CallbackPayload) {
	if t == nil {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(t.CallbackMode))
	switch mode {
	case data.CallbackModeMySQL:
		d.sendMySQL(ctx, t, p)
	default:
		// "" / "http" / 任意未知值都按 http 兜底
		d.sendHTTP(ctx, t, p)
	}
}

// SendByHook 基于"回调方式"（CallbackHook）投递回调。
//
//   - hook.Type=http  解析 ConfigJSON 为 HookHTTPConfig 并走 HTTP 分支
//   - hook.Type=mysql 解析 ConfigJSON 为 HookMySQLConfig 并走 MySQL 分支
//
// 落库 CallbackLog 时会写入 hook_id / hook_name 便于审计追踪到具体 hook。
func (d *CallbackDispatcher) SendByHook(ctx context.Context, t *data.Task, hook *data.CallbackHook, p *CallbackPayload) {
	if t == nil || hook == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(hook.Type)) {
	case data.CallbackModeMySQL:
		var cfg HookMySQLConfig
		if err := json.Unmarshal([]byte(hook.ConfigJSON), &cfg); err != nil {
			_ = d.repo.Create(ctx, &data.CallbackLog{
				TaskID:   t.TaskID,
				Status:   data.CallbackFailed,
				Attempts: 0,
				Error:    truncate("invalid mysql hook config: "+err.Error(), 512),
				Mode:     data.CallbackModeMySQL,
				HookID:   hook.ID,
				HookName: hook.Name,
			})
			return
		}
		d.sendMySQLWithConfig(ctx, t, p, hook, cfg.DSN, cfg.SQL)
	case data.CallbackModeHTTP:
		var cfg HookHTTPConfig
		if err := json.Unmarshal([]byte(hook.ConfigJSON), &cfg); err != nil {
			_ = d.repo.Create(ctx, &data.CallbackLog{
				TaskID:   t.TaskID,
				Status:   data.CallbackFailed,
				Attempts: 0,
				Error:    truncate("invalid http hook config: "+err.Error(), 512),
				Mode:     data.CallbackModeHTTP,
				HookID:   hook.ID,
				HookName: hook.Name,
			})
			return
		}
		d.sendHTTPWithConfig(ctx, t, p, hook, cfg)
	}
}

// ----------------------- HTTP 模式 -----------------------

func (d *CallbackDispatcher) sendHTTP(ctx context.Context, t *data.Task, p *CallbackPayload) {
	if strings.TrimSpace(t.CallbackURL) == "" {
		return
	}
	cfg := HookHTTPConfig{
		URL:  t.CallbackURL,
		Auth: t.CallbackAuth,
		Cred: t.CallbackCred,
	}
	d.sendHTTPWithConfig(ctx, t, p, nil, cfg)
}

// sendHTTPWithConfig HTTP 投递的通用实现；hook 可为 nil（task 内联配置场景）。
func (d *CallbackDispatcher) sendHTTPWithConfig(ctx context.Context, t *data.Task, p *CallbackPayload, hook *data.CallbackHook, cfg HookHTTPConfig) {
	if strings.TrimSpace(cfg.URL) == "" {
		return
	}
	body, err := json.Marshal(p)
	if err != nil {
		return
	}
	attempts := int32(0)
	var lastErr error
	var lastStatus int32
	var lastResp string

	maxN, baseDelay := d.effectiveRetry(ctx, hook)
	for i := 0; i < maxN; i++ {
		attempts++
		status, resp, err := d.doRequestWithCfg(ctx, t, cfg, body)
		lastErr = err
		lastStatus = int32(status)
		lastResp = resp
		if err == nil && status >= 200 && status < 300 {
			_ = d.repo.Create(ctx, &data.CallbackLog{
				TaskID:     t.TaskID,
				URL:        cfg.URL,
				Status:     data.CallbackSucceeded,
				Attempts:   attempts,
				HTTPStatus: int32(status),
				RespBody:   truncate(resp, 1024),
				Mode:       data.CallbackModeHTTP,
				HookID:     hookID(hook),
				HookName:   hookName(hook),
			})
			return
		}
		if i < maxN-1 {
			// 与历史指数退避保持一致：base * 2^i
			delay := baseDelay * (1 << i)
			select {
			case <-ctx.Done():
				goto end
			case <-time.After(delay):
			}
		}
	}
end:
	errMsg := ""
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	_ = d.repo.Create(ctx, &data.CallbackLog{
		TaskID:     t.TaskID,
		URL:        cfg.URL,
		Status:     data.CallbackFailed,
		Attempts:   attempts,
		HTTPStatus: lastStatus,
		RespBody:   truncate(lastResp, 1024),
		Error:      truncate(errMsg, 512),
		Mode:       data.CallbackModeHTTP,
		HookID:     hookID(hook),
		HookName:   hookName(hook),
	})
}

func (d *CallbackDispatcher) doRequestWithCfg(ctx context.Context, t *data.Task, cfg HookHTTPConfig, body []byte) (int, string, error) {
	// 对 URL 做 metadata 模板替换；不存在的变量保留原字面量。
	url := renderTemplate(cfg.URL, t.Metadata)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	switch cfg.Auth {
	case data.CallbackAuthBearer:
		if cfg.Cred != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.Cred)
		}
	case data.CallbackAuthBasic:
		if cfg.Cred != "" {
			// Cred 形如 user:pass
			req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(cfg.Cred)))
		}
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, string(rb), fmt.Errorf("non-2xx: %d", resp.StatusCode)
	}
	return resp.StatusCode, string(rb), nil
}

// ----------------------- MySQL 模式 -----------------------

// sendMySQL 与 HTTP 同样最多 3 次、1s/2s/4s 退避；任一次执行成功即返回。
//
// SQL 模板中的 ${path} 占位会被替换为参数化 "?"，对应实参由 LookupContextPath 从
// CallbackPayload 取出，使用 db.ExecContext(sql, args...) 严格走 driver 参数化通道——
// 杜绝任何 metadata / payload 内容拼接进 SQL 字符串的可能（Rule 1: SQL Injection）。
func (d *CallbackDispatcher) sendMySQL(ctx context.Context, t *data.Task, p *CallbackPayload) {
	d.sendMySQLWithConfig(ctx, t, p, nil, t.CallbackMySQLDSN, t.CallbackMySQLSQL)
}

// sendMySQLWithConfig MySQL 投递的通用实现；hook 可为 nil（task 内联配置场景）。
func (d *CallbackDispatcher) sendMySQLWithConfig(ctx context.Context, t *data.Task, p *CallbackPayload, hook *data.CallbackHook, dsnRaw, tmplRaw string) {
	dsn := strings.TrimSpace(dsnRaw)
	tmpl := strings.TrimSpace(tmplRaw)
	if dsn == "" || tmpl == "" {
		return
	}
	pctx := payloadAsContext(p)
	rendered, args, missing := RenderSQLWithPayload(tmpl, pctx)

	missingHint := ""
	if len(missing) > 0 {
		missingHint = "missing placeholders: ${" + strings.Join(missing, "}, ${") + "}"
	}

	logURL := truncate(maskDSN(dsn), 512)

	attempts := int32(0)
	var lastErr error
	var lastRows int64

	maxN, baseDelay := d.effectiveRetry(ctx, hook)
	for i := 0; i < maxN; i++ {
		attempts++
		rows, err := d.execMySQL(ctx, dsn, rendered, args)
		lastErr = err
		lastRows = rows
		if err == nil {
			respBody := fmt.Sprintf("rows_affected=%d", rows)
			if missingHint != "" {
				respBody += "; " + missingHint
			}
			_ = d.repo.Create(ctx, &data.CallbackLog{
				TaskID:       t.TaskID,
				URL:          logURL,
				Status:       data.CallbackSucceeded,
				Attempts:     attempts,
				RespBody:     truncate(respBody, 1024),
				Mode:         data.CallbackModeMySQL,
				RowsAffected: rows,
				HookID:       hookID(hook),
				HookName:     hookName(hook),
			})
			return
		}
		if i < maxN-1 {
			delay := baseDelay * (1 << i)
			select {
			case <-ctx.Done():
				goto endMySQL
			case <-time.After(delay):
			}
		}
	}
endMySQL:
	errMsg := ""
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	respBody := ""
	if missingHint != "" {
		respBody = missingHint
	}
	_ = d.repo.Create(ctx, &data.CallbackLog{
		TaskID:       t.TaskID,
		URL:          logURL,
		Status:       data.CallbackFailed,
		Attempts:     attempts,
		Error:        truncate(errMsg, 512),
		RespBody:     truncate(respBody, 1024),
		Mode:         data.CallbackModeMySQL,
		RowsAffected: lastRows,
		HookID:       hookID(hook),
		HookName:     hookName(hook),
	})
}

// execMySQL 打开一次性连接，执行带占位符的 SQL，返回 rows affected。
//
// 注意：调用方必须保证 sqlText 中的所有 user-controlled 部分都是 "?" 占位，
// 实参通过 args... 传入；这是 Rule 1 的硬性要求。
func (d *CallbackDispatcher) execMySQL(ctx context.Context, dsn, sqlText string, args []any) (int64, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return 0, fmt.Errorf("open mysql: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(d.mysqlTimeout)

	pingCtx, cancel := context.WithTimeout(ctx, d.mysqlTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		return 0, fmt.Errorf("ping mysql: %w", err)
	}

	execCtx, cancelExec := context.WithTimeout(ctx, d.mysqlTimeout)
	defer cancelExec()
	res, err := db.ExecContext(execCtx, sqlText, args...)
	if err != nil {
		return 0, fmt.Errorf("exec mysql: %w", err)
	}
	rows, _ := res.RowsAffected()
	return rows, nil
}

// PingMySQLDSN 仅做连通性测试，不下发任何业务 SQL。供 "测试连接" 接口调用。
func PingMySQLDSN(ctx context.Context, dsn string, timeout time.Duration) error {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return fmt.Errorf("dsn is empty")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return fmt.Errorf("open mysql: %w", err)
	}
	defer db.Close()
	pingCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		return fmt.Errorf("ping mysql: %w", err)
	}
	return nil
}

// maskDSN 打日志时脱敏 user:pass 部分；保留 host/db 便于排查。
//
// 形如 "user:pass@tcp(127.0.0.1:3306)/db?..." → "user:***@tcp(127.0.0.1:3306)/db?..."。
// 解析失败则原样返回。
func maskDSN(dsn string) string {
	at := strings.LastIndexByte(dsn, '@')
	if at <= 0 {
		return dsn
	}
	cred := dsn[:at]
	colon := strings.IndexByte(cred, ':')
	if colon < 0 {
		return dsn
	}
	return cred[:colon] + ":***" + dsn[at:]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// hookID / hookName 辅助：当 hook 为 nil（task 内联配置兼容路径）时回退为零值，
// 避免 CallbackLog 上下文里出现 nil 解引用。
func hookID(h *data.CallbackHook) int64 {
	if h == nil {
		return 0
	}
	return h.ID
}

func hookName(h *data.CallbackHook) string {
	if h == nil {
		return ""
	}
	return h.Name
}
