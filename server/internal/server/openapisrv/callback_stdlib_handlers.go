// Copyright (c) Secr.
//
// callback_stdlib_handlers.go — 任务 MySQL 回调相关的辅助 stdlib HTTP 端点。
//
// 端点：
//   - POST /api/v1/callbacks/test-mysql        测试 MySQL 连通性（仅 Ping，不执行业务 SQL）
//   - POST /api/v1/callbacks/preview-mysql-sql 用样例 / 真实 metadata 渲染 SQL，返回:
//                                              {sql_with_placeholders, args, preview, missing}
//
// 这一组端点暂未走 proto，因接受任意 JSON body（含用户填写的 SQL 模板 / DSN），
// 用 proto 描述会冗长，且仅供控制台 UI 同步调用，无 gRPC 需求。
// 鉴权由 authHTTPFilter（前缀 /api/v1/）统一覆盖，与其它 OpenAPI 接口一致。
//
// 注意：M11 起 `POST /api/v1/tasks/with-callback` 已废弃，任务创建一律走
// `POST /api/v1/tasks`（proto: CreateTaskReq.callbacks 列表），不再保留兼容。
//
// 安全：preview / 真实下发都走 RenderSQLWithPayload —— 用户输入永远以 driver
// 参数化通道（"?" + args）进入 db.Exec，绝不拼接成 SQL（参见 security_rules Rule 1）。
// preview 字段仅作 UI 展示，**不**用于真实 DB 执行。

package openapisrv

import (
	"context"
	"encoding/json"
	stdhttp "net/http"
	"strings"
	"time"

	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"github.com/secr/server/internal/biz"
)

// RegisterCallbackStdlibHandlers 把 MySQL 回调辅助端点挂到 kratos *khttp.Server。
//
// 调用时机：在 NewOpenApiRegister 之后即可，与 RegisterStdlibHandlers 同级。
func RegisterCallbackStdlibHandlers(httpSrv *khttp.Server) {
	httpSrv.HandleFunc("/api/v1/callbacks/test-mysql", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if r.Method != stdhttp.MethodPost {
			writeJSONErr(w, stdhttp.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		var req struct {
			DSN string `json:"dsn"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONErr(w, stdhttp.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if strings.TrimSpace(req.DSN) == "" {
			writeJSONErr(w, stdhttp.StatusBadRequest, "dsn_required", "dsn is required")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		if err := biz.PingMySQLDSN(ctx, req.DSN, 5*time.Second); err != nil {
			writeJSON(w, stdhttp.StatusOK, map[string]any{
				"ok":    false,
				"error": err.Error(),
			})
			return
		}
		writeJSON(w, stdhttp.StatusOK, map[string]any{"ok": true})
	})

	httpSrv.HandleFunc("/api/v1/callbacks/preview-mysql-sql", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if r.Method != stdhttp.MethodPost {
			writeJSONErr(w, stdhttp.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		var req struct {
			SQL     string         `json:"sql"`
			Payload map[string]any `json:"payload"` // 可选：直接传一个完整 callback payload
			// 如果未传 payload，则用样例 payload + 用户传入的 metadata 合成一个
			Metadata map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONErr(w, stdhttp.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if strings.TrimSpace(req.SQL) == "" {
			writeJSONErr(w, stdhttp.StatusBadRequest, "sql_required", "sql is required")
			return
		}

		ctx := req.Payload
		if ctx == nil {
			// 默认样例 payload：与前端展示一致，便于"开箱即用"
			ctx = map[string]any{
				"task_id":     "tk_8a3f2c1b",
				"name":        "qa-cb-12345",
				"state":       "succeeded",
				"exit_code":   0,
				"node_id":     "node-xxx",
				"started_at":  1748234100,
				"finished_at": 1748234105,
				"metadata":    req.Metadata,
			}
			if req.Metadata == nil {
				ctx["metadata"] = map[string]any{
					"qa":     "yes",
					"run_id": "12345",
					"res": map[string]any{
						"status": map[string]any{"code": 0, "msg": "ok"},
					},
				}
			}
		}

		sqlWithPlaceholders, args, missing := biz.RenderSQLWithPayload(req.SQL, ctx)
		preview, _ := biz.PreviewSQLRendered(req.SQL, ctx)

		writeJSON(w, stdhttp.StatusOK, map[string]any{
			"sql_with_placeholders": sqlWithPlaceholders,
			"args":                  args,
			"preview":               preview,
			"missing":               missing, // 未命中的占位路径（可能为空）
		})
	})
}

// writeJSON 输出 200 + JSON。
func writeJSON(w stdhttp.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeJSONErr 输出 status + 标准错误结构，与 kratos ErrorEncoder 形态保持兼容。
func writeJSONErr(w stdhttp.ResponseWriter, status int, key, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    status,
		"key":     key,
		"message": message,
	})
}
