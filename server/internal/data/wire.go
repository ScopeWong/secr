// Copyright (c) Secr.
//
// wire.go — data 层 ProviderSet 声明（PR2）。
//
// 设计：
//   - 仅声明 ProviderSet，不绑定接口。data 层保持纯 Repo，不知道 biz 接口。
//   - *Data 仍由 main 通过 data.New(cfg) 直接创建（依赖 *conf.Config，不通过 wire）。
package data

import "github.com/google/wire"

// ProviderSet data 层全部 Repo 构造器集合，供 wire 在 main/cmd 装配阶段引用。
//
// *Data 不在此集合中：它依赖 *conf.Config，由更上层装配后传入。
var ProviderSet = wire.NewSet(
	NewNodeRepo,
	NewAuditRepo,
	NewTaskRepo,
	NewTaskRunRepo,
	NewGlobalConfigRepo,
	NewAlertChannelRepo,
	NewAlertEventRepo,
	NewCallbackLogRepo,
	NewNamespaceRepo,
	NewTaskGroupRepo,
	NewAuthKeyRepo,
	NewClusterTaskRepo,
	NewCallbackHookRepo,
	NewTaskCallbackBindingRepo,
)
