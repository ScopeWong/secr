package biz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/pkg/util"

	"golang.org/x/crypto/ssh"
)

// ClusterTask 错误
var (
	ErrClusterTaskInvalid  = errors.New("cluster_task.invalid")
	ErrClusterTaskNotFound = errors.New("cluster_task.not_found")
	ErrClusterTaskKind     = errors.New("cluster_task.kind_unsupported")
	ErrInstallAgentSSHFail = errors.New("cluster_task.install_ssh_failed")
)

// InstallAgentTarget 安装 Agent 任务的目标参数
//
// 鉴权方式二选一：密码 Password 或私钥 PrivateKey；
// 安装步骤：上传 agent 二进制 + 写入配置 + nohup 后台启动 + 等待心跳。
//
// 注意：不再接受外部传入的 agent_config 文本。sshInstallAgentRunner 在执行阶段
// 通过 ClusterTaskUsecase 注入的 agentYAMLBuilder 从全局配置实时组装，
// 避免每次安装都让用户在 UI 中手敲 YAML。
type InstallAgentTarget struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	InstallDir string `json:"install_dir"` // 远端安装路径，默认 /opt/secr-agent
	BinarySrc  string `json:"binary_src"`  // 本地 agent 二进制路径
}

// InstallAgentRunner 把"真正去执行 SSH 安装"的能力抽出来便于测试替换
type InstallAgentRunner interface {
	Run(ctx context.Context, taskID int64, target *InstallAgentTarget,
		progress func(status string, percent int32, line string))
}

// ClusterTaskUsecase 集群任务用例
//
// 关键不变量：
//   - 提交动作（SubmitInstallAgent）只入库 + 拉起异步 worker，**永不阻塞**调用方
//   - worker 内部所有进度都通过 repo.UpdateStatus / AppendLog 持久化
//   - SSH 凭据落库前会被 redactCredentials() 抹掉，避免审计/列表泄露密码
//
// 历史说明：早期 ClusterTask 还承担过 kind=upload_log 的"server 端拉日志写 OSS"任务，
// 现已重构为由 Agent 自身经 WS 指令 `log_upload` 直接上传，server 不再持有任何
// OSS 客户端 / 凭据。详见 docs/agent-websocket.md 的 log_upload 段。
type ClusterTaskUsecase struct {
	repo  data.ClusterTaskRepo
	audit *audit.Recorder
	// runner 可由外部注入；测试时替换为同步桩，避免起 goroutine
	installAgentRunner InstallAgentRunner
	// cfg 实时全局配置取值器（来源：全局配置 → Agent 配置）；nil 时退化为最小内置模板。
	// serverBaseURL 由装配方传入（如 "http://0.0.0.0:8080"），用于 agent 注册回调地址。
	cfgProvider GlobalConfigProvider
	cfg         *conf.Config
}

// NewClusterTaskUsecase 构造。cfg 可为 nil（测试场景）；serverBaseURL 用于
// agent.yaml 内部署回调地址，缺省走 BuildAgentYAML 的兜底空串处理。
func NewClusterTaskUsecase(repo data.ClusterTaskRepo, rec *audit.Recorder,
	cfgProvider GlobalConfigProvider, cfg *conf.Config) *ClusterTaskUsecase {
	uc := &ClusterTaskUsecase{
		repo:        repo,
		audit:       rec,
		cfgProvider: cfgProvider,
		cfg:         cfg,
	}
	uc.installAgentRunner = &sshInstallAgentRunner{uc: uc} // 默认真实 SSH runner，闭环回 uc 以读取最新配置
	return uc
}

// SetRunner 测试用：替换 runner
func (uc *ClusterTaskUsecase) SetRunner(r InstallAgentRunner) {
	uc.installAgentRunner = r
}

