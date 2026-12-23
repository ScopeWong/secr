// Copyright (c) Secr.
//
// dispatcher_adapter.go — biz.TaskDispatcher 在 server 层的具体实现。
//
// 把"biz 层 only nodeID 触发"的语义，转换成对 SubscriberHub 的 push 调用：
//   - NotifyNode：通过 ConfigSnapshotProvider 持有的 *service.AgentService
//     拉取该节点的 pending 任务（含 CAS scheduled→running，D3=A），转 protobuf
//     并经 hub.PushTask 投递给在线 subscriber；
//   - BroadcastConfig：拉一次 AgentRuntimeConfig 快照，hub.PushConfig 群发。
//
// 设计目的：让 biz 层（task.go / config.go）不直接 import agentpb / hub，
// 仅依赖 contracts.go 定义的 TaskDispatcher 接口；server 层在 wire 装配末尾
// 通过 (*TaskUsecase).SetDispatcher / (*GlobalConfigUsecase).SetDispatcher
// 注入本适配器。
package agentsrv

import (
	"context"
	"fmt"

	agentpb "github.com/secr/server/api/gen/agent/v1"
)

// TaskFetcher 适配 service.AgentService 在 dispatcher 路径上的能力。
//
// 拆出本接口的目的同 ConfigSnapshotProvider：避免 server 包反向 import service。
// *service.AgentService 实现这两个方法（FetchPendingTasksForNode / AgentConfigSnapshot）。
type TaskFetcher interface {
	// FetchPendingTasksForNode 拉取 nodeID 名下 scheduled 任务，内部已做 CAS
	// scheduled→running 推进；limit ≤ 0 由实现自取默认值。
	FetchPendingTasksForNode(ctx context.Context, nodeID string, limit int) []*agentpb.TaskDispatch
	// AgentConfigSnapshot 当前应下发给 agent 的运行时配置（供 BroadcastConfig 使用）。
	AgentConfigSnapshot(ctx context.Context) *agentpb.AgentRuntimeConfig
}

// DispatcherAdapter 实现 biz.TaskDispatcher。
//
// 字段说明：
//   - hub：流式推送中心；nil 时全部方法 noop，IsNodeOnline 返回 false（保护性降级）
//   - fetcher：service 层提供的 task / config 数据源；nil 时 NotifyNode/BroadcastConfig 退化
type DispatcherAdapter struct {
	hub     *SubscriberHub
	fetcher TaskFetcher
}

// NewDispatcherAdapter 构造。生产装配链由 NewAgentRegister 完成。
func NewDispatcherAdapter(hub *SubscriberHub, fetcher TaskFetcher) *DispatcherAdapter {
	return &DispatcherAdapter{hub: hub, fetcher: fetcher}
}

// IsNodeOnline 实现 biz.TaskDispatcher。
func (d *DispatcherAdapter) IsNodeOnline(nodeID string) bool {
	if d == nil || d.hub == nil {
		return false
	}
	return d.hub.IsOnline(nodeID)
}

// NotifyNode 实现 biz.TaskDispatcher：拉取该节点的 pending 任务并通过 Subscribe push。
//
// 失败处理：
//   - hub 不在线（IsNodeOnline=false）→ 直接 return（biz 已先行检查，理论不到这里）
//   - fetcher 返回空切片 → 没有可派发任务，return
//   - hub.PushTask 满队列 / 节点突发离线 → 单条丢弃；任务保持 scheduled，
//     等节点重连时 OnStreamOpened 后由后续 D3 路径（agent 主动重拉）补救
func (d *DispatcherAdapter) NotifyNode(ctx context.Context, nodeID string) {
	if d == nil || d.hub == nil || d.fetcher == nil || nodeID == "" {
		return
	}
	if !d.hub.IsOnline(nodeID) {
		return
	}
	tasks := d.fetcher.FetchPendingTasksForNode(ctx, nodeID, 0)
	for _, td := range tasks {
		if td == nil {
			continue
		}
		_ = d.hub.PushTask(nodeID, td)
	}
}

// PushTaskControl 实现 biz.TaskDispatcher：把挂起/恢复指令推给目标节点的 Subscribe 流。
func (d *DispatcherAdapter) PushTaskControl(ctx context.Context, nodeID, taskID string, runID int64, action, reason, level string) error {
	if d == nil || d.hub == nil {
		return fmt.Errorf("agentsrv: 下发通道未装配")
	}
	if nodeID == "" {
		return fmt.Errorf("agentsrv: 节点为空，无法下发控制指令")
	}
	if !d.hub.IsOnline(nodeID) {
		return fmt.Errorf("agentsrv: 节点 %s 不在线（无 Subscribe 流）", nodeID)
	}
	ctrl := &agentpb.TaskControl{TaskId: taskID, RunId: runID, Action: action, Reason: reason, Level: level}
	if ok := d.hub.PushTaskControl(nodeID, ctrl); !ok {
		return fmt.Errorf("agentsrv: 控制指令下发失败（队列已满或节点刚下线）")
	}
	return nil
}

// BroadcastConfig 实现 biz.TaskDispatcher：拉一次配置快照，群发给所有在线 subscriber。
func (d *DispatcherAdapter) BroadcastConfig(ctx context.Context) {
	if d == nil || d.hub == nil || d.fetcher == nil {
		return
	}
	rc := d.fetcher.AgentConfigSnapshot(ctx)
	if rc == nil {
		return
	}
	d.hub.PushConfig(rc)
}
