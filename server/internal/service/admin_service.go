package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// =================== Global Config ===================

type ConfigService struct {
	uc *biz.GlobalConfigUsecase
}

func NewConfigService(uc *biz.GlobalConfigUsecase) *ConfigService {
	return &ConfigService{uc: uc}
}

type GlobalConfigDTO struct {
	ReportInterval          int32    `json:"report_interval"`
	NodeDisableAfterSeconds int32    `json:"node_disable_after_seconds"`
	ResourceThresholdType   string   `json:"resource_threshold_type"`
	MaxResourcePct          int32    `json:"max_resource_pct"`
	MinResourceRemainPct    int32    `json:"min_resource_remain_pct"`
	HeartbeatPriorityPct    int32    `json:"heartbeat_priority_pct"`
	MaxWSPerNode            int32    `json:"max_ws_per_node"`
	LogDir                  string   `json:"log_dir"`
	EnvCheckCmds            []string `json:"env_check_cmds"`
	TaskMetadataMaxBytes    int32    `json:"task_metadata_max_bytes"`
	// 单任务 metadata 文件路径模板（agent 在任务终态上报前读取该文件并浅合并到原 metadata）。
	// 支持占位符 {namespace_id} / {task_id}。空值表示由 agent 端走兜底常量同样路径。
	TaskMetadataPathTemplate string `json:"task_metadata_path_template"`

	// 对象存储
	OSSEnabled   bool   `json:"oss_enabled"`
	OSSProvider  string `json:"oss_provider"`
	OSSEndpoint  string `json:"oss_endpoint"`
	OSSRegion    string `json:"oss_region"`
	OSSBucket    string `json:"oss_bucket"`
	OSSAccessKey string `json:"oss_access_key"`
	OSSSecretKey string `json:"oss_secret_key"`
	OSSPrefix    string `json:"oss_prefix"`
	OSSUseSSL    bool   `json:"oss_use_ssl"`

	// Agent WebSocket 服务监听设置
	AgentWSPort          int32  `json:"agent_ws_port"`
	AgentWSSessionSecret string `json:"agent_ws_session_secret"`
	AgentWSUseSSL        bool   `json:"agent_ws_use_ssl"`
	AgentWSCertPEM       string `json:"agent_ws_cert_pem"`
	AgentWSKeyPEM        string `json:"agent_ws_key_pem"`

	// Callback 默认重试策略（当 hook / per-callback 未配置时使用）
	DefaultCallbackMaxRetryNum     int32 `json:"default_callback_max_retry_num"`
	DefaultCallbackRetryIntervalMs int32 `json:"default_callback_retry_interval_ms"`

	// M8.4：全局开关（审计 / 告警）
	AuditEnabled bool `json:"audit_enabled"`
	AlertEnabled bool `json:"alert_enabled"`
}

func (s *ConfigService) Get(ctx context.Context) (*GlobalConfigDTO, error) {
	snap, err := s.uc.Get(ctx)
	if err != nil {
		return nil, err
	}
	return &GlobalConfigDTO{
		ReportInterval:           snap.ReportInterval,
		NodeDisableAfterSeconds:  snap.NodeDisableAfterSeconds,
		ResourceThresholdType:    snap.ResourceThresholdType,
		MaxResourcePct:           snap.MaxResourcePct,
		MinResourceRemainPct:     snap.MinResourceRemainPct,
		HeartbeatPriorityPct:     snap.HeartbeatPriorityPct,
		MaxWSPerNode:             snap.MaxWSPerNode,
		LogDir:                   snap.LogDir,
		EnvCheckCmds:             snap.EnvCheckCmds,
		TaskMetadataMaxBytes:     snap.TaskMetadataMaxBytes,
		TaskMetadataPathTemplate: snap.TaskMetadataPathTemplate,

		OSSEnabled:   snap.OSSEnabled,
		OSSProvider:  snap.OSSProvider,
		OSSEndpoint:  snap.OSSEndpoint,
		OSSRegion:    snap.OSSRegion,
		OSSBucket:    snap.OSSBucket,
		OSSAccessKey: snap.OSSAccessKey,
		OSSSecretKey: snap.OSSSecretKey,
		OSSPrefix:    snap.OSSPrefix,
		OSSUseSSL:    snap.OSSUseSSL,

		AgentWSPort:          snap.AgentWSPort,
		AgentWSSessionSecret: snap.AgentWSSessionSecret,
		AgentWSUseSSL:        snap.AgentWSUseSSL,
		AgentWSCertPEM:       snap.AgentWSCertPEM,
		AgentWSKeyPEM:        snap.AgentWSKeyPEM,

		DefaultCallbackMaxRetryNum:     snap.DefaultCallbackMaxRetryNum,
		DefaultCallbackRetryIntervalMs: snap.DefaultCallbackRetryIntervalMs,

		AuditEnabled: snap.AuditEnabled,
		AlertEnabled: snap.AlertEnabled,
	}, nil
}

