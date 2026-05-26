package conf

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config 服务端配置
type Config struct {
	Server ServerConf `yaml:"server"`
	Data   DataConf   `yaml:"data"`
	Auth   AuthConf   `yaml:"auth"`
	Policy PolicyConf `yaml:"policy"`
}

type ServerConf struct {
	HTTPAddr    string `yaml:"http_addr"`
	GRPCAddr    string `yaml:"grpc_addr"`
	WebAddr     string `yaml:"web_addr"`
	WebDir      string `yaml:"web_dir"`
	I18nDefault string `yaml:"i18n_default"`
	Timeout     int64  `yaml:"timeout"`
}

type DataConf struct {
	Database DatabaseConf `yaml:"database"`
}

type DatabaseConf struct {
	Driver string `yaml:"driver"` // sqlite | mysql
	Source string `yaml:"source"`
}

type AuthConf struct {
	Tokens []TokenConf `yaml:"tokens"`
	// RequireForConsole 是否对 /api/v1/* 控制台接口强制 Auth 校验。
	// false（默认）：未带 Authorization 时放行，便于本地/前端无登录态访问；
	// true：必须带 Authorization 且命中 yaml tokens 或数据库 active AuthKey。
	// Agent 上行 /agent/v1/* 永远不受此开关影响。
	RequireForConsole bool `yaml:"require_for_console"`
	// Console 控制台账号密码登录配置（前端登录页使用）。
	Console ConsoleAuthConf `yaml:"console"`
}

// ConsoleAuthConf 控制台账号体系：
//   - 默认仅一个内置账号（admin）；密码从配置文件读取。
//   - 登录通过后颁发 HMAC 签名的 session token，由 SessionSecret 签名。
//   - 不接入数据库表，便于私有化场景"配一个 yaml 即用"。
type ConsoleAuthConf struct {
	// Username 默认 admin
	Username string `yaml:"username"`
	// Password 明文（私有化部署，由运维通过文件权限保护）。
	// 为空时拒绝登录，避免空密码风险。
	Password string `yaml:"password"`
	// SessionSecret 用于 HMAC 签名 session token；为空则使用 Policy.Agent.WS.WSSessionSecret 兜底。
	SessionSecret string `yaml:"session_secret"`
	// SessionTTLSeconds session 过期时间（秒），默认 12 小时。
	SessionTTLSeconds int `yaml:"session_ttl_seconds"`
}

type TokenConf struct {
	Token string `yaml:"token"`
	Scope string `yaml:"scope"`
}

// PolicyConf 服务端策略与全局默认配置。
//
// 分组：
//   - Cluster：集群/调度相关（节点失联、心跳优先、资源阈值等）
//   - Agent：系统 Agent 默认配置（下发到 agent 的字段，含 ws / oss 子段；
//     ws.ws_session_secret 即整个集群的 WebSocket 共享密钥）
//
// ===== 全局配置默认值（首次启动时 seed 到 DB 单例 global_configs.id=1）=====
// 注意：仅在 DB 单例不存在时生效。一旦运维通过控制台修改过 GlobalConfig，
// 后续重启不会再以下面的值回写覆盖，避免线上配置被回滚。
// 若需强制以 yaml 为准，请先在控制台/SQL 删除 global_configs.id=1 行后再启动。
type PolicyConf struct {
	Cluster ClusterPolicyConf `yaml:"cluster"`
	Agent   AgentPolicyConf   `yaml:"agent"`
}

// ClusterPolicyConf 集群与调度策略（含 GlobalConfig 中"集群侧"默认值）。
type ClusterPolicyConf struct {
	NodeDisableAfterSeconds int `yaml:"node_disable_after_seconds"`
	DefaultReportInterval   int `yaml:"default_report_interval"`

	// 资源调度阈值类型：max | min（互斥）。仅作语义提示，校验仍由 max/min 数值互斥逻辑保证。
	DefaultResourceThresholdType string `yaml:"default_resource_threadhold_type"`
	DefaultMaxResourcePct        int    `yaml:"default_max_resource_pct"`
	DefaultMinResourceRemainPct  int    `yaml:"default_min_resource_remain_pct"`
	DefaultHeartbeatPriorityPct  int    `yaml:"default_heartbeat_priority_pct"`

	// Callback 默认重试策略（首次部署 seed 到 GlobalConfig 单例，作为 CallbackConfig /
	// CallbackHook 未显式配置时的兜底值）。
	//   - DefaultCallbackMaxRetryNum     : 最大重试次数，范围 [0,10]，0 走代码硬编码兜底（biz.DefaultCallbackMaxRetryNum=2）
	//   - DefaultCallbackRetryIntervalMs : 单次重试间隔毫秒，范围 [0,60000]，0 走代码硬编码兜底（biz.DefaultCallbackRetryIntervalMs=5000）
	// 已写入 DB 单例后，控制台改动不会被本 yaml 回滚；如需强制覆盖请先删除 global_configs.id=1。
	DefaultCallbackMaxRetryNum     int `yaml:"default_callback_max_retry_num"`
	DefaultCallbackRetryIntervalMs int `yaml:"default_callback_retry_interval_ms"`
}

