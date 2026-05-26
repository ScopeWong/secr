// Copyright (c) Secr.
//
// kratos.go — kratos transport 集成工具集（codec / middleware / errorEncoder）。
//
// 设计要点：
//   - kratos http.Server 的实例化由 main 完成，本包只导出装配 srv 时所需的工具：
//     KratosMetaMiddleware / NewKratosErrorEncoder。
//   - kratos 与 fallback 共址：由 main 在创建 *khttp.Server 时通过 khttp.NotFoundHandler
//     注入 OpenAPIServer.BuildFallback()，实现"kratos 路由命中走 kratos，未命中走 fallback"。
//   - 错误格式：kratos 默认 protojson 编码 *errors.Error；改写 errorEncoder 把 service 层
//     biz error 翻译成与旧 writeBizErr 完全等价的 {code,key,message} JSON。
//   - 编解码：默认 protojson 用 camelCase；强制 UseProtoNames=true 以保证 wire JSON
//     字段是 snake_case，与旧 fallback 等价（init 时全局注册一次）。
//   - operator 透传：kratos middleware 从 *http.Request 头读 X-Operator，注入 ctx；
//     adapter 通过 operatorFromCtx(ctx) 取出。

package server

import (
	"context"
	"encoding/json"
	kratosjson "github.com/go-kratos/kratos/v2/encoding/json"
	stdhttp "net/http"

	"github.com/go-kratos/kratos/v2/encoding"
	"github.com/go-kratos/kratos/v2/middleware"
	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/secr/server/internal/pkg/erros"
	"github.com/secr/server/internal/pkg/i18n"
)

func init() {
	// UseProtoNames=true   → 出参用 proto 字段原名（node_id 而非 nodeId）
	// EmitUnpopulated=false → 不输出未设置字段（与历史 JSON 行为一致；默认是 true，需关掉）
	kratosjson.MarshalOptions.UseProtoNames = true
	kratosjson.MarshalOptions.EmitUnpopulated = false
}

// =================== JSON codec：snake_case ===================

// snakeCaseJSONCodec 注册到 encoding 子系统，覆盖默认 "json" codec。
// 默认 protojson 用 camelCase；我们强制 UseProtoNames=true 以与旧 fallback wire 一致。
//
// 注意：kratos 全局 codec 是单例，本进程内所有 protobuf 出参 JSON 都会受影响；
// agent.proto 的 wire 字段名也是 snake_case，所以全局打开 UseProtoNames 不会破坏 agent 通道。
type snakeCaseJSONCodec struct{}

func (snakeCaseJSONCodec) Marshal(v any) ([]byte, error) {
	if pm, ok := v.(proto.Message); ok {
		return protojson.MarshalOptions{
			UseProtoNames:   true,
			EmitUnpopulated: true, // 保证 list/total/ok 等字段始终出现
		}.Marshal(pm)
	}
	return json.Marshal(v)
}

func (snakeCaseJSONCodec) Unmarshal(data []byte, v any) error {
	if pm, ok := v.(proto.Message); ok {
		return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(data, pm)
	}
	return json.Unmarshal(data, v)
}

func (snakeCaseJSONCodec) Name() string { return "json" }

// 进程启动时一次性注册，覆盖 kratos 默认 json codec
func init() {
	encoding.RegisterCodec(snakeCaseJSONCodec{})
}

// =================== operator / lang middleware ===================

type ctxKey int

const (
	ctxKeyOperator ctxKey = iota + 1
)

// operatorFromCtx 从 ctx 中取 X-Operator；缺省 "anonymous"。
// adapter 用它替代旧的 operatorOf(*http.Request)。
func operatorFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyOperator).(string); ok && v != "" {
		return v
	}
	return "anonymous"
}

// OperatorFromCtx 同 operatorFromCtx 的导出版本，供 openapisrv 等子包使用。
func OperatorFromCtx(ctx context.Context) string { return operatorFromCtx(ctx) }

// KratosMetaMiddleware 把 X-Operator 写入 ctx，并把 i18n lang 也透传一下。
//
// 实现：从 ctx 上拿到原始 *http.Request（kratos transport/http 用 RequestFromServerContext
// 暴露），读 header；外层的 withLang 已经会注入 lang，这里再叠一次保险。
//
// 导出原因：main 在装配 *khttp.Server 时通过 khttp.Middleware(...) 注入。
func KratosMetaMiddleware() middleware.Middleware {
	return func(next middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			if r, ok := khttp.RequestFromServerContext(ctx); ok && r != nil {
				op := r.Header.Get("X-Operator")
				if op == "" {
					op = "anonymous"
				}
				ctx = context.WithValue(ctx, ctxKeyOperator, op)
				if lang := r.Header.Get("Accept-Language"); lang != "" {
					ctx = i18n.WithLang(ctx, lang)
				}
			}
			return next(ctx, req)
		}
	}
}

// =================== Error encoder：兼容旧 wire ===================

// bizError 是 adapter 层用来包装"业务命中 i18n key、希望按特定 status 输出"的错误。
// 例如 GetNode(nil) -> errNotFound("node.not_found") -> 404 + key=node.not_found。
type bizError struct {
	status int
	key    string
}

func (e *bizError) Error() string { return e.key }

// errNotFound 给 adapter 用的便捷构造。
func errNotFound(key string) error { return &bizError{status: stdhttp.StatusNotFound, key: key} }

// ErrNotFound 同 errNotFound 的导出版本，供 openapisrv 等子包使用。
func ErrNotFound(key string) error { return errNotFound(key) }

// ErrUnauthorized 401 错误便捷构造，供登录鉴权失败等场景使用。
func ErrUnauthorized(key string) error {
	return &bizError{status: stdhttp.StatusUnauthorized, key: key}
}

// ErrUnavailable 503 错误便捷构造，供服务未配置等场景使用。
func ErrUnavailable(key string) error {
	return &bizError{status: stdhttp.StatusServiceUnavailable, key: key}
}

// NewKratosErrorEncoder 把任意 error 翻译成与旧 writeBizErr 等价的 wire：
//
//	{ "code": <httpStatus>, "key": <i18nKey>, "message": <localized> }
//
// 优先级：
//  1. *bizError（adapter 自身命中的"业务态"）→ 直接用其 status/key
//  2. erros.ErrToHTTP 命中的 biz error → status/key 由 errcode 表给出
//  3. 其它 → 500 + common.internal
//
// 导出原因：main 在装配 *khttp.Server 时通过 khttp.ErrorEncoder(...) 注入。
func NewKratosErrorEncoder(bundle *i18n.Bundle) khttp.EncodeErrorFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request, err error) {
		status := stdhttp.StatusInternalServerError
		key := "common.internal"

		if be, ok := err.(*bizError); ok {
			status, key = be.status, be.key
		} else {
			s, k := erros.ErrToHTTP(err)
			// ErrToHTTP 兜底返回 500/"common.internal"，与上面默认值一致；命中表里的才有意义
			if s != 0 {
				status, key = s, k
			}
		}

		lang := i18n.FromCtx(r.Context())
		msg := bundle.T(lang, key)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    status,
			"key":     key,
			"message": msg,
		})
	}
}
