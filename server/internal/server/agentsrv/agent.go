// Copyright (c) Secr.
//
// Package agentsrv 持有 Agent 上行通道（/agent/v1/* 与对应 gRPC）的装配。
//
// 职责边界：
//   - 注册 AgentService 的 kratos HTTP / gRPC handler（来自 AgentGRPCAdapter）
//   - PR-Subscribe：构造 SubscriberHub + DispatcherAdapter，并把 dispatcher
//     注入回 biz 层（TaskUsecase / GlobalConfigUsecase）以打通"调度 → push"
//     与"配置变更 → 广播"两条流式通道
//   - 不挂任何 fallback：旧 HTTP handler（handleAgentRegister/Heartbeat/EnvCheck/TaskReport）
//     已下线，所有 /agent/v1/* 由 kratos 接管
//   - 不持有自己的 listener；由 main 把 *khttp.Server 与 *kgrpc.Server 传入
//
// 与 openapisrv 的关系：两者各自向同一个 *khttp.Server 注册自己的 RegisterXxxHTTPServer，
// 共址 :8080；agentsrv 额外向 *kgrpc.Server 注册 :9090 的 gRPC 实现。
package agentsrv

import (
	kgrpc "github.com/go-kratos/kratos/v2/transport/grpc"
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	agentpb "github.com/secr/server/api/gen/agent/v1"
	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/service"
)

// AgentServer 仅做装配 —— 业务实现完全在 AgentGRPCAdapter。
//
// 字段说明：
//   - adapter：HTTP 与 gRPC 共享同一份业务实现
//   - hub：流式下发中心，对外暴露用于测试/观测；生产路径由 dispatcher 间接驱动
//   - dispatcher：biz.TaskDispatcher 的实现，注入给 TaskUsecase / GlobalConfigUsecase
type AgentServer struct {
	adapter    *AgentGRPCAdapter
	hub        *SubscriberHub
	dispatcher *DispatcherAdapter
}

// NewAgentRegister 构造 AgentServer，并把 kratos HTTP/gRPC handler 注册到传入的 srv。
//
// 装配步骤（顺序很重要）：
//  1. 构造 SubscriberHub，注入 NodeUsecase（NodeStatusGateway）+ AgentService
//     （ConfigSnapshotProvider）；
//  2. 构造 DispatcherAdapter（biz.TaskDispatcher），交叉持有 hub + AgentService
//     （TaskFetcher）；
//  3. (*TaskUsecase).SetDispatcher / (*GlobalConfigUsecase).SetDispatcher 完成
//     biz 反向闭环；
//  4. 把 hub 注入 AgentGRPCAdapter，使 Subscribe handler 拿到 hub 引用；
//  5. 把 adapter 注册到 HTTP/gRPC server。
//
// 调用顺序约束：
//   - 必须在 srv 还未 Start 之前调用（kratos http/grpc Server 一旦 Start，
//     再注册 handler 不会生效）
//   - main 中由 wire / 手工装配链都遵守此约束
func NewAgentRegister(
	gcRedp *data.GlobalConfigRepo,
	d *service.Deps,
	taskUC *biz.TaskUsecase,
	gcUC *biz.GlobalConfigUsecase,
	nodeUC *biz.NodeUsecase,
	httpSrv *khttp.Server,
	grpcSrv *kgrpc.Server,
) *AgentServer {
	intv := gcRedp.GetDefaultIntervalSec()
	if intv <= 0 {
		intv = 10
	}

	// === 1. SubscriberHub ===
	// NodeUsecase 实现 NodeStatusGateway；AgentService 实现 ConfigSnapshotProvider。
	// 编译期类型断言放在各自源文件中（biz/node.go、service/agent_service.go）。
	hub := NewSubscriberHub(nodeStatusGateway(nodeUC), configSnapshotProvider(d.AgentService))

	// === 2. DispatcherAdapter ===
	dispatcher := NewDispatcherAdapter(hub, taskFetcher(d.AgentService))

	// === 3. 反向闭环：把 dispatcher 注入回 biz ===
	if taskUC != nil {
		taskUC.SetDispatcher(dispatcher)
	}
	if gcUC != nil {
		gcUC.SetDispatcher(dispatcher)
	}

	// === 4. AgentGRPCAdapter ===
	adapter := NewAgentGRPCAdapter(d.AgentService, d.AgentTaskService, intv, hub)

	// === 5. 注册到 HTTP / gRPC ===
	// HTTP：/agent/v1/{register,heartbeat,env_check,task_report}
	// 注：Subscribe 是 server-streaming，HTTP 路径不暴露（agent 端走 gRPC）。
	agentpb.RegisterAgentServiceHTTPServer(httpSrv, adapter)
	if grpcSrv != nil {
		agentpb.RegisterAgentServiceServer(grpcSrv, adapter)
	}

	return &AgentServer{
		adapter:    adapter,
		hub:        hub,
		dispatcher: dispatcher,
	}
}

// Adapter 暴露 adapter 实例，便于上层观测/注入扩展。
func (s *AgentServer) Adapter() *AgentGRPCAdapter { return s.adapter }

// Hub 暴露 SubscriberHub，给 wire 之外的扩展或测试访问。
func (s *AgentServer) Hub() *SubscriberHub { return s.hub }

// Dispatcher 暴露 DispatcherAdapter。
func (s *AgentServer) Dispatcher() *DispatcherAdapter { return s.dispatcher }

// =============================================================================
// 接口适配辅助：在装配位点显式做类型断言，让"接口由谁实现"在源码上一目了然。
//
// 任一实现端不满足接口时，此处编译报错；避免使用 interface{} 隐式装载。
// =============================================================================

// nodeStatusGateway *biz.NodeUsecase → NodeStatusGateway
func nodeStatusGateway(uc *biz.NodeUsecase) NodeStatusGateway { return uc }

// configSnapshotProvider *service.AgentService → ConfigSnapshotProvider
func configSnapshotProvider(s *service.AgentService) ConfigSnapshotProvider { return s }

// taskFetcher *service.AgentService → TaskFetcher
func taskFetcher(s *service.AgentService) TaskFetcher { return s }
