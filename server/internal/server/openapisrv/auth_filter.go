// Copyright (c) Secr.
//
// auth_filter.go — OpenAPI 第三方调用 / 控制台 session 鉴权。
//
// 设计要点：
//   - kratos middleware 仅作用于 protoc-gen-go-http 生成的路由，stdlib HandleFunc
//     注册的 ws / 日志下载 / proto.zip 都不会经过；为了"统一拦截控制台 + 第三方"，
//     这里做成 khttp.FilterFunc（stdlib http.Handler 层），覆盖所有 /api/v1/* 路径。
//   - gRPC 侧用 kmw.Middleware 等价实现，从 metadata.authorization 取 token。
//
// 鉴权策略（HTTP 与 gRPC 一致）：
//   1. 白名单路径（健康检查 / 登录 / WS 升级入口）直接放行；
//   2. 提取 Authorization: Bearer <token>；
//   3. 依次匹配：
//        a) cfg.Auth.Tokens[]              —— yaml 兜底 token（程序化对接的脚本/CI 用）
//        b) AuthKeyUsecase.Verify(active)  —— DB 中由控制台签发的 AuthKey
//        c) VerifySessionToken(...)        —— 控制台账号密码登录后的 HMAC session
//      命中任一即放行；
//   4. require_for_console=false 时，未带 Authorization 直接放行（保留旧行为，
//      便于未鉴权的本地脚本继续可用）；require_for_console=true 时一律强制；
//   5. 带了 Authorization 但全部失败 → 401 + {"key":"common.unauthorized"}（无论开关）。
//
// 这样：
//   - 已有的"默认带 yaml 兜底 token 的脚本"不受影响；
//   - 10_authkey_3rdparty.sh 期望的"key disabled / deleted → 401"得以满足；
//   - 前端登录态走 session token 也不会被拒。
//
// 之所以"带错误 Authorization 一律 401"而不是放行：错误 token 应当主动拒绝，
// 否则第三方可能误以为校验生效但实际上一直走兜底放行，反而更危险。

package openapisrv

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	stdhttp "net/http"
	"strings"

	kmw "github.com/go-kratos/kratos/v2/middleware"
	ktransport "github.com/go-kratos/kratos/v2/transport"
	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"go.uber.org/zap"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/pkg/i18n"
	"github.com/secr/server/internal/server"
)

// authPublicPaths HTTP 白名单：这些路径无须鉴权即可访问。
//
// 仅放行"必须匿名访问"的最小集合：
//   - /health                         — 健康检查（k8s liveness 等）
//   - /api/v1/auth/login              — 登录入口本身不可能要求 Authorization
//   - 节点 WebSocket 升级 (/ws 结尾) — 浏览器 WS 升级请求不会带 Authorization；
//     由 WS 反代内部的 ws_session_secret 自行校验。
//
// 注意：/agent/v1/* 是 agent 上行通道，由 agentsrv 自己注册路由，
// 不受 openapisrv 这里的 filter 拦截（agent 走 conf.Auth.Tokens 中的 agent token）。
// 静态资源 / SPA 通过 NotFoundHandler 兜底，也不会进入 OpenAPI filter（路径不以 /api/v1/ 开头）。
var authPublicPaths = map[string]struct{}{
	"/health":             {},
	"/api/v1/auth/login":  {},
}

// isAuthPublicPath 判断给定 HTTP 请求是否豁免鉴权。
func isAuthPublicPath(path string) bool {
	if _, ok := authPublicPaths[path]; ok {
		return true
	}
	// WebSocket 升级入口（精确路径模板：/api/v1/nodes/{id}/ws）。
	if strings.HasPrefix(path, "/api/v1/nodes/") && strings.HasSuffix(path, "/ws") {
		return true
	}
	return false
}

// extractBearerToken 从 Authorization 头提取 Bearer token。
//
// 兼容 "Bearer xxx" / "bearer xxx" / 直接 "xxx" 三种写法；
// 返回去除首尾空白后的 token 明文；空串表示未携带。
func extractBearerToken(authz string) string {
	authz = strings.TrimSpace(authz)
	if authz == "" {
		return ""
	}
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return authz
}

// matchYamlToken 用常量时间比较 token 是否命中 yaml 兜底集合。
//
// scope 暂不过滤：yaml token 历史上是 openapi 全权限兜底，与 AuthKey 区分；
// 后续如需细分 scope，可在此叠加判断。
func matchYamlToken(cfg *conf.Config, token string) bool {
	for _, t := range cfg.Auth.Tokens {
		if t.Token == "" {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(t.Token), []byte(token)) == 1 {
			return true
		}
	}
	return false
}

// authVerify 把 token 依次过 yaml / DB AuthKey / console session 三条路径。
//
// 任意一条命中即视为有效；返回 (principal, scope, ok)。principal/scope 仅作
// 调试日志使用（暂不写入 ctx；需要时再补 ctx key）。
func authVerify(ctx context.Context, cfg *conf.Config, ukAuth *biz.AuthKeyUsecase, token string) (string, string, bool) {
	if token == "" {
		return "", "", false
	}
	// 1) yaml 兜底
	if matchYamlToken(cfg, token) {
		return "yaml", "openapi", true
	}
	// 2) DB AuthKey（active）
	if ukAuth != nil {
		if rec, err := ukAuth.Verify(ctx, token); err == nil && rec != nil {
			return rec.Name, rec.Scope, true
		}
	}
	// 3) 控制台 session token（HMAC）
	cc := cfg.Auth.Console
	if cc.SessionSecret != "" {
		if user, err := VerifySessionToken(cc.SessionSecret, token); err == nil && user != "" {
			return user, "console", true
		}
	}
	return "", "", false
}

