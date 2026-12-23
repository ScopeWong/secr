package data

import "time"

// 节点状态
const (
	NodeStatusPending  int32 = 0 // 待注册（环境检查中）
	NodeStatusEnabled  int32 = 1 // 启用
	NodeStatusDisabled int32 = 2 // 禁用
	NodeStatusOffline  int32 = 3 // 离线
)

// 任务状态（字符串枚举：方便前端展示）
const (
	TaskStateDraft     = "draft" // 草稿：仅占位，未分配节点、未下发
	TaskStatePending   = "pending"
	TaskStateScheduled = "scheduled"
	TaskStateRunning   = "running"
	// TaskStateSuspended 已挂起：agent 对进程发了 SIGSTOP，可恢复。
	TaskStateSuspended = "suspended"
	TaskStateSucceeded = "succeeded"
	TaskStateFailed    = "failed"
	TaskStateCanceled  = "canceled"
	TaskStateTimeout   = "timeout"
)

// 任务组状态
const (
	TaskGroupStateDraft            = "draft"
	TaskGroupStateSubmitted        = "submitted"
	TaskGroupStateSucceeded        = "succeeded"         // 子任务全部 succeeded
	TaskGroupStateFailed           = "failed"            // 子任务全部失败/取消/超时
	TaskGroupStatePartialSucceeded = "partial_succeeded" // 部分成功
)

// IsTaskGroupTerminal 任务组是否到达终态
func IsTaskGroupTerminal(state string) bool {
	switch state {
	case TaskGroupStateSucceeded, TaskGroupStateFailed, TaskGroupStatePartialSucceeded:
		return true
	}
	return false
}

// Job 实例来源
const (
	InstanceSourceTask  = "task"
	InstanceSourceGroup = "group"
)

// 调度模式
const (
	TargetModeAuto   = "auto"
	TargetModeManual = "manual"
)

// 回调认证类型
const (
	CallbackAuthNone   = ""
	CallbackAuthBearer = "bearer"
	CallbackAuthBasic  = "basic"
)

// 回调模式（M10：扩展 MySQL 数据库回调）
//
//   - CallbackModeHTTP   POST 到 callback_url（默认；空字符串兼容旧数据）
//   - CallbackModeMySQL  连接 callback_mysql_dsn 执行 callback_mysql_sql（参数化）
const (
	CallbackModeHTTP  = "http"
	CallbackModeMySQL = "mysql"
)

// 告警渠道类型
const (
	AlertChannelSMTP  = "smtp"
	AlertChannelWeCom = "wecom"
)

// 告警事件类型
const (
	AlertEventNodeOffline        = "node.offline"
	AlertEventNodeEnvMissing     = "node.env_missing"
	AlertEventTaskFailed         = "task.failed"
	AlertEventTaskTimeout        = "task.timeout"
	AlertEventTaskDispatchFailed = "task.dispatch_failed" // 节点离线导致已 scheduled 任务无法下发
)

// 回调状态
const (
	CallbackPending   = "pending"
	CallbackSucceeded = "succeeded"
	CallbackFailed    = "failed"
)

