package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GlobalConfigRepo 全局配置仓储（单例）
type GlobalConfigRepo struct {
	db *gorm.DB
}

func NewGlobalConfigRepo(d *Data) *GlobalConfigRepo { return &GlobalConfigRepo{db: d.DB} }

const globalConfigSingletonID = 1

// Get 取单例（不存在则返回 nil）
func (r *GlobalConfigRepo) Get(ctx context.Context) (*GlobalConfig, error) {
	var c GlobalConfig
	err := r.db.WithContext(ctx).Where("id = ?", globalConfigSingletonID).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Upsert 写入单例
func (r *GlobalConfigRepo) Upsert(ctx context.Context, c *GlobalConfig) error {
	c.ID = globalConfigSingletonID
	now := time.Now()
	c.UpdatedAt = now
	exist, err := r.Get(ctx)
	if err != nil {
		return err
	}
	if exist == nil {
		c.CreatedAt = now
		return r.db.WithContext(ctx).Create(c).Error
	}
	return r.db.WithContext(ctx).Model(&GlobalConfig{}).
		Where("id = ?", globalConfigSingletonID).
		Updates(map[string]any{
			"report_interval":            c.ReportInterval,
			"node_disable_after_seconds": c.NodeDisableAfterSeconds,
			"resource_threshold_type":    c.ResourceThresholdType,
			"max_resource_pct":           c.MaxResourcePct,
			"min_resource_remain_pct":    c.MinResourceRemainPct,
			"heartbeat_priority_pct":     c.HeartbeatPriorityPct,
			"max_ws_per_node":            c.MaxWSPerNode,
			"log_dir":                    c.LogDir,
			"env_check_cmds":             c.EnvCheckCmds,
			"task_metadata_max_bytes":    c.TaskMetadataMaxBytes,
			"task_metadata_path_template": c.TaskMetadataPathTemplate,

			// 对象存储
			"oss_enabled":    c.OSSEnabled,
			"oss_provider":   c.OSSProvider,
			"oss_endpoint":   c.OSSEndpoint,
			"oss_region":     c.OSSRegion,
			"oss_bucket":     c.OSSBucket,
			"oss_access_key": c.OSSAccessKey,
			"oss_secret_key": c.OSSSecretKey,
			"oss_prefix":     c.OSSPrefix,
			"oss_use_ssl":    c.OSSUseSSL,

			// Agent WebSocket
			"agent_ws_port":           c.AgentWSPort,
			"agent_ws_session_secret": c.AgentWSSessionSecret,
			"agent_ws_use_ssl":        c.AgentWSUseSSL,
			"agent_ws_cert_pem":       c.AgentWSCertPEM,
			"agent_ws_key_pem":        c.AgentWSKeyPEM,

			// Callback 默认重试策略（CallbackConfig / CallbackHook 未显式配置时的兜底；
			// 0 表示走代码硬编码常量 biz.DefaultCallback*）
			"default_callback_max_retry_num":     c.DefaultCallbackMaxRetryNum,
			"default_callback_retry_interval_ms": c.DefaultCallbackRetryIntervalMs,

			"updated_by": c.UpdatedBy,
			"updated_at": now,
		}).Error
}

// GetWsToken 返回当前 WS 一次性令牌；尚未实现细节，先返回空字符串以保持 build。
// TODO: 接入真实 token 生成 / 缓存逻辑（来自 GlobalConfig.AgentWSSessionSecret）。
func (r *GlobalConfigRepo) GetWsToken() any {
	return ""
}

// GetDefaultIntervalSec 默认心跳/调度间隔（秒）；尚未接入持久化配置，先返回 30。
// TODO: 从 global_config 读取 default_interval_sec。
func (r *GlobalConfigRepo) GetDefaultIntervalSec() int {
	return 30
}