// writeUnauthorized 与 NewKratosErrorEncoder 输出格式保持一致：
//
//	{ "code": 401, "key": "common.unauthorized", "message": <localized> }
func writeUnauthorized(w stdhttp.ResponseWriter, r *stdhttp.Request, bundle *i18n.Bundle) {
	const key = "common.unauthorized"
	// lang 优先取 ctx；filter 在 KratosMetaMiddleware 之前也跑，所以兜底从 header 直接读。
	lang := i18n.FromCtx(r.Context())
	if lang == "" {
		lang = r.Header.Get("Accept-Language")
	}
	msg := bundle.T(lang, key)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(stdhttp.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    stdhttp.StatusUnauthorized,
		"key":     key,
		"message": msg,
	})
}

// authHTTPFilter 装配 OpenAPI HTTP 鉴权 filter。
//
// 仅拦截 /api/v1/* 路径（前缀匹配）：
//   - 命中白名单 → 放行；
//   - 未带 Authorization：require=true → 401；require=false → 放行；
//   - 带 Authorization 但全部校验失败 → 一律 401（无论 require 开关）。
//
// 其它路径（agent 上行 /agent/v1/*、SPA、静态资源、/health）一律放行。
func authHTTPFilter(
	cfg *conf.Config,
	ukAuth *biz.AuthKeyUsecase,
	bundle *i18n.Bundle,
	logger *zap.Logger,
) khttp.FilterFunc {
	require := cfg.Auth.RequireForConsole
	return func(next stdhttp.Handler) stdhttp.Handler {
		return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
			path := r.URL.Path
			// 仅拦控制台 OpenAPI 路径；其余（/agent/v1/*、静态、SPA）原样放行。
			if !strings.HasPrefix(path, "/api/v1/") {
				next.ServeHTTP(w, r)
				return
			}
			if isAuthPublicPath(path) {
				next.ServeHTTP(w, r)
				return
			}

			authz := r.Header.Get("Authorization")
			token := extractBearerToken(authz)

			if token == "" {
				if !require {
					// 兼容旧行为：require=false 时未鉴权也放行。
					next.ServeHTTP(w, r)
					return
				}
				logger.Debug("openapi auth: missing Authorization", zap.String("path", path))
				writeUnauthorized(w, r, bundle)
				return
			}

			if _, _, ok := authVerify(r.Context(), cfg, ukAuth, token); !ok {
				logger.Debug("openapi auth: invalid token",
					zap.String("path", path),
					zap.Int("token_len", len(token)))
				writeUnauthorized(w, r, bundle)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// =====================================================================
// gRPC 端鉴权 middleware
// =====================================================================

// authGRPCMiddleware gRPC 侧鉴权：从 metadata 取 authorization，复用 authVerify。
//
// kratos gRPC server 透传 metadata 到 ctx，可通过 kgrpc.FromServerContext 取
// transport，再通过 transport.RequestHeader().Get("authorization") 读取。
//
// 与 HTTP 一致：require=false 时未带 Authorization 放行；带了但全部失败 → Unauthenticated。
func authGRPCMiddleware(
	cfg *conf.Config,
	ukAuth *biz.AuthKeyUsecase,
	logger *zap.Logger,
) kmw.Middleware {
	require := cfg.Auth.RequireForConsole
	return func(next kmw.Handler) kmw.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, ok := ktransport.FromServerContext(ctx)
			if !ok || tr == nil {
				// 非 kratos transport 调用（理论上不会发生）—— 直接放行
				return next(ctx, req)
			}
			// gRPC metadata key 大小写不敏感；我们读小写。
			op := tr.Operation()
			authz := tr.RequestHeader().Get("authorization")
			token := extractBearerToken(authz)

			// 仅拦截 OpenAPI 控制台接口（package secr.openapi.v1.*）。
			// Agent 上行（package secr.agent.v1.AgentService）共址同一 gRPC server，
			// 但有自己的鉴权逻辑（agent token），这里直接放行避免误拦。
			if !strings.HasPrefix(op, "/secr.openapi.v1.") {
				return next(ctx, req)
			}

			// 登录 / 登出接口的全限定名以 AuthService/Login 结尾。
			if strings.HasSuffix(op, "/Login") || strings.HasSuffix(op, "/Logout") {
				return next(ctx, req)
			}

			if token == "" {
				if !require {
					return next(ctx, req)
				}
				logger.Debug("openapi grpc auth: missing authorization",
					zap.String("op", op))
				return nil, errUnauthenticated()
			}
			if _, _, ok := authVerify(ctx, cfg, ukAuth, token); !ok {
				logger.Debug("openapi grpc auth: invalid token",
					zap.String("op", op),
					zap.Int("token_len", len(token)))
				return nil, errUnauthenticated()
			}
			return next(ctx, req)
		}
	}
}

// errUnauthenticated 与 HTTP 端 writeUnauthorized 等价的 gRPC 错误。
//
// 复用 server.ErrUnauthorized 走 *bizError 路径，在 HTTP 透出时也是 401；
// 在 gRPC 透出时由 kratos 自动映射为 Unauthenticated 状态码。
func errUnauthenticated() error {
	return server.ErrUnauthorized("common.unauthorized")
}
