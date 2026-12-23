package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server ServerConf `yaml:"server"`
	Agent  AgentConf  `yaml:"agent"`
	WS     WSConf     `yaml:"ws"`
	OSS    OSSConf    `yaml:"oss"`
}

// ServerConf 与 Server 通信的入口配置。
//
// 自 Step 3 起，Agent 上行通道（Register / Heartbeat / EnvCheck / TaskReport）
// 全部走 gRPC，复用 server 端 :9090 的 *kgrpc.Server（agentsrv.NewAgentRegister
// 已 RegisterAgentServiceServer 到同一实例）。该端点的 wire 编码由 protoc-gen-go-grpc
// 与 protobuf 共同保证，不再依赖 HTTP+JSON。
//
// 字段说明：
//   - Grpc：server 端 gRPC 监听地址（host:port 形式，例如 "127.0.0.1:9090"）；
//     不带 scheme，与 grpc.Dial 的 target 一致；如要走 TLS 由后续配置项扩展，
//     当前一律 insecure（与 server :9090 监听 plaintext 对齐）。
type ServerConf struct {
	Grpc string `yaml:"grpc"`
}

type WSConf struct {
	Enabled     bool   `yaml:"enabled"`
	Listen      string `yaml:"listen"`
	Token       string `yaml:"token"`
	MaxSessions int    `yaml:"max_sessions"`
}

type AgentConf struct {
	StateFile             string            `yaml:"state_file"`
	FakeIP                string            `yaml:"fake_ip"`
	FakeHostname          string            `yaml:"fake_hostname"`
	ReportInterval        int               `yaml:"report_interval"`
	RegisterRetryInterval int               `yaml:"register_retry_interval"`
	Labels                map[string]string `yaml:"labels"`
	// LogDir 任务日志落盘根目录；空时取 ./logs
	// 任务日志文件命名：<LogDir>/<TaskID>/<RunID>.{stdout,stderr}.log
	// 运行期由 server 心跳下发覆盖；本地 yaml 作为冷启动兜底。
	LogDir string `yaml:"log_dir"`
	// TaskPIDDir 任务子进程 PID 文件落盘目录；空时取 ./logs/pids（仅本地 yaml 控制，不随 server 下发热更新）。
	// PID 文件命名：<TaskPIDDir>/<TaskID>.pid，任务进程退出后自动清理。
	TaskPIDDir string `yaml:"task_pid_dir"`
	// EnvCheckCmds 注册时若 server 没下发会被使用；正常运行期由心跳热下发覆盖
	EnvCheckCmds []string `yaml:"env_check_cmds"`
}

// OSSConf Agent 上传日志到对象存储所需的连接配置。
//
// 字段语义与 server 端 GlobalConfig 中的 oss_* 完全对齐：
//   - 进程启动时若 yaml 中已写好，可在心跳前作为兜底；
//   - 一旦收到 server 心跳响应里的 agent_config（包含 OSS 全套字段），
//     Agent 会以心跳下发的为准刷新 runtimeState 中的 OSS 配置；
//   - WS 指令 log_upload 处理器始终读取 runtimeState 中最新的 OSS 配置。
type OSSConf struct {
	Enabled   bool   `yaml:"enabled"`
	Provider  string `yaml:"provider"`
	Endpoint  string `yaml:"endpoint"`
	Region    string `yaml:"region"`
	Bucket    string `yaml:"bucket"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	Prefix    string `yaml:"prefix"`
	UseSSL    bool   `yaml:"use_ssl"`
}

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
	// gRPC 上报地址默认值：与 server.yaml 缺省 grpc_addr 对齐。
	// 历史版本曾用 http://127.0.0.1:8080（kratos HTTP），现已下线。
	if c.Server.Grpc == "" {
		c.Server.Grpc = "127.0.0.1:9090"
	}
	if c.Agent.StateFile == "" {
		c.Agent.StateFile = "./agent-state.json"
	}
	if c.Agent.ReportInterval <= 0 {
		c.Agent.ReportInterval = 10
	}
	if c.Agent.RegisterRetryInterval <= 0 {
		c.Agent.RegisterRetryInterval = 5
	}
	if c.Agent.LogDir == "" {
		c.Agent.LogDir = "./logs"
	}
	if c.Agent.TaskPIDDir == "" {
		c.Agent.TaskPIDDir = "./logs/pids"
	}
	if c.WS.Enabled {
		if c.WS.Listen == "" {
			c.WS.Listen = "0.0.0.0:18081"
		}
		if c.WS.Token == "" {
			c.WS.Token = "secr-ws-shared-secret"
		}
		if c.WS.MaxSessions <= 0 {
			c.WS.MaxSessions = 5
		}
	}
}
