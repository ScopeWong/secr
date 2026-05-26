package openapisrv

import (
	"bytes"
	"io"
	kmw "github.com/go-kratos/kratos/v2/middleware"
	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/pkg/i18n"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/server/middleware"
	"go.uber.org/zap"
	stdhttp "net/http"
	"net/url"
	"strings"
	"time"
)

// StaticHandlerProvider 由 cmd/server 注入的"前端静态资源 + SPA fallback" handler 构造器。
//
// 解耦目的：openapisrv 不直接依赖 cmd/server 的 BuildStaticHandler；
// 由 wire 在 ProvideHttpServer 调用前提供同名函数变量即可。
// 当返回 nil 时 ProvideHttpServer 不挂 NotFoundHandler，行为退化为旧版（404 by kratos）。
var StaticHandlerProvider func(dir string) stdhttp.Handler

// ProvideHttpServer 装配单一 *khttp.Server。
//
// middleware 链：openapisrv.KratosMetaMiddleware（i18n + operator 透传）
// → middleware.DefaultServer（recovery / tracing / logging / prometheus / validate）。
//
// NotFoundHandler：当 cfg.Server.WebDir 非空且 StaticHandlerProvider 已注入时，
// 用前端静态资源 + SPA history fallback 兜底 —— 实现"前后端同源同端口"：
//   - /api/v1/*、/agent/v1/* 命中 kratos 注册路由；
//   - /、/login、/dashboard、/assets/* 等未命中 kratos 的请求统一回退到前端 SPA。
//
// 仍保留独立 :8081 静态 server 的可选性（cfg.Server.WebAddr 非空时启动），
// 用于希望前后端走不同端口的部署场景；两者可同时存在，互不冲突。
func ProvideHttpServer(
	cfg *conf.Config,
	bundle *i18n.Bundle,
	ukAuth *biz.AuthKeyUsecase,
	logger *zap.Logger,
) *khttp.Server {
	mws := append(
		[]kmw.Middleware{server.KratosMetaMiddleware()},
		middleware.DefaultServer(logger)...,
	)

	opts := []khttp.ServerOption{
		khttp.Address(cfg.Server.HTTPAddr),
		khttp.Timeout(time.Duration(cfg.Server.Timeout) * time.Millisecond),
		khttp.ErrorEncoder(server.NewKratosErrorEncoder(bundle)),
		// Filter 顺序：page query 改写 → 空 body 注入 → 鉴权。
		// 鉴权放最后是因为它需要看到最终的请求路径（前两个 filter 不改 path），
		// 且若校验失败应直接短路返回 401，不必走后续 binding 路径。
		khttp.Filter(
			flatPageQueryFilter(),
			emptyJSONBodyFilter(),
			authHTTPFilter(cfg, ukAuth, bundle, logger),
		),
		khttp.Middleware(mws...),
	}

	// 把前端静态资源挂到 kratos NotFoundHandler，实现单端口前后端合并。
	// 两条路径：
	//   - cfg.Server.WebDir 非空：磁盘 SPA 目录（开发模式）
	//   - cfg.Server.WebDir 为空：仍尝试调一次（StaticHandlerProvider 内部会探测 embed FS，
	//     有 //go:embed 嵌入产物时返回 embed handler；无产物时返回 nil）
	// 任意一条成功拿到非 nil handler 都挂载，并日志记录来源。
	if StaticHandlerProvider != nil {
		if h := StaticHandlerProvider(cfg.Server.WebDir); h != nil {
			opts = append(opts, khttp.NotFoundHandler(h))
			source := "disk:" + cfg.Server.WebDir
			if strings.TrimSpace(cfg.Server.WebDir) == "" {
				source = "embed"
			}
			logger.Info("kratos http: web fallback mounted",
				zap.String("addr", cfg.Server.HTTPAddr),
				zap.String("source", source))
		}
	}

	return khttp.NewServer(opts...)
}