// SubmitInstallAgent 提交一个"主动安装 Agent"任务，立即返回 taskID，
// 后台 worker 异步执行 SSH 安装并实时更新 status/progress/log
func (uc *ClusterTaskUsecase) SubmitInstallAgent(ctx context.Context, t *InstallAgentTarget, operator string) (int64, error) {
	if t == nil {
		return 0, ErrClusterTaskInvalid
	}
	if t.Host == "" || t.User == "" {
		return 0, ErrClusterTaskInvalid
	}
	if t.Port <= 0 {
		t.Port = 22
	}
	if t.Password == "" && t.PrivateKey == "" {
		return 0, ErrClusterTaskInvalid
	}
	if t.InstallDir == "" {
		t.InstallDir = "/opt/secr-agent"
	}

	// 落库时抹掉敏感字段（密码/私钥），仅在内存 target 里保留
	persisted := redactCredentials(t)
	targetJSON, err := json.Marshal(persisted)
	if err != nil {
		return 0, ErrClusterTaskInvalid
	}

	ct := &data.ClusterTask{
		Kind:     data.ClusterTaskKindInstallAgent,
		Status:   data.ClusterTaskStatusPending,
		Progress: 0,
		Target:   string(targetJSON),
		Operator: operator,
	}
	if err := uc.repo.Create(ctx, ct); err != nil {
		return 0, err
	}
	if uc.audit != nil {
		_ = uc.audit.Record(ctx, operator,
			audit.ActionClusterTaskSubmit, audit.TargetClusterTask,
			strconv.FormatInt(ct.ID, 10),
			map[string]any{"kind": ct.Kind, "host": t.Host, "user": t.User})
	}

	// 拉起 worker。使用解耦 ctx，避免请求 ctx 被取消导致安装中断
	workerCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	go func() {
		defer cancel()
		uc.installAgentRunner.Run(workerCtx, ct.ID, t, func(status string, percent int32, line string) {
			if line != "" {
				_ = uc.repo.AppendLog(workerCtx, ct.ID, line)
			}
			if status != "" {
				_ = uc.repo.UpdateStatus(workerCtx, ct.ID, status, percent)
			}
		})
	}()

	return ct.ID, nil
}

// Get 查询单条
func (uc *ClusterTaskUsecase) Get(ctx context.Context, id int64) (*data.ClusterTask, error) {
	t, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, ErrClusterTaskNotFound
	}
	return t, nil
}

// List 分页查询
func (uc *ClusterTaskUsecase) List(ctx context.Context, kind, status string, page, size int) ([]*data.ClusterTask, int64, error) {
	return uc.repo.List(ctx, kind, status, page, size)
}

// redactCredentials 落库前抹掉敏感字段
func redactCredentials(in *InstallAgentTarget) *InstallAgentTarget {
	out := *in
	if out.Password != "" {
		out.Password = "***"
	}
	if out.PrivateKey != "" {
		out.PrivateKey = "***"
	}
	return &out
}

// ============ 真实 SSH Runner ============

// sshInstallAgentRunner 真实通过 ssh 安装 agent
//
// 步骤（每完成一步上报进度）：
//
//	10%  建立 SSH 连接
//	30%  mkdir 安装目录
//	60%  scp/sftp 上传 agent 二进制（这里用 cat > file 简化）
//	80%  写入 agent.yaml
//	90%  nohup 启动 agent
//	100% 标记 success
//
// agent.yaml 内容由 uc.agentYAMLBuilder 实时生成（来源：全局配置 → Agent 配置）。
type sshInstallAgentRunner struct {
	uc *ClusterTaskUsecase
}

