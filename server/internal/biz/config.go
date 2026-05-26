package biz

import (
	"context"
	"errors"
	"github.com/secr/server/internal/conf"
	"strings"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// 全局配置错误
var (
	ErrConfigThresholdConflict = errors.New("config.threshold_conflict")
	ErrConfigInvalid           = errors.New("config.invalid")
)

// GlobalConfigSnapshot 给上层使用（合并默认值）
type GlobalConfigSnapshot struct {
	ReportInterval          int32
	NodeDisableAfterSeconds int32
	// ResourceThresholdType 资源阈值模式："max" | "min"（空兼容旧数据，按 "max" 处理）
	ResourceThresholdType string
	MaxResourcePct        int32
	MinResourceRemainPct  int32
	// HeartbeatPriorityPct 心跳优先评分相差百分比（0-20，0=禁用）
	HeartbeatPriorityPct int32
	MaxWSPerNode         int32
	LogDir               string
	EnvCheckCmds         []string
	// TaskMetadataMaxBytes 任务 metadata 字节上限（0 表示采用默认 2048）
	TaskMetadataMaxBytes int32
	// TaskMetadataPathTemplate 单任务 metadata 文件路径模板（agent 端读后合并上报）。
	// 支持占位符 {namespace_id} / {task_id}；空值由 agent 端走兜底常量。
	TaskMetadataPathTemplate string

	// 对象存储（M9：日志上传）
	OSSEnabled   bool
	OSSProvider  string // minio | s3 | cos（空兼容旧数据，按 minio 处理）
	OSSEndpoint  string
	OSSRegion    string
	OSSBucket    string
	OSSAccessKey string
	OSSSecretKey string
	OSSPrefix    string
	OSSUseSSL    bool

	// Agent WebSocket 服务监听设置（下发给 agent）
	AgentWSPort          int32
	AgentWSSessionSecret string
	AgentWSUseSSL        bool
	AgentWSCertPEM       string
	AgentWSKeyPEM        string

	// Callback 默认重试策略（CallbackConfig / CallbackHook 未显式配置时使用）。
	// Get() 中合并默认值：2 次 / 5000ms。
	DefaultCallbackMaxRetryNum     int32
	DefaultCallbackRetryIntervalMs int32

	// 全局开关（M8.4）：审计日志 / 告警通知
	// 兜底 true：未显式落库时按"开启"语义对齐旧行为。
	AuditEnabled bool
	AlertEnabled bool
}

// GlobalConfigUsecase 全局配置用例
type GlobalConfigUsecase struct {
	repo  *data.GlobalConfigRepo
	audit *audit.Recorder
	cfg   *conf.Config

	// dispatcher 流式下发器；wire 装配末尾通过 SetDispatcher 注入。
	// nil 时 Update 退化为"仅落库不广播"，agent 端需等到下次 Subscribe 重连
	// 触发 OnStreamOpened 拉到首发配置时才感知到变化。
	dispatcher TaskDispatcher
}

func NewGlobalConfigUsecase(
	repo *data.GlobalConfigRepo, ar *audit.Recorder,
	cfg *conf.Config,
) *GlobalConfigUsecase {
	return &GlobalConfigUsecase{
		repo:  repo,
		audit: ar,
		cfg:   cfg,
	}
}

// SeedIfAbsent 仅在 DB 单例不存在时把 yaml 默认值写入 global_configs.id=1。
//
// 关键不变量：
//   - 已存在 → 直接跳过（运维通过控制台改过的配置永远不会被 yaml 覆盖回滚）
//   - 仅在首次启动 / 全新部署时落 seed；不写审计（系统行为，避免 noise）
//   - defaults 为 nil 视为"无默认值"，等同跳过
//
// 返回值：seeded 是否真正 seed 了一行；err 仅来源 DB 错误。
func (uc *GlobalConfigUsecase) SeedIfAbsent(ctx context.Context, defaults *data.GlobalConfig) (seeded bool, err error) {
	if defaults == nil {
		return false, nil
	}
	exist, err := uc.repo.Get(ctx)
	if err != nil {
		return false, err
	}
	if exist != nil {
		return false, nil
	}
	defaults.UpdatedBy = "system-bootstrap"
	if err := uc.repo.Upsert(ctx, defaults); err != nil {
		return false, err
	}
	return true, nil
}

// EnsureCallbackDefaults 对已存在的 GlobalConfig 单例做"零值字段回填"，仅针对
// Callback 默认重试策略两字段：
//   - DefaultCallbackMaxRetryNum
//   - DefaultCallbackRetryIntervalMs
//
// 设计动机：旧版本部署落地的单例不含这两列（DB 中为 NULL/0），yaml 新增字段后
// 单纯依赖 SeedIfAbsent 永远不会回填；此处提供局部 backfill，仅在原值为 0 时
// 用 yaml 默认值覆盖，**任何非零既有值都保持不动**，遵守"控制台改过的配置不被
// yaml 回滚"原则。
//
// 入参 retryNum / intervalMs 应已是 conf.applyDefaults 处理后的"非零兜底值"，
// 由调用方（main 启动期）从 cfg.Policy.Cluster 取得。
//
// 行为：
//   - 单例不存在 → 返回 false（应由 SeedIfAbsent 负责创建，此处不越权）
//   - 两字段均非零 → 返回 false（无可回填）
//   - 否则按字段独立判断，仅对零值位回填；写库时使用 Upsert 全量保存（其它字段保持原值）
//   - 不写审计（系统行为，避免 noise）
func (uc *GlobalConfigUsecase) EnsureCallbackDefaults(ctx context.Context, retryNum, intervalMs int32) (changed bool, err error) {
	exist, err := uc.repo.Get(ctx)
	if err != nil {
		return false, err
	}
	if exist == nil {
		return false, nil
	}
	if exist.DefaultCallbackMaxRetryNum != 0 && exist.DefaultCallbackRetryIntervalMs != 0 {
		return false, nil
	}
	if exist.DefaultCallbackMaxRetryNum == 0 && retryNum > 0 {
		exist.DefaultCallbackMaxRetryNum = retryNum
		changed = true
	}
	if exist.DefaultCallbackRetryIntervalMs == 0 && intervalMs > 0 {
		exist.DefaultCallbackRetryIntervalMs = intervalMs
		changed = true
	}
	if !changed {
		return false, nil
	}
	exist.UpdatedBy = "system-bootstrap"
	if err := uc.repo.Upsert(ctx, exist); err != nil {
		return false, err
	}
	return true, nil
}

// Get 获取（不存在则返回默认值快照）
func (uc *GlobalConfigUsecase) Get(ctx context.Context) (*GlobalConfigSnapshot, error) {
	c, err := uc.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	snap := &GlobalConfigSnapshot{
		ReportInterval:                 int32(uc.cfg.Policy.Cluster.DefaultReportInterval),
		NodeDisableAfterSeconds:        int32(uc.cfg.Policy.Cluster.NodeDisableAfterSeconds),
		EnvCheckCmds:                   append([]string(nil), uc.cfg.Policy.Agent.DefaultEnvCheckCmds...),
		DefaultCallbackMaxRetryNum:     DefaultCallbackMaxRetryNum,
		DefaultCallbackRetryIntervalMs: DefaultCallbackRetryIntervalMs,
		// M8.4：默认开启，DB 无单例时保持旧行为
		AuditEnabled: true,
		AlertEnabled: true,
	}
	if c == nil {
		return snap, nil
	}
	if c.ReportInterval > 0 {
		snap.ReportInterval = c.ReportInterval
	}
	if c.NodeDisableAfterSeconds > 0 {
		snap.NodeDisableAfterSeconds = c.NodeDisableAfterSeconds
	}
	snap.MaxResourcePct = c.MaxResourcePct
	snap.MinResourceRemainPct = c.MinResourceRemainPct
	snap.ResourceThresholdType = c.ResourceThresholdType
	if snap.ResourceThresholdType == "" {
		// 兼容旧数据：根据数值反推
		if c.MinResourceRemainPct > 0 {
			snap.ResourceThresholdType = "min"
		} else {
			snap.ResourceThresholdType = "max"
		}
	}
	snap.HeartbeatPriorityPct = c.HeartbeatPriorityPct
	snap.MaxWSPerNode = c.MaxWSPerNode
	snap.LogDir = c.LogDir
	if cmds := splitLines(c.EnvCheckCmds); len(cmds) > 0 {
		snap.EnvCheckCmds = cmds
	}
	snap.TaskMetadataMaxBytes = c.TaskMetadataMaxBytes
	snap.TaskMetadataPathTemplate = c.TaskMetadataPathTemplate
	snap.OSSEnabled = c.OSSEnabled
	snap.OSSProvider = c.OSSProvider
	snap.OSSEndpoint = c.OSSEndpoint
	snap.OSSRegion = c.OSSRegion
	snap.OSSBucket = c.OSSBucket
	snap.OSSAccessKey = c.OSSAccessKey
	snap.OSSSecretKey = c.OSSSecretKey
	snap.OSSPrefix = c.OSSPrefix
	snap.OSSUseSSL = c.OSSUseSSL
	snap.AgentWSPort = c.AgentWSPort
	snap.AgentWSSessionSecret = c.AgentWSSessionSecret
	snap.AgentWSUseSSL = c.AgentWSUseSSL
	snap.AgentWSCertPEM = c.AgentWSCertPEM
	snap.AgentWSKeyPEM = c.AgentWSKeyPEM
	if c.DefaultCallbackMaxRetryNum > 0 {
		snap.DefaultCallbackMaxRetryNum = c.DefaultCallbackMaxRetryNum
	}
	if c.DefaultCallbackRetryIntervalMs > 0 {
		snap.DefaultCallbackRetryIntervalMs = c.DefaultCallbackRetryIntervalMs
	}
	// M8.4：开关字段直接透传 DB 值；DB 默认 true（gorm tag default:true）。
	snap.AuditEnabled = c.AuditEnabled
	snap.AlertEnabled = c.AlertEnabled
	return snap, nil
}

// DefaultTaskMetadataMaxBytes 默认任务 metadata 字节上限（需求 #2：2048）
const DefaultTaskMetadataMaxBytes int32 = 2048

// Callback 默认重试策略硬编码兜底（GlobalConfig 未配置或为 0 时使用）。
const (
	DefaultCallbackMaxRetryNum     int32 = 2
	DefaultCallbackRetryIntervalMs int32 = 5000
)

// EffectiveMetadataMax 返回实际生效的 metadata 上限
func (s *GlobalConfigSnapshot) EffectiveMetadataMax() int32 {
	if s == nil || s.TaskMetadataMaxBytes <= 0 {
		return DefaultTaskMetadataMaxBytes
	}
	return s.TaskMetadataMaxBytes
}

// Update 更新（写入单例 + 写审计 + 校验互斥）
func (uc *GlobalConfigUsecase) Update(ctx context.Context, in *data.GlobalConfig, operator string) error {
	if in == nil {
		return ErrInvalidParam
	}
	if in.MaxResourcePct < 0 || in.MaxResourcePct > 100 ||
		in.MinResourceRemainPct < 0 || in.MinResourceRemainPct > 100 {
		return ErrConfigInvalid
	}
	// HeartbeatPriorityPct: [0, 20]，0 表示禁用
	if in.HeartbeatPriorityPct < 0 || in.HeartbeatPriorityPct > 20 {
		return ErrConfigInvalid
	}
	// max / min 互斥（同时设置非 0 视为冲突）
	if in.MaxResourcePct > 0 && in.MinResourceRemainPct > 0 {
		return ErrConfigThresholdConflict
	}
	// ResourceThresholdType 白名单（空字符串兼容旧调用方，按数值推断；显式值需为 max | min）
	switch in.ResourceThresholdType {
	case "", "max", "min":
	default:
		return ErrConfigInvalid
	}
	// 类型与数值一致性：声明 max 时不应填 min；声明 min 时不应填 max
	if in.ResourceThresholdType == "max" && in.MinResourceRemainPct > 0 {
		return ErrConfigThresholdConflict
	}
	if in.ResourceThresholdType == "min" && in.MaxResourcePct > 0 {
		return ErrConfigThresholdConflict
	}
	// 兜底：调用方未显式指定 type 时，按数值反推一份写库（保证 DB 字段语义自洽）
	if in.ResourceThresholdType == "" {
		if in.MinResourceRemainPct > 0 {
			in.ResourceThresholdType = "min"
		} else {
			in.ResourceThresholdType = "max"
		}
	}
	if in.ReportInterval < 0 || in.NodeDisableAfterSeconds < 0 {
		return ErrConfigInvalid
	}
	// task_metadata_max_bytes 限制：0 表示使用默认；上限 65535
	if in.TaskMetadataMaxBytes < 0 || in.TaskMetadataMaxBytes > 65535 {
		return ErrConfigInvalid
	}
	// OSS provider 白名单（空值兼容旧数据，提交时也允许为空）
	switch strings.ToLower(strings.TrimSpace(in.OSSProvider)) {
	case "", "minio", "s3", "cos":
	default:
		return ErrConfigInvalid
	}
	// Agent WS 端口范围（0 表示沿用 agent.yaml；否则 1-65535）
	if in.AgentWSPort < 0 || in.AgentWSPort > 65535 {
		return ErrConfigInvalid
	}
	// 启用 wss 时必须同时提供证书和私钥
	if in.AgentWSUseSSL {
		if strings.TrimSpace(in.AgentWSCertPEM) == "" || strings.TrimSpace(in.AgentWSKeyPEM) == "" {
			return ErrConfigInvalid
		}
	}
	// Callback 默认重试策略：max_retry [0,10]（0 = 走硬编码兜底），interval [0,60000]
	if in.DefaultCallbackMaxRetryNum < 0 || in.DefaultCallbackMaxRetryNum > 10 {
		return ErrConfigInvalid
	}
	if in.DefaultCallbackRetryIntervalMs < 0 || in.DefaultCallbackRetryIntervalMs > 60000 {
		return ErrConfigInvalid
	}
	in.UpdatedBy = operator
	if err := uc.repo.Upsert(ctx, in); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionConfigUpdate, audit.TargetConfig, "global",
		map[string]any{
			"report_interval":            in.ReportInterval,
			"node_disable_after_seconds": in.NodeDisableAfterSeconds,
			"resource_threshold_type":    in.ResourceThresholdType,
			"max_resource_pct":           in.MaxResourcePct,
			"min_resource_remain_pct":    in.MinResourceRemainPct,
			"heartbeat_priority_pct":     in.HeartbeatPriorityPct,
			"task_metadata_max_bytes":    in.TaskMetadataMaxBytes,
			"audit_enabled":              in.AuditEnabled,
			"alert_enabled":              in.AlertEnabled,
		})
	// PR-Subscribe：配置变更后立即广播给所有在线 subscriber，
	// agent 端按字段差异决定 ws 重启 / 仅热更新。dispatcher 为 nil 时跳过。
	if uc.dispatcher != nil {
		uc.dispatcher.BroadcastConfig(ctx)
	}
	return nil
}

