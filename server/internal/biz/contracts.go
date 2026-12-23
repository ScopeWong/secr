package biz

import (
	"context"

	"github.com/secr/server/internal/data"
)

// =============================================================================
// biz 层跨用例 / 跨包的 cross-cutting 接口集中定义。
//
// 设计目标：彻底消除原先散落在 main.go 的 SetXxxProvider 副作用注入链，
// 改由构造函数显式接受接口依赖（wire 自动装配），同时打破 TaskUsecase ↔
// TaskGroupUsecase 之间的循环依赖。
//
// 命名约定：
//   - *Provider：表示"实时取值"的只读探针，由 GlobalConfigUsecase 等"配置源"实现
//   - *Gateway：表示"反向调用"的网关，由其它 biz 用例对端实现，用于解环
// =============================================================================

// ConfigProvider 历史命名兼容别名，等价于 GlobalConfigProvider。
//
// 旧代码（NodeUsecase / Recommender / TaskUsecase 等）仍以 ConfigProvider 名字
// 引用本接口；为避免一次性 rename 引发跨包大改，这里以 type alias 暴露同一接口。
type ConfigProvider = GlobalConfigProvider

// AgentConfigProvider 历史命名兼容别名，等价于 GlobalConfigProvider。
//
// TaskUsecase / ClusterTaskUsecase 持有它来读取 Agent 端运行时配置（端口、
// OSS、env_check 等），实现在 *GlobalConfigUsecase。
type AgentConfigProvider = GlobalConfigProvider

// GlobalConfigProvider 暴露 biz 层关心的实时配置值。
//
// 由 *GlobalConfigUsecase 实现；wire.Bind 完成绑定。每次调用都直读 DB 单例，
// 让运维在控制台修改配置后无需重启即可生效。任何方法在底层取不到时应返回零值，
// 调用方按照"零值 = 用兜底默认"的语义处理。
type GlobalConfigProvider interface {
	// EnvCheckCmds 节点注册响应携带的 env_check 命令列表。
	// 返回 nil/空时调用方应回退到 defaultEnvCheckCmds。
	EnvCheckCmds(ctx context.Context) []string

	// HeartbeatPriorityPct 心跳优先评分相差百分比 [0, 20]，0 = 禁用。
	HeartbeatPriorityPct(ctx context.Context) int32

	// NodeDisableAfterSeconds 心跳超时多久判定离线（秒）。0 表示用调用方兜底。
	NodeDisableAfterSeconds(ctx context.Context) int32

	// TaskMetadataMaxBytes 任务 metadata 字节上限。返回 0 时调用方使用 DefaultTaskMetadataMaxBytes。
	TaskMetadataMaxBytes(ctx context.Context) int32

	// AuditEnabled 审计日志全局开关（M8.4）。
	// false 时 audit.Recorder.Record 应直接 noop 返回 nil，跳过任何 DB 写入。
	// 读 DB 失败时按"默认开启"语义返回 true。
	AuditEnabled(ctx context.Context) bool

	// AlertEnabled 告警通知全局开关（M8.4）。
	// false 时 AlertUsecase.Trigger 应直接 noop 返回 nil，
	// 既不入库 alert_events，也不向任何渠道外发。
	// 读 DB 失败时按"默认开启"语义返回 true。
	AlertEnabled(ctx context.Context) bool

	// AgentRuntimeSnapshot 心跳响应回带给 agent 的实时配置快照。
	// 仅承载需要下发的字段；服务层自行将其转换为线上 protobuf DTO。
	AgentRuntimeSnapshot(ctx context.Context) (*AgentRuntimeSnapshot, error)

	// Get 暴露完整快照，供需要多字段聚合的场景（如 BuildAgentYAML）使用。
	Get(ctx context.Context) (*GlobalConfigSnapshot, error)
}

// AgentRuntimeSnapshot 心跳响应回带给 agent 的运行时配置快照。
//
// biz 层中立结构（不依赖 agentpb），service 层负责把它转成 *agentpb.AgentRuntimeConfig。
// 字段子集来自 GlobalConfigSnapshot；新增字段只需在此追加 + 在 GlobalConfigUsecase
// 的实现中填值 + 在 service 转换处映射。
type AgentRuntimeSnapshot struct {
	ReportInterval  int32
	LogDir          string
	MaxWsPerNode    int32
	WsPort          int32
	WsSessionSecret string
	WsUseSsl        bool
	WsCertPem       string
	WsKeyPem        string

	OssEnabled   bool
	OssProvider  string
	OssEndpoint  string
	OssRegion    string
	OssBucket    string
	OssAccessKey string
	OssSecretKey string
	OssPrefix    string
	OssUseSsl    bool

	EnvCheckCmds []string

	// TaskMetadataPathTemplate 单任务 metadata 文件路径模板，下发给 agent，
	// 支持占位符 {namespace_id} / {task_id}。空值表示由 agent 端走兜底常量。
	TaskMetadataPathTemplate string
}

