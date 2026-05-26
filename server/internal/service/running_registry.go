package service

import (
	"sync"
	"time"

	agentpb "github.com/secr/server/api/gen/agent/v1"
)

// RunningTaskInfo agent 心跳上报的运行中任务（最小字段）。
//
// 该类型在 Agent 心跳协议、Server 内存缓存、Console 节点详情接口之间共用，
// 直接 alias 到通信契约 agentpb.RunningTask（与 HeartbeatReq.Running 元素同型），
// 避免双份字段静默漂移。proto 字段名一律 snake_case，序列化结果与心跳契约一致。
//
// 因为 agentpb 是 protoc 生成的 message struct（指针使用），切片元素也用指针：
// 由 proto 自动生成的 GetRunning() 返回 []*agentpb.RunningTask；
// HeartbeatReq.Running 类型为 []*agentpb.RunningTask。
type RunningTaskInfo = agentpb.RunningTask

// RunningRegistry 进程内缓存：node_id -> 该节点最近一次心跳上报的运行中任务列表
// - 仅供 console 展示使用，不做持久化（重启会丢，靠下一次心跳恢复）。
// - 通过 lastSeen 做兜底过期：超过 staleAfter 未刷新的节点视为离线，读取时直接返回空。
type RunningRegistry struct {
	mu         sync.RWMutex
	byNode     map[string]runningEntry
	staleAfter time.Duration
	now        func() time.Time
}

type runningEntry struct {
	tasks    []*RunningTaskInfo
	lastSeen time.Time
}

// NewRunningRegistry 默认 60s 过期
func NewRunningRegistry() *RunningRegistry {
	return &RunningRegistry{
		byNode:     map[string]runningEntry{},
		staleAfter: 60 * time.Second,
		now:        time.Now,
	}
}

// SetStaleAfter 自定义过期时长（建议 >= 2× 心跳间隔）
func (r *RunningRegistry) SetStaleAfter(d time.Duration) {
	if d <= 0 {
		return
	}
	r.mu.Lock()
	r.staleAfter = d
	r.mu.Unlock()
}

// Update 心跳到达时调用：覆盖该 node 的运行中任务列表。
// tasks==nil 视为空数组（也代表"无任务在跑"）。
func (r *RunningRegistry) Update(nodeID string, tasks []*RunningTaskInfo) {
	if nodeID == "" {
		return
	}
	if tasks == nil {
		tasks = []*RunningTaskInfo{}
	}
	r.mu.Lock()
	r.byNode[nodeID] = runningEntry{tasks: tasks, lastSeen: r.now()}
	r.mu.Unlock()
}

// Get 读取该节点当前运行中任务（过期则返回空）
func (r *RunningRegistry) Get(nodeID string) []*RunningTaskInfo {
	r.mu.RLock()
	e, ok := r.byNode[nodeID]
	stale := r.staleAfter
	r.mu.RUnlock()
	if !ok {
		return []*RunningTaskInfo{}
	}
	if r.now().Sub(e.lastSeen) > stale {
		return []*RunningTaskInfo{}
	}
	// 拷贝防外部修改
	out := make([]*RunningTaskInfo, len(e.tasks))
	copy(out, e.tasks)
	return out
}

// Drop 节点删除时清理（可选）
func (r *RunningRegistry) Drop(nodeID string) {
	r.mu.Lock()
	delete(r.byNode, nodeID)
	r.mu.Unlock()
}