// SetDispatcher wire 装配末尾使用：注入流式下发器，让 Update 完成后能广播
// 最新 AgentRuntimeConfig 给所有在线 subscriber。
func (uc *GlobalConfigUsecase) SetDispatcher(d TaskDispatcher) {
	uc.dispatcher = d
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// =============================================================================
// ConfigProvider 接口实现
//
// *GlobalConfigUsecase 实现 biz.ConfigProvider，让 NodeUsecase / Recommender /
// TaskUsecase / AgentService / ConsoleService / ClusterTaskUsecase 等无需各自
// 持有 GCUC 即可读到实时配置。每个方法都直接代理到 Get(ctx)，由 Get 统一处理
// 默认值合并；任何错误一律降级返回零值，保证调用方可继续兜底。
// =============================================================================

// EnvCheckCmds 实现 ConfigProvider。返回 nil 时调用方使用 defaultEnvCheckCmds。
func (uc *GlobalConfigUsecase) EnvCheckCmds(ctx context.Context) []string {
	snap, err := uc.Get(ctx)
	if err != nil || snap == nil {
		return nil
	}
	return snap.EnvCheckCmds
}

// HeartbeatPriorityPct 实现 ConfigProvider。
func (uc *GlobalConfigUsecase) HeartbeatPriorityPct(ctx context.Context) int32 {
	snap, err := uc.Get(ctx)
	if err != nil || snap == nil {
		return 0
	}
	return snap.HeartbeatPriorityPct
}

// NodeDisableAfterSeconds 实现 ConfigProvider。返回 0 表示走调用方兜底。
func (uc *GlobalConfigUsecase) NodeDisableAfterSeconds(ctx context.Context) int32 {
	snap, err := uc.Get(ctx)
	if err != nil || snap == nil {
		return 0
	}
	return snap.NodeDisableAfterSeconds
}

// TaskMetadataMaxBytes 实现 ConfigProvider。
func (uc *GlobalConfigUsecase) TaskMetadataMaxBytes(ctx context.Context) int32 {
	snap, err := uc.Get(ctx)
	if err != nil || snap == nil {
		return 0
	}
	return snap.TaskMetadataMaxBytes
}

// AuditEnabled 实现 ConfigProvider（M8.4）。
//
// 任何读 DB 失败时按"默认开启"语义回退（return true），避免：
//   - DB 抖动 / 单例尚未 seed 时把审计意外关闭
//   - 旧版本部署升级后 audit_enabled 列为 NULL/false 时静默丢日志
//
// 因此关闭审计必须经过显式 Update 写入 false，运维责任明确。
func (uc *GlobalConfigUsecase) AuditEnabled(ctx context.Context) bool {
	snap, err := uc.Get(ctx)
	if err != nil || snap == nil {
		return true
	}
	return snap.AuditEnabled
}

// AlertEnabled 实现 ConfigProvider（M8.4）。
//
// 与 AuditEnabled 一致的"取不到 → 默认 true"兜底。Trigger 在 false 时直接
// 返回 nil（既不入库 alert_events，也不外发任何渠道）。
func (uc *GlobalConfigUsecase) AlertEnabled(ctx context.Context) bool {
	snap, err := uc.Get(ctx)
	if err != nil || snap == nil {
		return true
	}
	return snap.AlertEnabled
}

// AgentRuntimeSnapshot 实现 ConfigProvider。把 GlobalConfigSnapshot 中
// "Agent 配置"页签下的字段平移到 biz 中立 DTO；service 层负责再转 protobuf。
func (uc *GlobalConfigUsecase) AgentRuntimeSnapshot(ctx context.Context) (*AgentRuntimeSnapshot, error) {
	snap, err := uc.Get(ctx)
	if err != nil {
		return nil, err
	}
	if snap == nil {
		return nil, nil
	}
	return &AgentRuntimeSnapshot{
		ReportInterval:  snap.ReportInterval,
		LogDir:          snap.LogDir,
		MaxWsPerNode:    snap.MaxWSPerNode,
		WsPort:          snap.AgentWSPort,
		WsSessionSecret: snap.AgentWSSessionSecret,
		WsUseSsl:        snap.AgentWSUseSSL,
		WsCertPem:       snap.AgentWSCertPEM,
		WsKeyPem:        snap.AgentWSKeyPEM,

		OssEnabled:   snap.OSSEnabled,
		OssProvider:  snap.OSSProvider,
		OssEndpoint:  snap.OSSEndpoint,
		OssRegion:    snap.OSSRegion,
		OssBucket:    snap.OSSBucket,
		OssAccessKey: snap.OSSAccessKey,
		OssSecretKey: snap.OSSSecretKey,
		OssPrefix:    snap.OSSPrefix,
		OssUseSsl:    snap.OSSUseSSL,

		EnvCheckCmds: snap.EnvCheckCmds,

		TaskMetadataPathTemplate: snap.TaskMetadataPathTemplate,
	}, nil
}

// 编译期断言：GlobalConfigUsecase 满足 ConfigProvider 接口。
var _ ConfigProvider = (*GlobalConfigUsecase)(nil)