type UpdateConfigReq struct {
	ReportInterval           int32    `json:"report_interval"`
	NodeDisableAfterSeconds  int32    `json:"node_disable_after_seconds"`
	ResourceThresholdType    string   `json:"resource_threshold_type"`
	MaxResourcePct           int32    `json:"max_resource_pct"`
	MinResourceRemainPct     int32    `json:"min_resource_remain_pct"`
	HeartbeatPriorityPct     int32    `json:"heartbeat_priority_pct"`
	MaxWSPerNode             int32    `json:"max_ws_per_node"`
	LogDir                   string   `json:"log_dir"`
	EnvCheckCmds             []string `json:"env_check_cmds"`
	TaskMetadataMaxBytes     int32    `json:"task_metadata_max_bytes"`
	TaskMetadataPathTemplate string   `json:"task_metadata_path_template"`

	OSSEnabled   bool   `json:"oss_enabled"`
	OSSProvider  string `json:"oss_provider"`
	OSSEndpoint  string `json:"oss_endpoint"`
	OSSRegion    string `json:"oss_region"`
	OSSBucket    string `json:"oss_bucket"`
	OSSAccessKey string `json:"oss_access_key"`
	OSSSecretKey string `json:"oss_secret_key"`
	OSSPrefix    string `json:"oss_prefix"`
	OSSUseSSL    bool   `json:"oss_use_ssl"`

	AgentWSPort          int32  `json:"agent_ws_port"`
	AgentWSSessionSecret string `json:"agent_ws_session_secret"`
	AgentWSUseSSL        bool   `json:"agent_ws_use_ssl"`
	AgentWSCertPEM       string `json:"agent_ws_cert_pem"`
	AgentWSKeyPEM        string `json:"agent_ws_key_pem"`

	DefaultCallbackMaxRetryNum     int32 `json:"default_callback_max_retry_num"`
	DefaultCallbackRetryIntervalMs int32 `json:"default_callback_retry_interval_ms"`

	// M8.4：全局开关
	AuditEnabled bool `json:"audit_enabled"`
	AlertEnabled bool `json:"alert_enabled"`

	Operator string `json:"-"`
}

func (s *ConfigService) Update(ctx context.Context, req *UpdateConfigReq) error {
	cmds := ""
	for i, c := range req.EnvCheckCmds {
		if i > 0 {
			cmds += "\n"
		}
		cmds += c
	}
	return s.uc.Update(ctx, &data.GlobalConfig{
		ReportInterval:           req.ReportInterval,
		NodeDisableAfterSeconds:  req.NodeDisableAfterSeconds,
		ResourceThresholdType:    req.ResourceThresholdType,
		MaxResourcePct:           req.MaxResourcePct,
		MinResourceRemainPct:     req.MinResourceRemainPct,
		HeartbeatPriorityPct:     req.HeartbeatPriorityPct,
		MaxWSPerNode:             req.MaxWSPerNode,
		LogDir:                   req.LogDir,
		EnvCheckCmds:             cmds,
		TaskMetadataMaxBytes:     req.TaskMetadataMaxBytes,
		TaskMetadataPathTemplate: req.TaskMetadataPathTemplate,

		OSSEnabled:   req.OSSEnabled,
		OSSProvider:  req.OSSProvider,
		OSSEndpoint:  req.OSSEndpoint,
		OSSRegion:    req.OSSRegion,
		OSSBucket:    req.OSSBucket,
		OSSAccessKey: req.OSSAccessKey,
		OSSSecretKey: req.OSSSecretKey,
		OSSPrefix:    req.OSSPrefix,
		OSSUseSSL:    req.OSSUseSSL,

		AgentWSPort:          req.AgentWSPort,
		AgentWSSessionSecret: req.AgentWSSessionSecret,
		AgentWSUseSSL:        req.AgentWSUseSSL,
		AgentWSCertPEM:       req.AgentWSCertPEM,
		AgentWSKeyPEM:        req.AgentWSKeyPEM,

		DefaultCallbackMaxRetryNum:     req.DefaultCallbackMaxRetryNum,
		DefaultCallbackRetryIntervalMs: req.DefaultCallbackRetryIntervalMs,

		AuditEnabled: req.AuditEnabled,
		AlertEnabled: req.AlertEnabled,
	}, req.Operator)
}

// =================== Audit ===================

type AuditService struct {
	repo *data.AuditRepo
}

func NewAuditService(repo *data.AuditRepo) *AuditService {
	return &AuditService{repo: repo}
}

type ListAuditReq struct {
	Operator   string
	Action     string
	TargetType string
	TargetID   string
	StartAt    string // RFC3339
	EndAt      string
	Page       int
	Size       int
}

type ListAuditResp struct {
	List  []*data.AuditLog `json:"list"`
	Total int64            `json:"total"`
	Page  int              `json:"page"`
	Size  int              `json:"size"`
}

