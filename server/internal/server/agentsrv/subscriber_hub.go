// Copyright (c) Secr.
//
// subscriber_hub.go — 流式下发中心。
//
// PR-Subscribe 起，Agent 与 Server 之间的"任务派发 / 配置下发"全部通过
// AgentService.Subscribe（server-streaming）完成；HeartbeatResp 中的 tasks /
// agent_config 已下线。
//
// 核心职责：
//  1. 接管 nodeID → 出站 channel 的注册/注销（subscriber registry）
//  2. 对外暴露 Push（发任务/发配置）和 IsOnline（调度前在线检查）
//  3. Subscribe 建立 / 断开瞬间，通过 NodeStatusGateway 推动节点状态机：
//     - 新流建立 → MarkOnline（pending/disabled/offline → enabled）
//     - 流断开   → MarkOffline（enabled → offline）
//     与原有 SweepOffline 心跳超时兜底语义合并（D1 决策 = C）
//
// 并发：内部 sync.RWMutex 保护 subs；channel 容量 32 用作发送侧 backpressure
// 缓冲；满了一律丢弃并记日志（绝大多数时间 channel 都接近空）。
package agentsrv

import (
	"context"
	"sync"

	agentpb "github.com/secr/server/api/gen/agent/v1"
)

// NodeStatusGateway Hub 对节点状态机的唯一依赖；由 *biz.NodeUsecase 实现。
//
// 拆出接口的目的：避免 server 包反过来直接 import biz，保持包级依赖单向：
//
//	biz → service → agentsrv（current）
type NodeStatusGateway interface {
	// MarkOnline Subscribe 建立时调用。从 Pending/Disabled/Offline → Enabled，
	// Enabled 状态保持不变。若节点不存在返回 nil（容忍 Agent 注册前先建流的极端情况）。
	MarkOnline(ctx context.Context, nodeID string) error
	// MarkOffline Subscribe 断开时调用。仅 Enabled → Offline 推进；其它状态不动。
	MarkOffline(ctx context.Context, nodeID, reason string) error
}

// ConfigSnapshotProvider Hub 在 Subscribe 建立时立即推送一次配置全量；
// 由 *service.AgentService 实现（内部读 GlobalConfigUsecase）。
//
// 拆出接口的目的：service 仍然保留把 biz.AgentRuntimeSnapshot → agentpb.AgentRuntimeConfig
// 的转换逻辑，Hub 不感知 biz 层结构。
type ConfigSnapshotProvider interface {
	// AgentConfigSnapshot 返回当前应下发给 agent 的运行时配置；nil 表示无配置（首发跳过）。
	AgentConfigSnapshot(ctx context.Context) *agentpb.AgentRuntimeConfig
}

// subEntry 单条订阅记录
type subEntry struct {
	ch     chan *agentpb.PushMessage
	cancel context.CancelFunc // 用于在 Hub.Close 主动断流（暂不暴露，预留）
}

// SubscriberHub Subscribe 流的注册中心 + 推送总线。
type SubscriberHub struct {
	mu       sync.RWMutex
	subs     map[string]*subEntry // nodeID → entry（同一 nodeID 至多一个流；新流挤掉旧流）
	statusGW NodeStatusGateway
	cfgSnap  ConfigSnapshotProvider
}

// NewSubscriberHub 构造。statusGW / cfgSnap 允许 nil：
//   - statusGW=nil：Subscribe 只起 push 通道，不推动节点状态（测试/降级）
//   - cfgSnap=nil ：Subscribe 建立时不发首发配置（agent 端依旧能后续接 push）
func NewSubscriberHub(statusGW NodeStatusGateway, cfgSnap ConfigSnapshotProvider) *SubscriberHub {
	return &SubscriberHub{
		subs:     make(map[string]*subEntry),
		statusGW: statusGW,
		cfgSnap:  cfgSnap,
	}
}

// pushQueueSize 单个订阅 channel 的容量；
// 既能吸收瞬时突发（多任务同时派发）又防止单慢 agent 阻塞 Hub。
const pushQueueSize = 32

// Register 给某 nodeID 建立一个新订阅；返回 (输出 channel, 注销函数)。
//
// 同一 nodeID 重复 Register（agent 重连场景）时，**先关闭旧流的 channel 并触发
// 旧流主动退出**，再放新流。这样客户端不会在重连成功后被旧流"幽灵推送"。
func (h *SubscriberHub) Register(parent context.Context, nodeID string) (<-chan *agentpb.PushMessage, func()) {
	_, cancel := context.WithCancel(parent)
	entry := &subEntry{
		ch:     make(chan *agentpb.PushMessage, pushQueueSize),
		cancel: cancel,
	}

	h.mu.Lock()
	if old, ok := h.subs[nodeID]; ok {
		// 先取消旧流，再 close（先 cancel 让旧 handler goroutine 退出循环；close 让接收方收到 zero）
		old.cancel()
		close(old.ch)
	}
	h.subs[nodeID] = entry
	h.mu.Unlock()

	deregister := func() {
		h.mu.Lock()
		cur, ok := h.subs[nodeID]
		if ok && cur == entry {
			delete(h.subs, nodeID)
			cancel()
			close(entry.ch)
		}
		h.mu.Unlock()
	}
	return entry.ch, deregister
}