// Node 节点表
type Node struct {
	ID              int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	NodeID          string    `gorm:"type:varchar(64);uniqueIndex;not null" json:"node_id"`
	IP              string    `gorm:"type:varchar(64);index" json:"ip"`
	Hostname        string    `gorm:"type:varchar(128)" json:"hostname"`
	Status          int32     `gorm:"type:tinyint;not null;default:0;index" json:"status"`
	DisableReason   string    `gorm:"type:varchar(255)" json:"disable_reason"`
	Labels          string    `gorm:"type:text" json:"labels"` // json
	LastHeartbeatAt time.Time `gorm:"index" json:"last_heartbeat_at"`
	CPUTotal        int32     `json:"cpu_total"`
	CPUUsed         int32     `json:"cpu_used"`
	// 新版细分 CPU 指标（百分比 0~100，两位小数）。
	// 由 agent collector 上报，用于节点详情页展示与举荐评分（candidate_pick.score 直接使用 cpu_idle_pct）。
	// 旧 agent 不上报时这些字段为 0，举荐器会回退到使用 CPUUsed 字段计算 cpuFree。
	CPUUsedPct   float64 `gorm:"type:double;default:0" json:"cpu_used_pct"`
	CPUIdlePct   float64 `gorm:"type:double;default:0" json:"cpu_idle_pct"`
	CPUSystemPct float64 `gorm:"type:double;default:0" json:"cpu_system_pct"`
	// CPUIoWaitPct I/O wait 占用率（百分比 0~100，两位小数）。
	CPUIoWaitPct float64 `gorm:"type:double;default:0" json:"cpu_io_wait_pct"`
	CPUAgentPct  float64 `gorm:"type:double;default:0" json:"cpu_agent_pct"`
	// TopProcesses 单核 CPU 占用 ≥ 阈值（默认 10%）的进程列表（JSON 字符串），
	// 落库形如：{"top_used_min_pct":10,"process_list":[{"pid":123,"cmd":"...","cpu":120.5,"user":"root"}, ...]}
	// 仅用于详情页展示；列表上限 20 条（agent 端裁剪）。
	TopProcesses string    `gorm:"type:text" json:"top_processes"`
	MemTotal     int64     `json:"mem_total"`
	MemUsed      int64     `json:"mem_used"`
	DiskTotal    int64     `json:"disk_total"`
	DiskUsed     int64     `json:"disk_used"`
	RunningTasks int32     `json:"running_tasks"`
	WSEnabled    bool      `gorm:"type:tinyint;default:0" json:"ws_enabled"`
	WSAllowExec  bool      `gorm:"type:tinyint;default:0" json:"ws_allow_exec"`
	WSAddr       string    `gorm:"type:varchar(64)" json:"ws_addr"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// AuditLog 审计日志
type AuditLog struct {
	ID         int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Operator   string    `gorm:"type:varchar(64);index" json:"operator"`
	Action     string    `gorm:"type:varchar(64);index" json:"action"`
	TargetType string    `gorm:"type:varchar(32);index" json:"target_type"`
	TargetID   string    `gorm:"type:varchar(64);index" json:"target_id"`
	Detail     string    `gorm:"type:text" json:"detail"`
	CreatedAt  time.Time `gorm:"index" json:"created_at"`
}

// Task 任务定义（一次提交一个 Task；重跑会生成新的 TaskRun）
type Task struct {
	ID              int64      `gorm:"primaryKey;autoIncrement" json:"id"`
	TaskID          string     `gorm:"type:varchar(64);uniqueIndex;not null" json:"task_id"`
	NamespaceID     int64      `gorm:"index;default:0" json:"namespace_id"` // 0 表示无（兼容旧数据）
	GroupID         int64      `gorm:"index;default:0" json:"group_id"`     // 0 表示独立任务；>0 表示归属任务组
	Name            string     `gorm:"type:varchar(128);not null" json:"name"`
	Cmd             string     `gorm:"type:text;not null" json:"cmd"`
	CPULimit        int32      `json:"cpu_limit"`                                    // % 0~100；0 表示不限
	MemLimitMB      int32      `json:"mem_limit_mb"`                                 // MB；0 表示不限
	TimeoutSec      int32      `json:"timeout_sec"`                                  // 秒；0 表示不限
	TargetMode      string     `gorm:"type:varchar(16);not null" json:"target_mode"` // auto | manual
	TargetNodeID    string     `gorm:"type:varchar(64);index" json:"target_node_id"` // manual 必填
	State           string     `gorm:"type:varchar(16);not null;index" json:"state"`
	ScheduledNodeID string     `gorm:"type:varchar(64);index" json:"scheduled_node_id"`
	ExitCode        int32      `json:"exit_code"`
	Operator        string     `gorm:"type:varchar(64);index" json:"operator"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	// M4：终态回调
	CallbackURL  string `gorm:"type:varchar(512)" json:"callback_url"`
	CallbackAuth string `gorm:"type:varchar(32)" json:"callback_auth"`  // ""(none) | bearer | basic
	CallbackCred string `gorm:"type:varchar(255)" json:"callback_cred"` // bearer: token; basic: "user:pass"
	// M10：回调模式扩展（http 兼容旧数据为空；mysql 走 SQL 参数化执行）
	CallbackMode     string `gorm:"type:varchar(16);default:'http'" json:"callback_mode"`
	CallbackMySQLDSN string `gorm:"type:varchar(512)" json:"callback_mysql_dsn"` // "user:pass@tcp(host:3306)/db?parseTime=true"
	CallbackMySQLSQL string `gorm:"type:text" json:"callback_mysql_sql"`         // SQL 模板，支持 ${path.to.field} / ${*}
	// M6：任务元数据（JSON 字符串，受全局配置 TaskMetadataMaxBytes 限制）
	Metadata  string    `gorm:"type:text" json:"metadata"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TaskRun 单次执行记录（一个 Task 可能有多次 run：rerun / retry）
type TaskRun struct {
	ID          int64      `gorm:"primaryKey;autoIncrement" json:"id"`
	TaskID      string     `gorm:"type:varchar(64);index;not null" json:"task_id"`
	NodeID      string     `gorm:"type:varchar(64);index;not null" json:"node_id"`
	NamespaceID int64      `gorm:"index;default:0" json:"namespace_id"`                // 冗余：便于按命名空间统计
	GroupID     int64      `gorm:"index;default:0" json:"group_id"`                    // 冗余：>0 表示来自任务组
	Source      string     `gorm:"type:varchar(8);default:'task';index" json:"source"` // task | group
	State       string     `gorm:"type:varchar(16);not null;index" json:"state"`
	ExitCode    int32      `json:"exit_code"`
	StdoutURL   string     `gorm:"type:varchar(255)" json:"stdout_url"`
	StderrURL   string     `gorm:"type:varchar(255)" json:"stderr_url"`
	StdoutTail  string     `gorm:"type:text" json:"stdout_tail"`
	StderrTail  string     `gorm:"type:text" json:"stderr_tail"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// IsTerminal 任务是否到达终态
func IsTerminal(state string) bool {
	switch state {
	case TaskStateSucceeded, TaskStateFailed, TaskStateCanceled, TaskStateTimeout:
		return true
	}
	return false
}

// TaskGroup 任务组：可包含多个任务
type TaskGroup struct {
	ID          int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	GroupID     string `gorm:"type:varchar(64);uniqueIndex;not null" json:"group_id"`
	Name        string `gorm:"type:varchar(128);not null" json:"name"`
	Description string `gorm:"type:varchar(255)" json:"description"`
	NamespaceID int64  `gorm:"index;default:0" json:"namespace_id"`
	State       string `gorm:"type:varchar(20);not null;index;default:'draft'" json:"state"` // draft | submitted | succeeded | failed | partial_succeeded
	Operator    string `gorm:"type:varchar(64);index" json:"operator"`
	// 任务组级资源上限（0 表示不限）；下发子任务时取 min(task, group)
	CPULimit    int32      `json:"cpu_limit"`    // % 0~100
	MemLimitMB  int32      `json:"mem_limit_mb"` // MB
	SubmittedAt *time.Time `json:"submitted_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// GlobalConfig 全局配置（单例：id=1）
type GlobalConfig struct {
	ID                      int64 `gorm:"primaryKey" json:"id"`
	ReportInterval          int32 `json:"report_interval"`            // 心跳上报间隔（秒）
	NodeDisableAfterSeconds int32 `json:"node_disable_after_seconds"` // 失联多久后置离线
	// max/min 互斥：MaxResourcePct > 0 表示按"最高占用"，MinResourceRemainPct > 0 表示按"最低剩余"
	// ResourceThresholdType 显式标注当前使用哪一种阈值模式（"max" | "min"），
	// 仅作语义提示与前端 UI 切换依据；最终调度仍以 MaxResourcePct / MinResourceRemainPct 数值（互斥）为准。
	// 兼容旧数据：空字符串视为 "max"。
	ResourceThresholdType string `gorm:"type:varchar(8);default:'max'" json:"resource_threshold_type"`
	MaxResourcePct        int32  `json:"max_resource_pct"`
	MinResourceRemainPct  int32  `json:"min_resource_remain_pct"`
	// HeartbeatPriorityPct 心跳时间优先允许的评分相差百分比（0-20，0=禁用）
	// 评分差距在 top × pct% 以内的候选节点，按 LastHeartbeatAt 更近者优先
	HeartbeatPriorityPct int32  `json:"heartbeat_priority_pct"`
	MaxWSPerNode         int32  `json:"max_ws_per_node"` // 单节点最大 WebSocket 会话数
	LogDir               string `gorm:"type:varchar(255)" json:"log_dir"`
	EnvCheckCmds         string `gorm:"type:text" json:"env_check_cmds"` // 一行一条命令
	// M6：任务 metadata 上限字节数（0 / 未设置 -> 使用默认 2048）
	TaskMetadataMaxBytes int32 `json:"task_metadata_max_bytes"`
	// 单任务 metadata 文件路径模板（agent 在任务终态上报前读取该文件并浅合并到 task.metadata）。
	// 支持占位符 {namespace_id} / {task_id}；空值由 agent 端走兜底常量。
	TaskMetadataPathTemplate string `gorm:"type:varchar(255)" json:"task_metadata_path_template"`
	// M9：对象存储（MinIO / AWS S3 / 腾讯云 COS）配置
	OSSEnabled bool `gorm:"default:false" json:"oss_enabled"`
	// OSSProvider 对象存储类型：minio | s3 | cos（空值兼容旧数据，按 minio 处理）
	OSSProvider  string `gorm:"type:varchar(16)" json:"oss_provider"`
	OSSEndpoint  string `gorm:"type:varchar(255)" json:"oss_endpoint"`   // 例：play.min.io / cos.ap-guangzhou.myqcloud.com
	OSSRegion    string `gorm:"type:varchar(64)" json:"oss_region"`      // 可选，COS / S3 必填
	OSSBucket    string `gorm:"type:varchar(128)" json:"oss_bucket"`     // 桶名
	OSSAccessKey string `gorm:"type:varchar(128)" json:"oss_access_key"` // AccessKeyID / SecretId
	OSSSecretKey string `gorm:"type:varchar(255)" json:"oss_secret_key"` // SecretAccessKey / SecretKey（落库不脱敏，但 API 返回需 mask）
	OSSPrefix    string `gorm:"type:varchar(128)" json:"oss_prefix"`     // 对象 key 前缀，例："task-logs/"
	OSSUseSSL    bool   `gorm:"default:true" json:"oss_use_ssl"`

	// Agent WebSocket 服务监听设置（下发到 agent.yaml 的对应字段）
	// AgentWSPort agent 上 WebSocket 服务监听端口（0 表示沿用 agent 本地配置）
	AgentWSPort int32 `json:"agent_ws_port"`
	// AgentWSSessionSecret agent ws 会话使用的认证 secret（与 server 共享）
	AgentWSSessionSecret string `gorm:"type:varchar(255)" json:"agent_ws_session_secret"`
	// AgentWSUseSSL 是否启用 wss
	AgentWSUseSSL bool `gorm:"default:false" json:"agent_ws_use_ssl"`
	// AgentWSCertPEM 启用 wss 时的证书（PEM）
	AgentWSCertPEM string `gorm:"type:text" json:"agent_ws_cert_pem"`
	// AgentWSKeyPEM 启用 wss 时的私钥（PEM）
	AgentWSKeyPEM string `gorm:"type:text" json:"agent_ws_key_pem"`

	// Callback 默认重试策略（当 CallbackConfig / CallbackHook 未显式配置时使用）。
	// 0 表示走硬编码兜底（2 次 / 5000ms）；biz.GlobalConfigSnapshot.Get() 中合并默认值。
	DefaultCallbackMaxRetryNum     int32 `json:"default_callback_max_retry_num"`
	DefaultCallbackRetryIntervalMs int32 `json:"default_callback_retry_interval_ms"`

	// M8.4：全局开关——审计日志 / 告警通知。默认 true（保持旧行为）；
	// 关闭后 Recorder.Record / AlertUsecase.Trigger 直接 noop 返回 nil。
	// 用 *bool 不合适（gorm 兼容性差且要处理 nil），改用 bool + default:true，
	// SeedIfAbsent 与 EnsureSwitchDefaults 共同保证旧数据回填为 true。
	AuditEnabled bool `gorm:"default:true" json:"audit_enabled"`
	AlertEnabled bool `gorm:"default:true" json:"alert_enabled"`

	UpdatedBy string    `gorm:"type:varchar(64)" json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AlertChannel 告警渠道
type AlertChannel struct {
	ID        int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Name      string    `gorm:"type:varchar(64);not null;uniqueIndex" json:"name"`
	Type      string    `gorm:"type:varchar(16);not null;index" json:"type"` // smtp | wecom
	Enabled   bool      `gorm:"index;default:true" json:"enabled"`
	Config    string    `gorm:"type:text;not null" json:"config"` // JSON
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AlertEvent 告警事件流水（也用于 5 分钟去重判定 + 前端展示）
type AlertEvent struct {
	ID         int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	EventType  string    `gorm:"type:varchar(32);not null;index" json:"event_type"`
	TargetID   string    `gorm:"type:varchar(64);index" json:"target_id"`
	Severity   string    `gorm:"type:varchar(16);default:'warn'" json:"severity"`
	Title      string    `gorm:"type:varchar(255)" json:"title"`
	Message    string    `gorm:"type:text" json:"message"`
	ChannelIDs string    `gorm:"type:varchar(128)" json:"channel_ids"`                // 已发送渠道 id 列表
	Status     string    `gorm:"type:varchar(16);default:'sent';index" json:"status"` // sent | failed | suppressed
	CreatedAt  time.Time `gorm:"index" json:"created_at"`
}

// CallbackHook 回调方式（独立可复用的回调配置）
//
// 设计要点：
//   - Type：http | mysql；与 CallbackMode* 常量保持一致
//   - ConfigJSON：pretty JSON（两空格缩进）；按 SHA-256 计算 Hash，确保完全一致的配置只存一份
//   - Hash：64 位 hex（SHA-256）；唯一索引，新建时若 hash 已存在直接复用对应记录
//   - Name：人类可读名称（前端必须能展示）；同一 hash 下名称可重复，仅作展示
type CallbackHook struct {
	ID         int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	Name       string `gorm:"type:varchar(128);not null;index" json:"name"`
	Type       string `gorm:"type:varchar(16);not null;index" json:"type"` // http | mysql
	ConfigJSON string `gorm:"type:text;not null" json:"config_json"`       // pretty JSON
	Hash       string `gorm:"type:varchar(64);not null;uniqueIndex" json:"hash"`
	// hook 自带的默认重试策略；**不参与 hash 计算**（保证同 mysql/http 子配置仍能正确去重）。
	// 0 表示未设置，回退到 GlobalConfig.DefaultCallback* 或硬编码兜底。
	MaxRetryNum              int32     `gorm:"default:0" json:"max_retry_num"`
	RetryIntervalMillisecond int32     `gorm:"default:0" json:"retry_interval_millisecond"`
	CreatedAt                time.Time `json:"created_at"`
	UpdatedAt                time.Time `json:"updated_at"`
}

// TableName 显式指定表名（避免 GORM 复数化为 callback_hook 之外的命名）
func (CallbackHook) TableName() string { return "callback_hook" }

// TaskCallbackBinding 任务 ↔ 回调方式的中间表（一对多）
//
//   - TaskIDStr：业务任务 ID（与 Task.TaskID 对齐，便于跨表查询）
//   - HookID：CallbackHook.ID
//   - 复合唯一：同一 task 不允许重复绑定同一 hook
type TaskCallbackBinding struct {
	ID        int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	TaskIDStr string    `gorm:"type:varchar(64);not null;index:idx_task_hook,unique,priority:1" json:"task_id"`
	HookID    int64     `gorm:"not null;index:idx_task_hook,unique,priority:2;index" json:"hook_id"`
	CreatedAt time.Time `json:"created_at"`
}

// TableName 显式指定表名
func (TaskCallbackBinding) TableName() string { return "task_callback_bindings" }

// CallbackLog 回调日志
type CallbackLog struct {
	ID         int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	TaskID     string `gorm:"type:varchar(64);index" json:"task_id"`
	URL        string `gorm:"type:varchar(512)" json:"url"`
	Status     string `gorm:"type:varchar(16);index" json:"status"` // pending|succeeded|failed
	Attempts   int32  `json:"attempts"`
	HTTPStatus int32  `json:"http_status"`
	RespBody   string `gorm:"type:text" json:"resp_body"`
	Error      string `gorm:"type:varchar(512)" json:"error"`
	// M10：回调模式（http 兼容旧数据为空字符串）
	Mode         string `gorm:"type:varchar(16);default:'http'" json:"mode"`
	RowsAffected int64  `json:"rows_affected"` // mysql 模式下记录受影响行数
	// M11：关联的 hook id（0 表示老数据，未走 hook 表）
	HookID    int64     `gorm:"index;default:0" json:"hook_id"`
	HookName  string    `gorm:"type:varchar(128)" json:"hook_name"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