func (r *sshInstallAgentRunner) Run(ctx context.Context, taskID int64, t *InstallAgentTarget,
	report func(status string, percent int32, line string)) {

	report(data.ClusterTaskStatusRunning, 5, fmt.Sprintf("[%s] start installing agent on %s:%d as %s",
		time.Now().Format(time.RFC3339), t.Host, t.Port, t.User))

	cfg, err := buildSSHClientConfig(t)
	if err != nil {
		report(data.ClusterTaskStatusFailed, 0, "build ssh config failed: "+err.Error())
		return
	}

	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	client, err := dialSSH(ctx, addr, cfg)
	if err != nil {
		report(data.ClusterTaskStatusFailed, 0, "ssh dial failed: "+err.Error())
		return
	}
	defer client.Close()
	report("", 10, "ssh connected")

	// 1. mkdir
	if out, err := runSSHCmd(client, fmt.Sprintf("mkdir -p %s", shellQuote(t.InstallDir))); err != nil {
		report(data.ClusterTaskStatusFailed, 10, "mkdir failed: "+err.Error()+" | "+out)
		return
	}
	report("", 30, "install dir prepared: "+t.InstallDir)

	// 2. 由全局配置组装 agent.yaml
	yamlText, err := r.resolveAgentYAML(ctx)
	if err != nil {
		report(data.ClusterTaskStatusFailed, 30, "build agent.yaml failed: "+err.Error())
		return
	}
	cfgPath := strings.TrimRight(t.InstallDir, "/") + "/agent.yaml"
	writeCfgCmd := fmt.Sprintf("cat > %s <<'SECR_EOF'\n%s\nSECR_EOF",
		shellQuote(cfgPath), yamlText)
	if out, err := runSSHCmd(client, writeCfgCmd); err != nil {
		report(data.ClusterTaskStatusFailed, 30, "write config failed: "+err.Error()+" | "+out)
		return
	}
	report("", 60, "agent.yaml written from global config")

	// 3. 期望 agent 二进制已经在远端 PATH 或本步无需上传时，跳过上传。
	//    生产环境推荐使用 SFTP / scp / Ansible，这里仅落地"配置写入 + 启动"路径。
	binCmd := "command -v secr-agent || echo NOT_FOUND"
	out, err := runSSHCmd(client, binCmd)
	if err != nil {
		report(data.ClusterTaskStatusFailed, 60, "check agent binary failed: "+err.Error())
		return
	}
	if strings.Contains(out, "NOT_FOUND") {
		report(data.ClusterTaskStatusFailed, 60,
			"secr-agent binary not found in remote PATH; please ship the binary manually first")
		return
	}
	report("", 80, "agent binary located: "+strings.TrimSpace(out))

	// 4. 启动 agent
	startCmd := fmt.Sprintf("nohup secr-agent -config %s >/tmp/secr-agent.log 2>&1 &",
		shellQuote(cfgPath))
	if out, err := runSSHCmd(client, startCmd); err != nil {
		report(data.ClusterTaskStatusFailed, 80, "start agent failed: "+err.Error()+" | "+out)
		return
	}
	report(data.ClusterTaskStatusSuccess, 100, "agent started; please verify by checking heartbeat in node list")
}

// resolveAgentYAML 通过 cfg + serverBaseURL 实时组装 agent.yaml；缺失时退化为最小内置模板。
func (r *sshInstallAgentRunner) resolveAgentYAML(ctx context.Context) (string, error) {
	if r.uc != nil && r.uc.cfgProvider != nil {
		snap, err := r.uc.cfgProvider.Get(ctx)
		if err != nil {
			return "", err
		}
		return BuildAgentYAML(snap, r.buildAgentReportGrpcAddr()), nil
	}
	// 兜底：保证 agent 能启动，仅依赖默认值
	return defaultAgentYAML(""), nil
}

// buildAgentReportGrpcAddr 拼装 agent 上报用的 gRPC target（host:port）。
//
// 取值策略：
//   - host：用 util.ResolveLocalIP() 取出 server 进程的可达对外 IP，
//     避免把 listener 的 0.0.0.0 直接发给 agent。
//   - port：从 cfg.Server.GRPCAddr（形如 "0.0.0.0:9090"）的最后一段取端口；
//     SplitHostPort 解析失败时退化到默认 9090，避免拼出畸形地址。
func (r *sshInstallAgentRunner) buildAgentReportGrpcAddr() string {
	grpcAddr := r.uc.cfg.Server.GRPCAddr
	_, port, err := net.SplitHostPort(grpcAddr)
	if err != nil || port == "" {
		port = "9090"
	}
	return net.JoinHostPort(util.ResolveLocalIP(), port)
}

func buildSSHClientConfig(t *InstallAgentTarget) (*ssh.ClientConfig, error) {
	cfg := &ssh.ClientConfig{
		User:    t.User,
		Timeout: 10 * time.Second,
		// 生产建议绑定 known_hosts；此处为了便于集群批量安装放宽校验。
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}
	if t.PrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(t.PrivateKey))
		if err != nil {
			return nil, fmt.Errorf("parse private key: %w", err)
		}
		cfg.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	} else if t.Password != "" {
		cfg.Auth = []ssh.AuthMethod{ssh.Password(t.Password)}
	} else {
		return nil, errors.New("no auth method provided")
	}
	return cfg, nil
}