// IsOnline 调度前检查目标节点是否当前持有 Subscribe 流。
// D2 决策 = B：流不在线 → 不下发任务。
func (h *SubscriberHub) IsOnline(nodeID string) bool {
	if h == nil || nodeID == "" {
		return false
	}
	h.mu.RLock()
	_, ok := h.subs[nodeID]
	h.mu.RUnlock()
	return ok
}

// Push 向单个 nodeID 推送一条消息。返回是否成功投递（false：节点不在线或队列满被丢弃）。
//
// 满队列丢弃策略：业务侧 push 任务前已经 IsOnline 检查 + DB 状态保证，
// 罕见的 buffer 满意味着 agent 端拉取严重滞后，丢弃比阻塞更安全（agent
// 重连时由 D2 策略保证不会丢任务——server 端已检查 subscriber 在线才派发）。
func (h *SubscriberHub) Push(nodeID string, msg *agentpb.PushMessage) bool {
	if h == nil || msg == nil {
		return false
	}
	h.mu.RLock()
	entry, ok := h.subs[nodeID]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case entry.ch <- msg:
		return true
	default:
		return false
	}
}

// Broadcast 向所有在线 subscriber 推送（用于 GlobalConfig 变更）。
// 返回成功投递的节点数。
func (h *SubscriberHub) Broadcast(msg *agentpb.PushMessage) int {
	if h == nil || msg == nil {
		return 0
	}
	h.mu.RLock()
	entries := make([]*subEntry, 0, len(h.subs))
	for _, e := range h.subs {
		entries = append(entries, e)
	}
	h.mu.RUnlock()

	delivered := 0
	for _, e := range entries {
		select {
		case e.ch <- msg:
			delivered++
		default:
			// drop
		}
	}
	return delivered
}

// OnStreamOpened Subscribe handler 内部 hook：流握手完成立即调用。
// 负责"节点上线"的副作用（状态机推进 + 首发配置）。
//
// 注意 ctx 使用 stream 的上下文，statusGW 调用应该是快路径；如果它本身
// 涉及慢 DB 交易（生产 GORM 通常 < 5ms），仍然在主路径；可接受。
func (h *SubscriberHub) OnStreamOpened(ctx context.Context, nodeID string) {
	if h == nil || nodeID == "" {
		return
	}
	if h.statusGW != nil {
		_ = h.statusGW.MarkOnline(ctx, nodeID)
	}
	// 首次建立时立即下发一次配置全量，避免 agent 启动后空窗
	if h.cfgSnap != nil {
		if rc := h.cfgSnap.AgentConfigSnapshot(ctx); rc != nil {
			_ = h.Push(nodeID, &agentpb.PushMessage{
				Type:        "config",
				AgentConfig: rc,
			})
		}
	}
}

// OnStreamClosed Subscribe handler 退出时调用。负责"节点下线"的副作用。
func (h *SubscriberHub) OnStreamClosed(ctx context.Context, nodeID, reason string) {
	if h == nil || nodeID == "" {
		return
	}
	if h.statusGW != nil {
		_ = h.statusGW.MarkOffline(ctx, nodeID, reason)
	}
}

// =============================================================================
// biz.TaskDispatcher 适配
// =============================================================================

// PushTask 适配 biz.TaskDispatcher.Dispatch 的便捷封装；
// service / wire 装配时把这个方法值绑给 *biz.TaskUsecase。
func (h *SubscriberHub) PushTask(nodeID string, td *agentpb.TaskDispatch) bool {
	return h.Push(nodeID, &agentpb.PushMessage{Type: "task", Task: td})
}

// PushTaskControl 下发任务运行控制指令（挂起/恢复）。
//
// 返回 false 表示节点不在线或队列已满——调用方（biz.TaskUsecase.control）据此
// 拒绝改状态，保证"库里状态"与"进程状态"一致。
func (h *SubscriberHub) PushTaskControl(nodeID string, ctrl *agentpb.TaskControl) bool {
	if ctrl == nil {
		return false
	}
	return h.Push(nodeID, &agentpb.PushMessage{Type: "task_control", TaskControl: ctrl})
}

// PushConfig 配置变更广播；GlobalConfigUsecase.Update 完成后调用。
func (h *SubscriberHub) PushConfig(rc *agentpb.AgentRuntimeConfig) int {
	return h.Broadcast(&agentpb.PushMessage{Type: "config", AgentConfig: rc})
}
