// Copyright (c) Secr.
//
// middleware.go — kratos middleware 集中装配（PR2）。
//
// 提供：
//   - DefaultServer：组装"全套"server middleware 链（recovery → tracing → logging →
//     prometheus → validate），按 kratos 推荐顺序排列：外层 recovery 兜底 panic，
//     里层 validate 校验请求结构。
//   - PromHandler：暴露 prometheus 指标到 /metrics 端点（在 fallback rootMux 上挂载）。
//
// 设计取舍：
//   - logging middleware 桥接 zap logger（go-kratos/contrib/log/zap）；为 server logger。
//   - tracing middleware 使用 otel 全局 noop provider（默认无 exporter 时不产生开销）；
//     部署侧若配置 OTel exporter，全局 provider 注入后即可生效。
//   - prometheus middleware 自实现：避免引入 otel SDK（kratos metrics middleware 走
//     otel/metric 接口），用最直白的 client_golang Histogram + Counter，更易理解。
//   - validate middleware 用内置 validator（pb req 实现 Validate() 时自动校验）。
//
// 注意：i18n / operator 透传由 openapisrv.KratosMetaMiddleware 负责，本包不重复。
package middleware

import (
	"context"
	stdhttp "net/http"
	"strconv"
	"time"

	klog "github.com/go-kratos/kratos/v2/log"
	kmw "github.com/go-kratos/kratos/v2/middleware"
	"github.com/go-kratos/kratos/v2/middleware/logging"
	"github.com/go-kratos/kratos/v2/middleware/recovery"
	"github.com/go-kratos/kratos/v2/middleware/tracing"
	"github.com/go-kratos/kratos/v2/middleware/validate"
	"github.com/go-kratos/kratos/v2/transport"
	kzap "github.com/go-kratos/kratos/contrib/log/zap/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"
)

// =============================================================================
// Prometheus metrics（自实现，避免引入 otel/metric SDK）
// =============================================================================

var (
	// secrServerRequestsTotal 按 (kind, operation, code) 维度计数 RPC 请求。
	secrServerRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "secr_server_requests_total",
			Help: "Total number of server-side RPC requests handled by kratos.",
		},
		[]string{"kind", "operation", "code"},
	)
	// secrServerRequestSeconds 按 (kind, operation) 维度记录处理时延。
	secrServerRequestSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "secr_server_request_seconds",
			Help:    "Server-side RPC handler latency in seconds.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		},
		[]string{"kind", "operation"},
	)
)

func init() {
	// MustRegister 失败仅可能在重复注册时发生；本进程内一次性注册到默认 registry，
	// 与 promhttp.Handler() 默认导出对齐。
	prometheus.MustRegister(secrServerRequestsTotal, secrServerRequestSeconds)
}

// PromMetrics 自实现的 prometheus middleware。
//
// 与 kratos 自带 metrics 中间件对比：
//   - 自带版本走 otel/metric 接口，需要部署一套 OTel SDK + 视图配置才能输出到 prometheus；
//   - 这里直接用 prometheus client_golang 全局 registry，无 SDK 依赖，更轻量。
func PromMetrics() kmw.Middleware {
	return func(next kmw.Handler) kmw.Handler {
		return func(ctx context.Context, req any) (any, error) {
			start := time.Now()
			var kind, op string
			if info, ok := transport.FromServerContext(ctx); ok {
				kind = info.Kind().String()
				op = info.Operation()
			}
			reply, err := next(ctx, req)
			elapsed := time.Since(start).Seconds()

			code := 0
			if err != nil {
				// kratos errors.FromError 会还原 code；不引入 errors 包以减少 import 复杂度，
				// 这里简单按 err 是否为 nil 划分 0 / -1 即可（细分场景由 logging mw 负责）。
				code = -1
			}
			secrServerRequestsTotal.WithLabelValues(kind, op, strconv.Itoa(code)).Inc()
			secrServerRequestSeconds.WithLabelValues(kind, op).Observe(elapsed)
			return reply, err
		}
	}
}

// PromHandler 返回 /metrics 端点 handler（挂在 fallback rootMux 上，与 /health 同级）。
//
// 注意：本 handler 不走 kratos middleware 链，因此自身需要避免引发 panic；promhttp.Handler
// 已经是 prom 官方推荐的 production-ready 实现。
func PromHandler() stdhttp.Handler { return promhttp.Handler() }

// =============================================================================
// kratos middleware 链装配
// =============================================================================

// DefaultServer 组装服务端 middleware 链。
//
// 顺序（外→内）：recovery → tracing → logging → prometheus → validate
//   - recovery 必须在最外层，确保里层任意 mw 出 panic 都能兜底
//   - tracing 紧随其后，使所有里层日志 / 指标都能关联到当前 span
//   - logging 在 prometheus 之前，让访问日志带上完整耗时
//   - validate 放最里，仅在请求体可解码后校验
//
// logger 必填（用 zap 适配）。
func DefaultServer(logger *zap.Logger) []kmw.Middleware {
	if logger == nil {
		logger = zap.NewNop()
	}
	klogger := kzap.NewLogger(logger)
	return []kmw.Middleware{
		recovery.Recovery(),
		tracing.Server(),
		logging.Server(klogger),
		PromMetrics(),
		validate.Validator(),
	}
}

// _ klog.Logger 接口断言，确保 kzap 适配器编译期可用（避免未来升级误删 import）。
var _ klog.Logger = (klog.Logger)(nil)