func dialSSH(ctx context.Context, addr string, cfg *ssh.ClientConfig) (*ssh.Client, error) {
	type result struct {
		client *ssh.Client
		err    error
	}
	ch := make(chan result, 1)
	go func() {
		c, e := ssh.Dial("tcp", addr, cfg)
		ch <- result{c, e}
	}()
	select {
	case r := <-ch:
		return r.client, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func runSSHCmd(client *ssh.Client, cmd string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if err := sess.Run(cmd); err != nil {
		return stdout.String() + stderr.String(), err
	}
	return stdout.String() + stderr.String(), nil
}

// shellQuote 简单 shell 单引号转义
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ============ agent.yaml 组装 ============

// BuildAgentYAML 根据全局配置 + server 可达地址组装 agent.yaml 文本。
//
// 输出层级（与 agent 端 config.Config 保持一致；自 Step 3 起 agent 上行通道已
// 全面切到 gRPC，故 server.* 段写 grpc: 字段而非旧的 base_url:）：
//
//	server:
//	  grpc: <reportGrpcAddr>      # host:port 形式，例如 192.168.1.5:9090
//	agent:
//	  state_file: ./agent-state.json
//	  report_interval: <GlobalConfig.ReportInterval>
//	  log_dir: <GlobalConfig.LogDir>
//	ws:
//	  enabled: <GlobalConfig.AgentWSPort > 0>
//	  listen: 0.0.0.0:<AgentWSPort>
//	  token: <AgentWSSessionSecret>
//	  max_sessions: <MaxWSPerNode>
//
// 当某些字段未配置时落到 agent 端的 applyDefaults 兜底，无需在 server 侧重复默认值。
// snap 为 nil 时仅写一个最小骨架，仍可启动。
func BuildAgentYAML(snap *GlobalConfigSnapshot, reportGrpcAddr string) string {
	var b strings.Builder
	b.WriteString("# generated by secr-server / cluster install task. do not edit by hand.\n")
	b.WriteString("server:\n")
	b.WriteString("  grpc: ")
	b.WriteString(yamlString(strings.TrimSpace(reportGrpcAddr)))
	b.WriteString("\n")

	b.WriteString("agent:\n")
	b.WriteString("  state_file: \"./agent-state.json\"\n")
	if snap != nil && snap.ReportInterval > 0 {
		fmt.Fprintf(&b, "  report_interval: %d\n", snap.ReportInterval)
	}
	if snap != nil && strings.TrimSpace(snap.LogDir) != "" {
		b.WriteString("  log_dir: ")
		b.WriteString(yamlString(snap.LogDir))
		b.WriteString("\n")
	}

	if snap != nil && snap.AgentWSPort > 0 {
		b.WriteString("ws:\n")
		b.WriteString("  enabled: true\n")
		fmt.Fprintf(&b, "  listen: \"0.0.0.0:%d\"\n", snap.AgentWSPort)
		if strings.TrimSpace(snap.AgentWSSessionSecret) != "" {
			b.WriteString("  token: ")
			b.WriteString(yamlString(snap.AgentWSSessionSecret))
			b.WriteString("\n")
		}
		if snap.MaxWSPerNode > 0 {
			fmt.Fprintf(&b, "  max_sessions: %d\n", snap.MaxWSPerNode)
		}
	}
	return b.String()
}

// defaultAgentYAML 在缺少全局配置时的最小骨架，仅保证 agent 能起来连回 server。
// 参数名 serverGrpcAddr 与 BuildAgentYAML 第二参对齐（host:port 形式）。
func defaultAgentYAML(serverGrpcAddr string) string {
	return BuildAgentYAML(nil, serverGrpcAddr)
}

// yamlString 将任意字符串渲染为安全的 yaml 标量值（统一加双引号 + 转义双引号 / 反斜杠）。
//
// 不依赖 yaml.Marshal 是为了避免引入额外依赖；这里只做最保守的转义即可，
// 因为 agent.yaml 的字段均为 ASCII 配置值，不存在控制字符。
func yamlString(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return "\"" + escaped + "\""
}