// NamespaceBindingProvider 命名空间到节点 ID 列表的映射查询。
//
// 由 *NamespaceUsecase 或直接由 *data.NamespaceRepo 适配实现。返回:
//   - ids: 该命名空间绑定的节点主键 ID 列表
//   - exists: 命名空间是否存在（false 时调用方应返回 ErrNamespaceNotFound）
type NamespaceBindingProvider interface {
	BindingNodeIDs(ctx context.Context, namespaceID int64) (ids []int64, exists bool, err error)
}

// TaskGroupGateway 任务组反向网关：被 *TaskUsecase 持有，用于在子任务到达终态时
// 反向通知任务组聚合状态、读取组级资源限额。由 *TaskGroupUsecase 实现。
//
// 用途：消除 TaskUsecase ↔ TaskGroupUsecase 之间的循环依赖。
type TaskGroupGateway interface {
	// MaybeFinalize 子任务到达终态后由 TaskUsecase 调用，组内全部子任务终态时推进组状态。
	MaybeFinalize(ctx context.Context, groupID int64)

	// Limits 返回组级 cpu/mem 上限（cpuPct 0~100，memMB），任意 0 表示不限。
	// 组不存在或查询失败时返回 (0, 0) 视为不限。
	Limits(ctx context.Context, groupID int64) (cpuPct int32, memMB int32)
}

// TaskScheduler 任务下发器：被 *TaskGroupUsecase 持有，用于在 Submit 任务组时
// 逐条提交其下 draft 子任务。由 *TaskUsecase 实现。
//
// 用途：与 TaskGroupGateway 配对，彻底打破 TaskUsecase ↔ TaskGroupUsecase 循环。
type TaskScheduler interface {
	// SubmitDraft 把单条 draft 任务提交：调度并切换到 scheduled。
	// overrideNamespaceID != nil 时按组的 NamespaceID 覆盖子任务命名空间。
	SubmitDraft(ctx context.Context, taskID int64, operator string,
		overrideNamespaceID *int64) (*data.Task, error)
}

// TaskDispatcher Subscribe 流式下发的反向网关。
//
// 由 service 层适配器（agentsrv.SubscriberHub + service.AgentService 组合）实现，
// biz 层在调度落 scheduled 之后立即调用：
//   - IsNodeOnline 调度前/落库后做"目标节点是否持有 Subscribe 流"二次校验，
//     与 Recommender 选节点（enabled）形成兜底；流不在线时按 D2=B 拒绝调度。
//   - NotifyNode 通知 dispatcher 拉取该节点的 pending 任务并通过 Subscribe 推送；
//     由 service 适配器内部走 FetchPendingForNode（含 CAS scheduled→running，D3=A）。
//   - BroadcastConfig 配置变更后由 GlobalConfigUsecase.Update 调用，把最新
//     AgentRuntimeConfig 推给所有在线 subscriber。
//
// 字段为 nil 时调用方按"流式通道未装配"处理：
//   - IsNodeOnline 返回 false → 等价于"无可用节点"
//   - NotifyNode / BroadcastConfig 退化为 noop
type TaskDispatcher interface {
	IsNodeOnline(nodeID string) bool
	NotifyNode(ctx context.Context, nodeID string)
	BroadcastConfig(ctx context.Context)
	// PushTaskControl 把"挂起 / 恢复"指令下发给持有该节点 Subscribe 流的 agent。
	// level 决定 agent 侧翻译成哪一组信号（service→SIGTSTP/SIGTERM，system→SIGSTOP/SIGKILL）。
	//
	// 返回 error 表示指令**没有送达**（节点离线 / 队列满 / 消息构造失败），
	// 调用方据此拒绝状态变更，避免"库里已 suspended、进程还在跑"。
	PushTaskControl(ctx context.Context, nodeID, taskID string, runID int64, action, reason, level string) error
}