// AgentPolicyConf 系统 Agent 默认配置（控制台"全局配置 → Agent 配置"页签可调；yaml 提供 seed 值）。
type AgentPolicyConf struct {
	DefaultLogDir               string   `yaml:"default_log_dir"`
	DefaultTaskMetadataMaxBytes int      `yaml:"default_task_metadata_max_bytes"`
	DefaultEnvCheckCmds         []string `yaml:"default_env_check_cmds"`
	// DefaultTaskMetadataPathTemplate 单任务 metadata 文件路径模板（agent 端读后合并上报）。
	// 支持占位符 {namespace_id} / {task_id}。仅在控制台首次部署时作为 seed 写入 GlobalConfig；
	// 控制台修改后 yaml 不再回滚。空值表示由 agent 端走兜底常量。
	DefaultTaskMetadataPathTemplate string `yaml:"default_task_metadata_path_template"`

	// WS：agent 上 WebSocket 服务相关（含单节点会话数上限）
	WS AgentWSConf `yaml:"ws"`
	// OSS：对象存储（M9：日志上传），默认禁用，按需启用
	OSS OSSDefaultConf `yaml:"oss"`
}

// AgentWSConf agent 端 WebSocket 服务配置。
type AgentWSConf struct {
	// DefaultMaxWSPerNode 单节点最大 WebSocket 会话数（agent.yaml ws.max_sessions 的下发值）。
	// 与 ws_port / ws_session_secret 等同属 WS 维度，集中在此段管理。
	DefaultMaxWSPerNode int `yaml:"default_max_ws_per_node"`
	// WSPort agent 上 WebSocket 服务监听端口（0 表示沿用 agent 本地配置）
	WSPort int `yaml:"ws_port"`
	// WSSessionSecret agent ws 会话使用的认证 secret（与 server 共享）
	WSSessionSecret string `yaml:"ws_session_secret"`
	// WSUseSSL 是否启用 wss
	WSUseSSL bool `yaml:"ws_use_ssl"`
	// WSCertPEM 启用 wss 时的证书（PEM）
	WSCertPEM string `yaml:"ws_cert_pem"`
	// WSKeyPEM 启用 wss 时的私钥（PEM）
	WSKeyPEM string `yaml:"ws_key_pem"`
}

// OSSDefaultConf OSS（对象存储）默认值。
type OSSDefaultConf struct {
	Enabled   bool   `yaml:"enabled"`
	Provider  string `yaml:"provider"` // minio | s3 | cos
	Endpoint  string `yaml:"endpoint"`
	Region    string `yaml:"region"`
	Bucket    string `yaml:"bucket"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	Prefix    string `yaml:"prefix"`
	UseSSL    bool   `yaml:"use_ssl"`
}

// Load 从 yaml 文件加载配置
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}
	c.applyDefaults()
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.Server.HTTPAddr == "" {
		c.Server.HTTPAddr = "0.0.0.0:8080"
	}
	if c.Server.GRPCAddr == "" {
		c.Server.GRPCAddr = "0.0.0.0:9090"
	}
	if c.Server.I18nDefault == "" {
		c.Server.I18nDefault = "zh-CN"
	}
	if c.Policy.Cluster.NodeDisableAfterSeconds == 0 {
		c.Policy.Cluster.NodeDisableAfterSeconds = 60
	}
	if c.Policy.Cluster.DefaultReportInterval == 0 {
		c.Policy.Cluster.DefaultReportInterval = 10
	}
	// Callback 默认重试策略：yaml 缺省 / 显式 0 时与代码硬编码常量保持一致，
	// 既保证首次 seed 进 DB 的值有意义，也避免与 biz.DefaultCallback* 走两套语义。
	if c.Policy.Cluster.DefaultCallbackMaxRetryNum == 0 {
		c.Policy.Cluster.DefaultCallbackMaxRetryNum = 2
	}
	if c.Policy.Cluster.DefaultCallbackRetryIntervalMs == 0 {
		c.Policy.Cluster.DefaultCallbackRetryIntervalMs = 5000
	}
	// Console 登录默认值
	if c.Auth.Console.Username == "" {
		c.Auth.Console.Username = "admin"
	}
	if c.Auth.Console.SessionTTLSeconds <= 0 {
		c.Auth.Console.SessionTTLSeconds = 12 * 3600
	}
	if c.Auth.Console.SessionSecret == "" {
		// 兜底使用 agent.ws.ws_session_secret（整集群 WebSocket 共享密钥）；
		// 若仍为空，运行时会拒绝颁发 token。
		c.Auth.Console.SessionSecret = c.Policy.Agent.WS.WSSessionSecret
	}
}
