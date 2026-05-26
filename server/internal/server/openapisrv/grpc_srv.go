// Copyright (c) Secr.
//
// grpc_srv.go — 装配 kratos *kgrpc.Server。
//
// 与 ProvideHttpServer 平级：
//   - HTTP / gRPC 各自一个 transport server，监听不同端口（httpSrv = cfg.Server.HTTPAddr，
//     grpcSrv = cfg.Server.GRPCAddr）；
//   - 两者复用同一条业务 middleware 链：先 KratosMetaMiddleware（i18n + operator 透传），
//     再 middleware.DefaultServer（recovery / tracing / logging / prometheus / validate）；
//   - 错误编码：HTTP 走自定义 ErrorEncoder（兼容旧 wire JSON）；gRPC 默认 protobuf 状态码。
//
// 注意：cfg.Server.GRPCAddr 缺省时退化到 ":9090"，避免 zero 值导致 listener bind 失败。
package openapisrv

import (
	"time"

	kmw "github.com/go-kratos/kratos/v2/middleware"
	kgrpc "github.com/go-kratos/kratos/v2/transport/grpc"
	"go.uber.org/zap"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/server/middleware"
)

// ProvideGrpcServer 装配 *kgrpc.Server。
//
// middleware 链与 HTTP 一致；不附加 ErrorEncoder（kratos gRPC 的错误转换由
// errors.FromError + grpc.Status 自动完成，bizError 在 HTTP 侧才有意义）。
//
// 鉴权：以 kmw.Middleware 形式插在 KratosMetaMiddleware 之后、业务 middleware
// 链之前，逻辑与 HTTP 端 authHTTPFilter 一致（yaml token / DB AuthKey / console
// session 三选一通过；require_for_console=false 时未带 Authorization 放行）。
func ProvideGrpcServer(
	cfg *conf.Config,
	ukAuth *biz.AuthKeyUsecase,
	logger *zap.Logger,
) *kgrpc.Server {
	addr := cfg.Server.GRPCAddr
	if addr == "" {
		addr = ":9090"
	}

	mws := []kmw.Middleware{
		server.KratosMetaMiddleware(),
		authGRPCMiddleware(cfg, ukAuth, logger),
	}
	mws = append(mws, middleware.DefaultServer(logger)...)

	return kgrpc.NewServer(
		kgrpc.Address(addr),
		kgrpc.Timeout(time.Duration(cfg.Server.Timeout)*time.Millisecond),
		kgrpc.Middleware(mws...),
	)
}