// flatPageQueryFilter 把前端约定的平铺分页 query 兼容为 proto 嵌套 PageReq 字段。
//
// 背景：
//   - 所有 *List* 接口的 proto 把分页字段定义为 `PageReq page = N;`，kratos 生成的
//     HTTP handler 在 middleware 链之前调用 ctx.BindQuery(&in)。
//   - 平铺的 ?page=1&size=20 在 BindQuery 内部走 reflection 时无法注入到嵌套字段
//     *PageReq，最终返回 binding error，被 ErrorEncoder 兜底成 500
//     {"key":"common.internal_error"}，且因为错误发生在 mw 之前，logging.Server
//     根本看不到这次调用，问题极难定位。
//
// 处理：在最外层 stdlib filter 里把 ?page=N&size=M 改写为 ?page.page=N&page.size=M
// （仅当请求里没有显式的 page.page / page.size 时才改写，避免覆盖更明确的写法）。
//
// 设计取舍：
//   - 仅特化 page / size 两个 key，不影响其它平铺参数（keyword/status/state/...）；
//   - 改写仅作用于 query，不动 body / header；
//   - 用 stdlib filter 而非 kratos middleware：这样在 BindQuery 之前生效，正好
//     覆盖 generated handler 的解码缺口。
//
// 与前端约定保持一致：web 端无需改动 ?page=&size= 的写法。
func flatPageQueryFilter() khttp.FilterFunc {
	return func(next stdhttp.Handler) stdhttp.Handler {
		return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
			if raw := r.URL.RawQuery; raw != "" {
				if vs, err := url.ParseQuery(raw); err == nil {
					changed := false
					// page → page.page；仅当 page.page 未显式指定时才搬迁
					if v := vs.Get("page"); v != "" && vs.Get("page.page") == "" {
						vs.Set("page.page", v)
						vs.Del("page")
						changed = true
					}
					// size → page.size；仅当 page.size 未显式指定时才搬迁
					if v := vs.Get("size"); v != "" && vs.Get("page.size") == "" {
						vs.Set("page.size", v)
						vs.Del("size")
						changed = true
					}
					if changed {
						r.URL.RawQuery = vs.Encode()
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
// emptyJSONBodyFilter 为"无参 POST"补一个空 JSON body，避免 ctx.Bind 解码失败 → 500。
//
// 背景：
//   - kratos 由 protoc-gen-go-http 为带 body 的 POST 生成的 handler 会调用
//     ctx.Bind(&in)，本质是 json.NewDecoder(req.Body).Decode(&in)。
//   - 对于 enable / disable / submit / delete_draft / test 这类"路径参数即全部入参"
//     的接口，业务上允许调用方不带 body；但 client 不带 body 时 Content-Length=0，
//     Decode 返回 io.EOF → kratos 把 binding error 映射成 common.internal_error/500。
//   - 强制要求 client 都带 `{}` 不现实（curl/CLI/SDK 行为各异），脚本和文档也已经
//     按"无 body POST"形式约定。
//
// 处理：在最外层 stdlib filter 里，对方法 == POST 且 Content-Length == 0
// 的 /api/v1/* 请求，注入空 JSON body `{}`；不影响其它方法或带 body 的请求。
//
// 不处理 GET/PUT/DELETE/PATCH（kratos 对这些方法的 binding 不强制要求 body）。
//
// 与 ctx.BindVars / ctx.BindQuery 兼容：路径参数与查询参数仍由它们解析，
// 此 filter 只兜底 body 解码。
func emptyJSONBodyFilter() khttp.FilterFunc {
	return func(next stdhttp.Handler) stdhttp.Handler {
		return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
			if r.Method == stdhttp.MethodPost &&
				strings.HasPrefix(r.URL.Path, "/api/v1/") &&
				r.ContentLength == 0 &&
				!strings.HasSuffix(r.URL.Path, "/ws") {
				// 仅当 body 为空时注入 `{}`；不动已有 body。
				r.Body = io.NopCloser(bytes.NewReader([]byte("{}")))
				r.ContentLength = 2
				if r.Header.Get("Content-Type") == "" {
					r.Header.Set("Content-Type", "application/json; charset=utf-8")
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
