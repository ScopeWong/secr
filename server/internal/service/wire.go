// Copyright (c) Secr.
//
// wire.go — service 层 ProviderSet 声明（PR2）。
//
// 设计：
//   - 把全部 *Service 构造器纳入 ProviderSet。所有依赖类型均为 *Usecase / *data.Repo /
//     基础类型，wire 可以靠类型自动注入。
//   - WSProxyService 的 wsToken string 在 main 侧用 WSToken 强类型别名喂值；
//     这里 WSProxyService 接受原 string，由 main 派生 provider 转一手。
//   - log *zap.Logger 由 main 直接 provide。
package service

import (
	"github.com/google/wire"
)

// ProviderServicesSet service 层全部 Service 构造器集合。
//
// 注：NewWSProxyService 接受 wsToken string；wire injector 中由 main 包的 provider
// 把 WSToken 别名 unwrap 后送进去（避免与 ServerBaseURL 等 string 撞类型）。
var ProviderServicesSet = wire.NewSet(
	NewAgentService,
	NewAgentTaskService,

	NewConsoleService,
	NewConsoleTaskService,
	NewConfigService,
	NewAuditService,
	NewAlertService,
	NewCallbackLogService,
	NewCallbackHookService,
	NewNamespaceService,
	NewTaskGroupService,
	NewInstanceService,
	NewAuthKeyService,
	NewClusterTaskService,
	NewRunLogService,
	NewRunningRegistry,
	NewWSProxyService,
	NewSweeperNodeService,
)

type Deps struct {
	*AgentService
	*AgentTaskService

	*ConsoleService
	*ConsoleTaskService
	*ConfigService
	*AuditService
	*AlertService
	*CallbackLogService
	*CallbackHookService
	*NamespaceService
	*TaskGroupService
	*InstanceService
	*AuthKeyService
	*ClusterTaskService
	*RunLogService
	*RunningRegistry

	*WSProxyService
	*SweeperNodeService
}

var ProviderDeps = wire.NewSet(new(*Deps), )