func (s *AuditService) List(ctx context.Context, req *ListAuditReq) (*ListAuditResp, error) {
	f := data.AuditFilter{
		Operator:   req.Operator,
		Action:     req.Action,
		TargetType: req.TargetType,
		TargetID:   req.TargetID,
		Page:       req.Page,
		Size:       req.Size,
	}
	if req.StartAt != "" {
		if t, err := time.Parse(time.RFC3339, req.StartAt); err == nil {
			f.StartAt = t
		}
	}
	if req.EndAt != "" {
		if t, err := time.Parse(time.RFC3339, req.EndAt); err == nil {
			f.EndAt = t
		}
	}
	list, total, err := s.repo.ListWithFilter(ctx, f)
	if err != nil {
		return nil, err
	}
	return &ListAuditResp{List: list, Total: total, Page: req.Page, Size: req.Size}, nil
}

// =================== Alert ===================

type AlertService struct {
	uc *biz.AlertUsecase
}

func NewAlertService(uc *biz.AlertUsecase) *AlertService {
	return &AlertService{uc: uc}
}

type AlertChannelReq struct {
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Enabled  bool            `json:"enabled"`
	Config   json.RawMessage `json:"config"`
	Operator string          `json:"-"`
}

func (s *AlertService) CreateChannel(ctx context.Context, req *AlertChannelReq) (*data.AlertChannel, error) {
	c := &data.AlertChannel{
		Name:    req.Name,
		Type:    req.Type,
		Enabled: req.Enabled,
		Config:  string(req.Config),
	}
	if err := s.uc.CreateChannel(ctx, c, req.Operator); err != nil {
		return nil, err
	}
	return c, nil
}

type UpdateChannelReq struct {
	ID       int64           `json:"id"`
	Name     *string         `json:"name,omitempty"`
	Enabled  *bool           `json:"enabled,omitempty"`
	Config   json.RawMessage `json:"config,omitempty"`
	Operator string          `json:"-"`
}

func (s *AlertService) UpdateChannel(ctx context.Context, req *UpdateChannelReq) error {
	fields := map[string]any{}
	if req.Name != nil {
		fields["name"] = *req.Name
	}
	if req.Enabled != nil {
		fields["enabled"] = *req.Enabled
	}
	if len(req.Config) > 0 {
		// M8.5：若前端把 SecretMask 占位符原样传回（用户未真正改动敏感字段），
		// 用 DB 现存真值替换；其它字段保持入参。需要先按 ID 取当前渠道类型与配置。
		merged := string(req.Config)
		if cur, err := s.uc.GetChannel(ctx, req.ID); err == nil && cur != nil {
			merged = MergeChannelConfigSecret(cur.Type, merged, cur.Config)
		}
		fields["config"] = merged
	}
	return s.uc.UpdateChannel(ctx, req.ID, fields, req.Operator)
}

func (s *AlertService) DeleteChannel(ctx context.Context, id int64, operator string) error {
	return s.uc.DeleteChannel(ctx, id, operator)
}

// ListChannels 返回前对 SMTP.password / WeCom.webhook_url 等敏感字段做脱敏。
//
// 原 channel 对象由 biz 层从 DB 取出，直接修改它的 .Config 字段会污染缓存 /
// 影响后续 sender 取真值；这里复制一份新 slice 与新 *AlertChannel 来落地。
func (s *AlertService) ListChannels(ctx context.Context) ([]*data.AlertChannel, error) {
	raw, err := s.uc.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*data.AlertChannel, len(raw))
	for i, c := range raw {
		cp := *c
		cp.Config = MaskChannelConfig(cp.Type, cp.Config)
		out[i] = &cp
	}
	return out, nil
}

func (s *AlertService) TestSend(ctx context.Context, id int64) error {
	return s.uc.TestSend(ctx, id)
}

type ListAlertEventsReq struct {
	EventType string
	TargetID  string
	Page      int
	Size      int
}

type ListAlertEventsResp struct {
	List  []*data.AlertEvent `json:"list"`
	Total int64              `json:"total"`
	Page  int                `json:"page"`
	Size  int                `json:"size"`
}

func (s *AlertService) ListEvents(ctx context.Context, req *ListAlertEventsReq) (*ListAlertEventsResp, error) {
	list, total, err := s.uc.ListEvents(ctx, data.AlertEventFilter{
		EventType: req.EventType,
		TargetID:  req.TargetID,
		Page:      req.Page,
		Size:      req.Size,
	})
	if err != nil {
		return nil, err
	}
	return &ListAlertEventsResp{List: list, Total: total, Page: req.Page, Size: req.Size}, nil
}

// =================== Callback Logs ===================

type CallbackLogService struct {
	repo *data.CallbackLogRepo
}

func NewCallbackLogService(repo *data.CallbackLogRepo) *CallbackLogService {
	return &CallbackLogService{repo: repo}
}

func (s *CallbackLogService) ListByTask(ctx context.Context, taskID string) ([]*data.CallbackLog, error) {
	return s.repo.ListByTask(ctx, taskID)
}
