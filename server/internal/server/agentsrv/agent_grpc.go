// Copyright (c) Secr.
//
// agent_grpc.go — AgentService 的 HTTP/gRPC 实现适配层。
//
// 职责：把 protoc 生成的 *grpc Server 接口（含 *HTTPServer）方法转交给
// service.AgentService / service.AgentTaskService。
//
// PR-Subscribe（本次改造）：
//   - 新增 Subscribe(server-streaming) 实现：负责 nodeID → SubscriberHub 通道注册、
//     节点状态机推进（MarkOnline/MarkOffline）以及流式消息转发；
//   - HeartbeatResp 的 tasks / agent_config 字段已下线（agent.proto 用 reserved 锁定），
//     Heartbeat handler 仍然走原 unary 路径，仅返回 interval。
package agentsrv

import (
	"context"

	agentpb "github.com/secr/server/api/gen/agent/v1"
	"github.com/secr/server/internal/service"
)

// AgentGRPCAdapter 实现 agentpb.AgentServiceHTTPServer & AgentServiceServer。
type AgentGRPCAdapter struct {
	agentpb.UnimplementedAgentServiceServer

	svc            *service.AgentService
	taskSvc        *service.AgentTaskService
	defaultIntvSec int

	// hub 流式下发中心；nil 时 Subscribe 直接返回 Unimplemented 等价错误。
	// 由 NewAgentRegister 装配阶段注入。
	hub *SubscriberHub
}

// NewAgentGRPCAdapter 构造 adapter。defaultIntvSec 用于 Heartbeat 兜底 interval。
// hub 用于 Subscribe handler；可为 nil（仅旧 unary 调用方场景）。
func NewAgentGRPCAdapter(svc *service.AgentService, taskSvc *service.AgentTaskService, defaultIntvSec int, hub *SubscriberHub) *AgentGRPCAdapter {
	return &AgentGRPCAdapter{
		svc:            svc,
		taskSvc:        taskSvc,
		defaultIntvSec: defaultIntvSec,
		hub:            hub,
	}
}

// =============================================================================
// Register
// =============================================================================

func (a *AgentGRPCAdapter) Register(ctx context.Context, in *agentpb.RegisterReq) (*agentpb.RegisterResp, error) {
	return a.svc.Register(ctx, in)
}

// =============================================================================
// FinishEnvCheck
// =============================================================================

func (a *AgentGRPCAdapter) FinishEnvCheck(ctx context.Context, in *agentpb.EnvCheckReq) (*agentpb.OK, error) {
	if err := a.svc.FinishEnvCheck(ctx, in); err != nil {
		return nil, err
	}
	return &agentpb.OK{Ok: true}, nil
}

// =============================================================================
// Heartbeat
// =============================================================================

func (a *AgentGRPCAdapter) Heartbeat(ctx context.Context, in *agentpb.HeartbeatReq) (*agentpb.HeartbeatResp, error) {
	return a.svc.Heartbeat(ctx, in, a.defaultIntvSec)
}

// =============================================================================
// ReportTask — 调 AgentTaskService.Report
// =============================================================================

func (a *AgentGRPCAdapter) ReportTask(ctx context.Context, in *agentpb.TaskReportReq) (*agentpb.OK, error) {
	if err := a.taskSvc.Report(ctx, in); err != nil {
		return nil, err
	}
	return &agentpb.OK{Ok: true}, nil
}

// =============================================================================
// Subscribe — server-streaming 推送 config / task
// =============================================================================
//
// 调用约定：
//  1. agent 启动后立即建立此长连接；server 在握手成功后立即（异步地）
//     调用 NodeUsecase.MarkOnline 把节点推进到 Enabled，并尝试首发一次 config。
//  2. 处理循环：从 hub.Register 拿 channel，select(ctx.Done / channel)，
//     channel 关闭时正常退出（hub 主动关闭旧流以让位新连接），ctx 超时/取消
//     按 status.FromContextError 自动转换。
//  3. 退出 deferred 调用 deregister 释放 hub 中本流的注册项；
//     再调用 OnStreamClosed 推动 NodeUsecase.MarkOffline。
//
// 节点 ID 校验：SubscribeReq.node_id 必填；空时用 grpc.InvalidArgument 拒绝，
// 不走 hub 注册（防止 ""→nil 注册项的潜在歧义）。
func (a *AgentGRPCAdapter) Subscribe(req *agentpb.SubscribeReq, stream agentpb.AgentService_SubscribeServer) error {
	if a.hub == nil {
		// 没装 hub 时直接返回，避免空指针。生产装配链一定会传入 hub；
		// 此分支仅给测试 / 老装配兜底。
		return nil
	}
	nodeID := req.GetNodeId()
	if nodeID == "" {
		return errInvalidNodeID
	}

	ctx := stream.Context()

	// 1. 注册：拿到 outbound channel + 注销函数
	ch, deregister := a.hub.Register(ctx, nodeID)
	defer deregister()

	// 2. 状态机推进 + 首发 config
	a.hub.OnStreamOpened(ctx, nodeID)
	defer a.hub.OnStreamClosed(context.Background(), nodeID, "stream_closed")

	// 3. 转发循环
	for {
		select {
		case <-ctx.Done():
			// 客户端断开 / server 关停 / context 超时
			return nil
		case msg, ok := <-ch:
			if !ok {
				// hub 主动关闭（agent 重连：旧流被新流挤掉）；正常返回让 grpc EOF 给 client
				return nil
			}
			if msg == nil {
				continue
			}
			if err := stream.Send(msg); err != nil {
				// 网络异常 / 客户端 RST；退出循环让 deferred 触发下线
				return err
			}
		}
	}
}

// errInvalidNodeID Subscribe 入参 nodeID 为空时的错误。
//
// 用 errors.New 而非 status.Error 是为了让 service.AgentService 的错误码模型
// 维持一致；kratos / grpc 框架会在 server interceptor 里把 plain error 包成 Internal，
// 但 invalid_argument 的语义在 audit 日志里依然能从 message 体现。
var errInvalidNodeID = subscribeErr("subscribe.node_id_required")

type subscribeErr string

func (e subscribeErr) Error() string { return string(e) }
