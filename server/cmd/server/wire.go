//go:build wireinject
// +build wireinject

// wire.go — wire injector 声明（PR2）。
//
// 通过 `wire` 命令（github.com/google/wire/cmd/wire）从本文件生成 wire_gen.go：
//
//	cd server && go run github.com/google/wire/cmd/wire ./cmd/server
//	# 或：cd server/cmd/server && wire
//
// initApp 是唯一暴露给 main 的 injector：接受运行时基础对象（cfg / logger / bundle / data），
// 返回完整装配好的 *App + cleanup 函数。
//
// 装配顺序由 wire 自动按 provider 的入参依赖推导：
//  1. data.ProviderSet → 全部 *Repo
//  2. provideAuditRecorder → *audit.Recorder
//  3. biz.ProviderSet → 全部 *Usecase + ConfigProvider/NamespaceBindingProvider/TaskScheduler 绑定
//  4. service.ProviderSet → 全部 *Service
//  5. provideOpenAPIServer / provideHTTPServer / provideGRPCServer → kratos transport
//  6. provideRegistered → openapisrv.Register + agentsrv.New 副作用
//  7. provideKratosApp → *kratos.App
//  8. provideTaskUsecaseLinked → SetGroupGateway 闭环
//  9. provideSweeper / provideApp → 容器
//
// 注：本文件仅在 build tag wireinject 下编译；正常 build 走 wire_gen.go（由 wire 生成）。
package main

import (
	"github.com/google/wire"
	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/server/agentsrv"
	"github.com/secr/server/internal/server/openapisrv"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/pkg/i18n"
	"github.com/secr/server/internal/service"
	"go.uber.org/zap"
)

// initApp wire injector（实际函数体由 wire_gen.go 提供，此处仅签名 + wire.Build 占位）。
func initApp(
	cfg *conf.Config,
	logger *zap.Logger,
	bundle *i18n.Bundle,
	d *data.Data,
) (*App, func(), error) {
	panic(wire.Build(
		// 派生标量参数 / 适配 provider
		audit.ProvideAuditRecorder,
		// 各包 ProviderSet
		data.ProviderSet,
		biz.ProviderSet,
		// 服务 Agent 上报的service集合
		service.ProviderAgentSet,
		// 服务集群及任务管理的service集合
		service.ProviderClusterSet,
		service.ProviderDeps,
		// kratos / 子域 server / 容器
		agentsrv.NewAgentRegister,
		openapisrv.ProvideGrpcServer,
		openapisrv.ProvideHttpServer,
		openapisrv.NewOpenApiRegister,
	))
}
