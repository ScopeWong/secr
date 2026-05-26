// Copyright (c) Secr.
//
// wire_gen.go — 手写版 wire 装配链（替代 wire 自动生成）。
//
// 说明：
//   - 项目里目前没有 wire 二进制可执行环境，此文件按照 cmd/server/wire.go 中
//     声明的 ProviderSet 顺序，手工把 data → biz → service → server → kratos
//     全部串起来，等价于 wire 生成的结果。
//   - build tag `!wireinject` 与 wire.go 互斥；正常 build 走本文件。
//   - 装配遗留下来的"post-wire wiring"（TaskUsecase ↔ TaskGroupUsecase 解环）
//     在末尾通过 SetGroupGateway 闭环。

//go:build !wireinject
// +build !wireinject

package main

import (
	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/pkg/i18n"
	"github.com/secr/server/internal/server/agentsrv"
	"github.com/secr/server/internal/server/openapisrv"
	"github.com/secr/server/internal/service"
	"go.uber.org/zap"
)

// initApp 装配整个 server 应用，返回 *App + cleanup。
//
// cleanup 当前为 noop：data.Data 内部的 *gorm.DB 没有 Close 方法（sqlite 直跑）；
// kratos / sweeper 的关闭由 main 通过 ctx.Cancel + Kratos.Stop 控制。
func initApp(
	cfg *conf.Config,
	logger *zap.Logger,
	bundle *i18n.Bundle,
	d *data.Data,
) (*App, func(), error) {
	// ===== 1. data 层 Repo =====
	nodeRepo := data.NewNodeRepo(d)
	auditRepo := data.NewAuditRepo(d)
	taskRepo := data.NewTaskRepo(d)
	taskRunRepo := data.NewTaskRunRepo(d)
	gcRepo := data.NewGlobalConfigRepo(d)
	alertChRepo := data.NewAlertChannelRepo(d)
	alertEvRepo := data.NewAlertEventRepo(d)
	callbackLogRepo := data.NewCallbackLogRepo(d)
	nsRepo := data.NewNamespaceRepo(d)
	tgRepo := data.NewTaskGroupRepo(d)
	authKeyRepo := data.NewAuthKeyRepo(d)
	clusterTaskRepo := data.NewClusterTaskRepo(d)
	hookRepo := data.NewCallbackHookRepo(d)
	bindingRepo := data.NewTaskCallbackBindingRepo(d)

	// ===== 2. audit recorder =====
	recorder := audit.New(auditRepo)

	// ===== 3. biz 层 usecase =====
	// GlobalConfigUsecase 必须先于其它 usecase（其它 usecase 通过 ConfigProvider 接口反向引用）。
	gcUC := biz.NewGlobalConfigUsecase(gcRepo, recorder, cfg)

	// M8.4：后置注入审计开关源，打开后 Recorder.Record 在
	// GlobalConfig.AuditEnabled==false 时直接 noop。
	recorder.SetSwitchProvider(gcUC)

	alertUC := biz.NewAlertUsecase(alertChRepo, alertEvRepo, recorder, gcUC)
	alertTrigger := biz.ProvideAlertTrigger(alertUC)

	nsUC := biz.NewNamespaceUsecase(nsRepo, nodeRepo, taskRepo, recorder)
	recommender := biz.NewRecommender(nodeRepo, gcUC)
	cbDispatch := biz.NewCallbackDispatcher(callbackLogRepo)
	// 注入全局配置提供者：dispatcher 在 Send 时按 (hook → global → 兜底) 取生效的重试参数。
	cbDispatch.SetConfigProvider(gcUC)
	hookUC := biz.NewCallbackHookUsecase(hookRepo, bindingRepo, recorder)

	nodeUC := biz.NewNodeUsecase(nodeRepo, recorder, gcUC, alertTrigger)

	// TaskUsecase 在构造期 groupGW 喂 nil；末尾再 SetGroupGateway 闭环。
	taskUC := biz.NewTaskUsecase(
		taskRepo, taskRunRepo, nodeRepo, recommender,
		recorder, cbDispatch, alertTrigger,
		nsUC, nil /* TaskGroupGateway: post-wire */, gcUC,
		hookUC,
	)

	// TaskGroupUsecase 持有 TaskScheduler（由 *TaskUsecase 实现）。
	tgUC := biz.NewTaskGroupUsecase(tgRepo, taskRepo, nodeRepo, taskUC, recorder)

	// 闭环：把 TaskGroupGateway（*TaskGroupUsecase 实现）回填到 TaskUsecase。
	taskUC.SetGroupGateway(tgUC)

	authKeyUC := biz.NewAuthKeyUsecase(authKeyRepo, recorder)
	clusterTaskUC := biz.NewClusterTaskUsecase(clusterTaskRepo, recorder, gcUC, cfg)

	// ===== 4. service 层 =====
	agentSvc := service.NewAgentService(nodeUC, taskUC, gcUC)
	agentTaskSvc := service.NewAgentTaskService(taskUC)
	consoleSvc := service.NewConsoleService(nodeUC, gcUC)
	consoleTaskSvc := service.NewConsoleTaskService(taskUC, tgRepo)
	configSvc := service.NewConfigService(gcUC)
	auditSvc := service.NewAuditService(auditRepo)
	alertSvc := service.NewAlertService(alertUC)
	callbackLogSvc := service.NewCallbackLogService(callbackLogRepo)
	callbackHookSvc := service.NewCallbackHookService(hookUC)
	nsSvc := service.NewNamespaceService(nsUC)
	tgSvc := service.NewTaskGroupService(tgUC, taskUC, taskRepo)
	instSvc := service.NewInstanceService(taskRunRepo, taskRepo, tgRepo, nsRepo)
	authKeySvc := service.NewAuthKeyService(authKeyUC)
	clusterTaskSvc := service.NewClusterTaskService(clusterTaskUC)
	runLogSvc := service.NewRunLogService(taskRunRepo, nodeRepo)
	// 与 AgentService 内部共用同一 RunningRegistry：
	// AgentService 心跳路径会调用 s.running.Update 写入运行中任务列表，
	// NodeServiceAdapter.ListRunningTasks 通过 deps.RunningRegistry 读取。
	// 这里复用 agentSvc 内部实例，保证读写一致（不能再 NewRunningRegistry，否则永远读不到 agent 上报）。
	runReg := agentSvc.RunningRegistry()
	wsProxySvc := service.NewWSProxyService(nodeRepo, gcRepo, logger)

	disableSec := provideSweeperDisableSec(cfg)
	sweeper := service.NewSweeperNodeService(nodeUC, taskUC, disableSec, logger)

	deps := &service.Deps{
		AgentService:        agentSvc,
		AgentTaskService:    agentTaskSvc,
		ConsoleService:      consoleSvc,
		ConsoleTaskService:  consoleTaskSvc,
		ConfigService:       configSvc,
		AuditService:        auditSvc,
		AlertService:        alertSvc,
		CallbackLogService:  callbackLogSvc,
		CallbackHookService: callbackHookSvc,
		NamespaceService:    nsSvc,
		TaskGroupService:    tgSvc,
		InstanceService:     instSvc,
		AuthKeyService:      authKeySvc,
		ClusterTaskService:  clusterTaskSvc,
		RunLogService:       runLogSvc,
		RunningRegistry:     runReg,
		WSProxyService:      wsProxySvc,
		SweeperNodeService:  sweeper,
	}

	// ===== 5. server transport =====
	httpSrv := openapisrv.ProvideHttpServer(cfg, bundle, authKeyUC, logger)
	grpcSrv := openapisrv.ProvideGrpcServer(cfg, authKeyUC, logger)

	// 副作用注册：把全部 OpenAPI service 注册到 HTTP/gRPC。
	openapisrv.NewOpenApiRegister(deps, httpSrv, grpcSrv, cfg, logger)
	// 副作用注册：补 stdlib HTTP 端点（WS proxy / 日志下载 / proto.zip），
	// 这些端点 protoc-gen-go-http 无法承载（劫持连接 / 二进制流）。
	openapisrv.RegisterStdlibHandlers(httpSrv, cfg, logger, deps.WSProxyService, deps.RunLogService)
	// M10：MySQL 回调相关辅助端点（test-mysql / preview-mysql-sql / tasks/with-callback）。
	openapisrv.RegisterCallbackStdlibHandlers(httpSrv)
	// 副作用注册：把 AgentService 注册到 HTTP/gRPC（agent 上行通道），同时
	// 装配 SubscriberHub + DispatcherAdapter 并注入回 taskUC / gcUC（PR-Subscribe）。
	agentReg := agentsrv.NewAgentRegister(gcRepo, deps, taskUC, gcUC, nodeUC, httpSrv, grpcSrv)

	// ===== 6. 顶层容器 =====
	staticServer := provideStaticServer(cfg)
	kratosApp := provideKratosApp(httpSrv, grpcSrv, agentReg, logger)

	app := &App{
		Kratos:  kratosApp,
		Sweeper: sweeper,
		Static:  staticServer,
		GCUC:    gcUC,
	}

	// 兼容 main.go 中仍在引用的 staticSrv 全局变量。
	staticSrv = staticServer

	cleanup := func() {
		// 目前无显式资源需要释放：
		//   - data.Data 内 sqlite 进程随 main 退出关闭
		//   - kratos.Stop 由 main 通过 ctx 触发
		//   - sweeper 通过 ctx.Cancel 退出
	}
	return app, cleanup, nil
}

// 编译期断言：确保 audit.ProvideAuditRecorder 被引用（让 wire.go 中的 import 不变成幻引用）。
var _ = audit.ProvideAuditRecorder
