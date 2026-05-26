// Copyright (c) Secr.
//
// openapi.go — 把所有 OpenAPI service 注册到 kratos HTTP / gRPC server。
//
// 每个 service 走同一个套路：
//   1. New<Name>Adapter(...) 构造 adapter（adapter 嵌入 Unimplemented* 提供向前兼容）；
//   2. RegisterXxxServiceServer(grpcSrv, adapter)        // gRPC
//      RegisterXxxServiceHTTPServer(httpSrv, adapter)    // HTTP（kratos 自动从 proto google.api.http 注解生成 handler）
//
// adapter 拆分：
//   - openapi_adapter.go         AlertService（单独，含 callback log + tasks 三依赖构造）
//   - openapi_adapters.go        Node/Task/Audit/AuthKey/ClusterTask/TaskGroup/Instance
//   - openapi_adapters_extra.go  Namespace/Config/Auth/Docs（本轮新增）
//
// data.*/service.* → proto 的字段映射统一在 openapi_adapter_helpers.go。

package openapisrv

import (
	kgrpc "github.com/go-kratos/kratos/v2/transport/grpc"
	khttp "github.com/go-kratos/kratos/v2/transport/http"
	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/service"
	"go.uber.org/zap"
)

// NewOpenApiRegister 注册所有 OpenAPI service 到 kratos HTTP / gRPC server。
//
// 调用方约定：返回值无意义，main 在 wire 装配阶段同步调用即可（kratos srv 自身的
// Start 仍由 main 触发）。
//
// cfg/logger 给 AuthServiceAdapter / DocsServiceAdapter 使用（控制台账号密码登录、proto 清单）。
func NewOpenApiRegister(d *service.Deps, httpSrv *khttp.Server, grpcSrv *kgrpc.Server, cfg *conf.Config, logger *zap.Logger) {
	// ---- AlertService（含告警渠道、事件、回调日志）----
	alertAdapter := NewAlertServiceAdapter(d.AlertService, d.CallbackLogService, d.ConsoleTaskService)
	openapipb.RegisterAlertServiceServer(grpcSrv, alertAdapter)
	openapipb.RegisterAlertServiceHTTPServer(httpSrv, alertAdapter)

	// ---- NodeService（节点 CRUD + 节点 running tasks）----
	nodeAdapter := NewNodeServiceAdapter(d.ConsoleService, d.RunningRegistry)
	openapipb.RegisterNodeServiceServer(grpcSrv, nodeAdapter)
	openapipb.RegisterNodeServiceHTTPServer(httpSrv, nodeAdapter)

	// ---- TaskService（控制台任务管理）----
	taskAdapter := NewTaskServiceAdapter(d.ConsoleTaskService, d.TaskGroupService)
	openapipb.RegisterTaskServiceServer(grpcSrv, taskAdapter)
	openapipb.RegisterTaskServiceHTTPServer(httpSrv, taskAdapter)

	// ---- AuditService（审计日志）----
	auditAdapter := NewAuditServiceAdapter(d.AuditService)
	openapipb.RegisterAuditServiceServer(grpcSrv, auditAdapter)
	openapipb.RegisterAuditServiceHTTPServer(httpSrv, auditAdapter)

	// ---- AuthKeyService（API Key 管理）----
	authKeyAdapter := NewAuthKeyServiceAdapter(d.AuthKeyService)
	openapipb.RegisterAuthKeyServiceServer(grpcSrv, authKeyAdapter)
	openapipb.RegisterAuthKeyServiceHTTPServer(httpSrv, authKeyAdapter)

	// ---- ClusterTaskService（集群任务：远程安装 Agent 等）----
	clusterTaskAdapter := NewClusterTaskServiceAdapter(d.ClusterTaskService)
	openapipb.RegisterClusterTaskServiceServer(grpcSrv, clusterTaskAdapter)
	openapipb.RegisterClusterTaskServiceHTTPServer(httpSrv, clusterTaskAdapter)

	// ---- TaskGroupService（任务组）----
	taskGroupAdapter := NewTaskGroupServiceAdapter(d.TaskGroupService)
	openapipb.RegisterTaskGroupServiceServer(grpcSrv, taskGroupAdapter)
	openapipb.RegisterTaskGroupServiceHTTPServer(httpSrv, taskGroupAdapter)

	// ---- InstanceService（提交实例 / TaskRun 列表）----
	instanceAdapter := NewInstanceServiceAdapter(d.InstanceService)
	openapipb.RegisterInstanceServiceServer(grpcSrv, instanceAdapter)
	openapipb.RegisterInstanceServiceHTTPServer(httpSrv, instanceAdapter)

	// ---- NamespaceService（命名空间 CRUD + 节点绑定）----
	namespaceAdapter := NewNamespaceServiceAdapter(d.NamespaceService)
	openapipb.RegisterNamespaceServiceServer(grpcSrv, namespaceAdapter)
	openapipb.RegisterNamespaceServiceHTTPServer(httpSrv, namespaceAdapter)

	// ---- ConfigService（全局配置）----
	configAdapter := NewConfigServiceAdapter(d.ConfigService)
	openapipb.RegisterConfigServiceServer(grpcSrv, configAdapter)
	openapipb.RegisterConfigServiceHTTPServer(httpSrv, configAdapter)

	// ---- AuthService（控制台账号密码登录 / 登出，已 proto 化）----
	authAdapter := NewAuthServiceAdapter(cfg, logger)
	openapipb.RegisterAuthServiceServer(grpcSrv, authAdapter)
	openapipb.RegisterAuthServiceHTTPServer(httpSrv, authAdapter)

	// ---- DocsService（proto 文件清单）----
	docsAdapter := NewDocsServiceAdapter(cfg, logger)
	openapipb.RegisterDocsServiceServer(grpcSrv, docsAdapter)
	openapipb.RegisterDocsServiceHTTPServer(httpSrv, docsAdapter)

	// ---- CallbackHookService（M11：任务回调方式 CRUD + 试连 + SQL 预览）----
	callbackHookAdapter := NewCallbackHookServiceAdapter(d.CallbackHookService)
	openapipb.RegisterCallbackHookServiceServer(grpcSrv, callbackHookAdapter)
	openapipb.RegisterCallbackHookServiceHTTPServer(httpSrv, callbackHookAdapter)
}
