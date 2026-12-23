package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/secr/agent/internal/client"
	"github.com/secr/agent/internal/collector"
	"github.com/secr/agent/internal/config"
	"github.com/secr/agent/internal/executor"
	"github.com/secr/agent/internal/storage"
	"github.com/secr/agent/internal/ws"
	"go.uber.org/zap"
)

var (
	configPath = flag.String("config", "configs/agent.yaml", "agent config file")
	fakeIP     = flag.String("fake-ip", "", "override fake_ip (for local multi-node test)")
	fakeHost   = flag.String("fake-hostname", "", "override fake_hostname")
	stateFile  = flag.String("state", "", "override agent state file path")
)

func main() {
	flag.Parse()
	log, _ := zap.NewProduction()
	defer log.Sync()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatal("load config failed", zap.Error(err))
	}
	if *fakeIP != "" {
		cfg.Agent.FakeIP = *fakeIP
	}
	if *fakeHost != "" {
		cfg.Agent.FakeHostname = *fakeHost
	}
	if *stateFile != "" {
		cfg.Agent.StateFile = *stateFile
	}

	state, err := storage.Load(cfg.Agent.StateFile)
	if err != nil {
		log.Fatal("load state failed", zap.Error(err))
	}

	cli := client.New(cfg.Server.Grpc)
	defer func() { _ = cli.Close() }()
	mgr := executor.NewManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// runtimeState 集中持有"会被 server 心跳响应热更新"的字段：
	//   - logDir：派发任务的日志根目录（runDispatched 闭包读取）
	//   - wsAddr：上报给 server 的本机 ws 地址（heartbeatLoop 携带）
	//   - oss / nodeID：WS 指令 log_upload 处理器读取，用于上传节点日志到对象存储
	// 心跳响应里的 agent_config 段会驱动 ws.Manager.ApplyConfig + 这里的字段刷新。
	rt := &runtimeState{logDir: cfg.Agent.LogDir}
	// 进程启动用本地 yaml 的 OSS 兜底；随后心跳下发会刷新（含真正的 nodeID）
	rt.setOSSFromYAML(cfg.OSS, state.NodeID)

	// 启动 WebSocket 服务器（如果配置启用）。
	// 注意：进程内仅持有一份 ws.Manager，后续配置变更触发 ApplyConfig 实现端口/证书/token 热切换。
	wsMgr := ws.NewManager(ctx, log)
	// 把 runtimeState 作为 OSS 配置 provider 注入；新建/重启的 ws.Server 都能拿到最新 OSS 配置
	wsMgr.SetOSSProvider(rt)
	if cfg.WS.Enabled {
		// 推断本机 IP，用于上报 WS 地址
		localIP := detectLocalIP(cfg.Server.Grpc)
		_, wsPort, _ := net.SplitHostPort(cfg.WS.Listen)
		if localIP != "" && wsPort != "" {
			rt.setWSAddr(localIP + ":" + wsPort)
		}
		// 进程启动用本地 yaml 起首版 ws server；后续以 server 下发为准。
		// 本地 yaml 不含 ws_use_ssl/cert/key（agent 端结构体里没有），首版固定为非 SSL，
		// 由首次心跳响应里的 agent_config 决定是否切到 wss。
		wsMgr.EnsureInitial(cfg.WS.Listen, cfg.WS.Token, cfg.WS.MaxSessions, false, "", "")
		log.Info("websocket enabled", zap.String("ws_addr", rt.WSAddr()))
	}

	initEnvCmds := registerWithRetry(ctx, cli, cfg, state, log)
	// 把注册返回的 nodeID 同步到 runtimeState；后续 OSS 上传 object key 用得上。
	rt.setNodeID(state.NodeID)
	// 把注册时 server 已下发的 env_check_cmds 作为基线写入缓存，
	// 避免首次心跳响应再次触发"重复重检"——只有真正发生变化时才会重跑。
	if len(initEnvCmds) > 0 {
		rt.setEnvCheckCmds(initEnvCmds)
	}
	go heartbeatLoop(ctx, cli, cfg, state, mgr, wsMgr, rt, log)
	// PR-Subscribe：建立 server-streaming 长连接，接收 server 主动下发的
	// type=config / type=task 两类消息（替换原 HeartbeatResp 同步下发路径）。
	go subscribeLoop(ctx, cli, cfg, state, mgr, wsMgr, rt, log)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Info("agent shutting down ...")
}

func registerWithRetry(ctx context.Context, cli *client.HTTPClient, cfg *config.Config, state *storage.State, log *zap.Logger) []string {
	for {
		snap := collector.Collect(cfg.Agent.FakeIP, cfg.Agent.FakeHostname)
		labelsJSON := ""
		if len(cfg.Agent.Labels) > 0 {
			b, _ := json.Marshal(cfg.Agent.Labels)
			labelsJSON = string(b)
		}
		resp, err := cli.Register(ctx, &client.RegisterReq{
			NodeId:   state.NodeID,
			Ip:       snap.IP,
			Hostname: snap.Hostname,
			Labels:   labelsJSON,
		})
		if err != nil {
			log.Warn("register failed, will retry", zap.Error(err))
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Duration(cfg.Agent.RegisterRetryInterval) * time.Second):
				continue
			}
		}
		log.Info("registered",
			zap.String("node_id", resp.NodeId),
			zap.Bool("is_new", resp.IsNew),
			zap.Int32("status", resp.Status),
		)
		state.NodeID = resp.NodeId
		if err := storage.Save(cfg.Agent.StateFile, state); err != nil {
			log.Warn("save state failed", zap.Error(err))
		}

		if len(resp.EnvCheckCmds) > 0 && resp.IsNew {
			missing := executor.RunEnvChecks(resp.EnvCheckCmds)
			if err := cli.FinishEnvCheck(ctx, &client.EnvCheckReq{
				NodeId: state.NodeID, Missing: missing,
			}); err != nil {
				log.Warn("env check report failed", zap.Error(err))
			} else {
				log.Info("env check reported", zap.Strings("missing", missing))
			}
		}
		// 把 server 下发的 env_check_cmds 透传给调用方做缓存基线，
		// 心跳循环以此为参考决定是否在 cmds 变化时重跑环境检查。
		return resp.EnvCheckCmds
	}
}

func heartbeatLoop(ctx context.Context, cli *client.HTTPClient, cfg *config.Config, state *storage.State, mgr *executor.Manager, wsMgr *ws.Manager, rt *runtimeState, log *zap.Logger) {
	interval := cfg.Agent.ReportInterval
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(interval) * time.Second):
		}
		hbCtx, hcancel := context.WithTimeout(ctx, 5*time.Second)
		// 组装运行中任务列表（task_id / name / pid / run_id / started_at）
		runningSnap := mgr.Snapshot()
		runningOut := make([]*client.RunningTask, 0, len(runningSnap))
		// 同时收集所有"agent 启动的"进程 PID，传给 collector，
		// 用于核算 Agent 自启动程序整体 CPU 占用率。
		agentPIDs := make([]int32, 0, len(runningSnap))
		for _, ri := range runningSnap {
			rti := &client.RunningTask{
				TaskId: ri.TaskID,
				Name:   ri.Name,
				Pid:    ri.PID,
				RunId:  ri.RunID,
			}
			if !ri.StartedAt.IsZero() {
				rti.StartedAt = ri.StartedAt.Unix()
			}
			runningOut = append(runningOut, rti)
			if ri.PID > 0 {
				agentPIDs = append(agentPIDs, ri.PID)
			}
		}
		// 采集细分 CPU 指标（含 agent 自启动进程占用率 + 单核>10% 进程列表）
		snap := collector.CollectWithOption(collector.CollectOption{
			FakeIP:       cfg.Agent.FakeIP,
			FakeHostname: cfg.Agent.FakeHostname,
			AgentPIDs:    agentPIDs,
		})
		// 把 collector.TopProcess 转换成 client.TopProcess（避免 client 反向依赖 collector）
		topOut := make([]*client.TopProcess, 0, len(snap.TopProcesses))
		for _, tp := range snap.TopProcesses {
			topOut = append(topOut, &client.TopProcess{
				Pid:     tp.PID,
				Cmd:     tp.Cmd,
				Cpu:     tp.CPU,
				User:    tp.User,
				MemPct:  tp.MemPct,
				TimeSec: tp.TimeSec,
				State:   tp.State,
				VirtKb:  tp.VirtKB,
				ResKb:   tp.ResKB,
				ShrKb:   tp.ShrKB,
				Command: tp.Command,
			})
		}
		// 组装新版嵌套心跳协议：
		//   cpu/mem/disk 三个子对象 + top_processes 嵌套 { top_used_min_pct, process_list }
		resp, err := cli.Heartbeat(hbCtx, &client.HeartbeatReq{
			NodeId: state.NodeID, Ip: snap.IP,
			Cpu: &client.CPUInfo{
				Total:     snap.CPUTotal,
				UsedPct:   snap.CPUUsedPct,
				IdlePct:   snap.CPUIdlePct,
				SystemPct: snap.CPUSystemPct,
				IoWaitPct: snap.CPUIoWaitPct,
				AgentPct:  snap.CPUAgentPct,
				TopProcesses: &client.TopProcessesGroup{
					TopUsedMinPct: snap.TopCPUMinPct,
					ProcessList:   topOut,
				},
			},
			Mem: &client.MemInfo{
				Total:   snap.MemTotalGB,
				Used:    snap.MemUsedGB,
				UsedPct: snap.MemUsedPct,
			},
			Disk: &client.DiskInfo{
				Total:   snap.DiskTotalGB,
				Used:    snap.DiskUsedGB,
				Avail:   snap.DiskAvailGB,
				UsedPct: snap.DiskUsedPct,
			},
			RunningTasks: int32(mgr.Count()),
			Running:      runningOut,
			WsAddr:       rt.WSAddr(),
		})
		hcancel()
		if err != nil {
			log.Warn("heartbeat failed", zap.Error(err))
			registerWithRetry(ctx, cli, cfg, state, log)
			continue
		}
		if resp.Interval > 0 {
			interval = int(resp.Interval)
		}

		// PR-Subscribe：HeartbeatResp 不再回带 agent_config / tasks。
		// 配置热更新与任务派发改由 subscribeLoop 处理（Subscribe 流式接口）。

		log.Debug("heartbeat ok",
			zap.Int32("cpu_used", snap.CPUUsed),
			zap.Int("interval", interval),
			zap.Int("running", mgr.Count()),
		)
	}
}

// subscribeLoop 与 server 之间维护一条 server-streaming 长连接（AgentService.Subscribe），
// 负责接收 server 主动下发的 PushMessage：
//   - type=config → 触发 ws.Manager.ApplyConfig + runtimeState 字段刷新（含 OSS / env_check_cmds）
//   - type=task   → 走 runDispatched 启动子进程
//
// 重连策略：
//   - 任意 EOF / 网络错误后等待退避（1s → 2s → 5s → 10s 上限），保持简单
//     而不引入 jitter（生产部署中流断开几乎只发生在 server 重启 / 网络抖动）。
//   - ctx 取消（main 退出）时立即返回。
//
// 与 heartbeatLoop 的关系：两个 goroutine 互相独立；Heartbeat 只续约 last_heartbeat_at + 上报指标，
// 节点真正"上线"由 server 端在收到 Subscribe 握手时通过 NodeUsecase.MarkOnline 推进。
// 因此 agent 启动后必须立即建立 subscribe，否则节点会停留在 pending/disabled。
func subscribeLoop(
	ctx context.Context,
	cli *client.HTTPClient,
	cfg *config.Config,
	state *storage.State,
	mgr *executor.Manager,
	wsMgr *ws.Manager,
	rt *runtimeState,
	log *zap.Logger,
) {
	localIP := detectLocalIP(cfg.Server.Grpc)
	backoff := time.Second
	const maxBackoff = 10 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		nodeID := state.NodeID
		if nodeID == "" {
			// 注册流程还没完成，等一拍再重试
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		stream, err := cli.Subscribe(ctx, nodeID)
		if err != nil {
			log.Warn("subscribe dial failed", zap.Error(err), zap.Duration("backoff", backoff))
			if waitOrCancel(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, maxBackoff)
			continue
		}
		log.Info("subscribe established", zap.String("node_id", nodeID))
		backoff = time.Second // 成功握手后重置退避
		// 内层 Recv 循环
		for {
			msg, err := stream.Recv()
			if err != nil {
				// EOF / cancel / RST 都走重连
				if ctx.Err() != nil {
					return
				}
				log.Warn("subscribe recv failed, will reconnect", zap.Error(err))
				break
			}
			if msg == nil {
				continue
			}
			switch msg.GetType() {
			case "config":
				if ac := msg.GetAgentConfig(); ac != nil {
					applyAgentConfig(ctx, cli, cfg, state, wsMgr, rt, ac, localIP, log)
				}
			case "task":
				if td := msg.GetTask(); td != nil {
					curLogDir := rt.LogDir()
					curMetaTpl := rt.TaskMetadataPathTemplate()
					go runDispatched(ctx, cli, mgr, td, curLogDir, cfg.Agent.TaskPIDDir, curMetaTpl, log)
				}
			case "task_control":
				if ctrl := msg.GetTaskControl(); ctrl != nil {
					applyTaskControl(mgr, ctrl, log)
				}
			default:
				log.Warn("subscribe unknown push type", zap.String("type", msg.GetType()))
			}
		}
	}
}

// 控制级别（与 secr/internal/biz/control_level.go 保持一致）。
const (
	controlLevelService = "service" // 默认：服务业务级，信号可被服务捕获
	controlLevelSystem  = "system"  // 系统进程级，内核强制生效
)

// applyTaskControl 执行 server 下发的挂起/恢复/终止指令。
//
// **级别决定信号**（这是本函数的全部策略，服务的行为不在这里决定）：
//
//	level=service（默认）  suspend→SIGTSTP  resume→SIGCONT  kill→SIGTERM
//	level=system          suspend→SIGSTOP  resume→SIGCONT  kill→SIGKILL
//
// 语义差异：
//   - service：SIGTSTP/SIGTERM 都可被服务捕获与忽略。agent 只把"业务意图"透传给服务，
//     服务可以落检查点后自行暂停、立刻退出、或干脆忽略——平台不替业务做决定；
//     作用域也只到任务主进程，子进程是否跟随由服务自己决定。
//   - system：SIGSTOP/SIGKILL 不可捕获，内核强制冻结/杀死；作用域是**整个进程组**，
//     用于进程已失控的兜底场景。
//
// 找不到运行中进程时只记 warn：可能是"指令到达时任务刚好结束"或"server 侧状态与
// 实际不一致"，agent 不擅自改任务状态——状态由 secr 侧的上报链路收敛。
func applyTaskControl(mgr *executor.Manager, ctrl *client.TaskControl, log *zap.Logger) {
	if mgr == nil || ctrl == nil {
		return
	}
	action := strings.ToLower(strings.TrimSpace(ctrl.GetAction()))
	level := strings.ToLower(strings.TrimSpace(ctrl.GetLevel()))
	if level != controlLevelSystem {
		// 空值/未知值一律按"服务业务级"处理：宁可优雅，也不要误用不可捕获信号。
		level = controlLevelService
	}
	systemLevel := level == controlLevelSystem

	var sig syscall.Signal
	switch action {
	case "suspend":
		if systemLevel {
			sig = syscall.SIGSTOP
		} else {
			sig = syscall.SIGTSTP
		}
	case "resume":
		// SIGCONT 对"内核冻结"与"服务自行暂停"都适用，两级一致。
		sig = syscall.SIGCONT
	case "kill":
		if systemLevel {
			sig = syscall.SIGKILL
		} else {
			sig = syscall.SIGTERM
		}
	default:
		log.Warn("task_control: unknown action",
			zap.String("task_id", ctrl.GetTaskId()), zap.String("action", action))
		return
	}
	pid, ok := mgr.Signal(ctrl.GetTaskId(), sig, systemLevel)
	if !ok {
		log.Warn("task_control: process not found",
			zap.String("task_id", ctrl.GetTaskId()),
			zap.String("action", action),
			zap.String("level", level),
			zap.Int32("pid", pid),
			zap.String("reason", ctrl.GetReason()))
		return
	}
	log.Info("task_control applied",
		zap.String("task_id", ctrl.GetTaskId()),
		zap.String("action", action),
		zap.String("level", level),
		zap.String("signal", sig.String()),
		zap.Int("signal_num", int(sig)),
		zap.Int32("pid", pid),
		zap.Int64("run_id", ctrl.GetRunId()),
		zap.String("reason", ctrl.GetReason()))
}

// applyAgentConfig 把 server 下发的 AgentRuntimeConfig 应用到本地 runtimeState 与 ws.Manager。
//
// 字段语义（与原 heartbeatLoop 处理一致）：
//   - LogDir：仅影响新派发任务（已在跑的不动）
//   - WSPort/WSSessionSecret/WSUseSSL/WSCertPEM/WSKeyPEM/MaxWSPerNode：交给 wsMgr 比对差异，
//     有任何变化则关闭旧 ws server 起新实例；端口 0 表示禁用
//   - OSS*：刷新到 runtimeState，被 WS 指令 log_upload 实时读取
//   - EnvCheckCmds：缓存最新版本；与上次相比有差异时，异步重跑环境检查并上报缺失项
func applyAgentConfig(
	ctx context.Context,
	cli *client.HTTPClient,
	cfg *config.Config,
	state *storage.State,
	wsMgr *ws.Manager,
	rt *runtimeState,
	ac *client.AgentRuntimeConfig,
	localIP string,
	log *zap.Logger,
) {
	if ac == nil {
		return
	}
	if ac.LogDir != "" {
		rt.setLogDir(ac.LogDir)
	}
	rt.setOSSFromConfig(ac)
	rt.setTaskMetadataPathTemplate(ac.TaskMetadataPathTemplate)
	if changed := rt.setEnvCheckCmds(ac.EnvCheckCmds); changed && len(ac.EnvCheckCmds) > 0 {
		cmds := append([]string(nil), ac.EnvCheckCmds...)
		nodeID := state.NodeID
		go func() {
			missing := executor.RunEnvChecks(cmds)
			ecCtx, ecCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer ecCancel()
			if err := cli.FinishEnvCheck(ecCtx, &client.EnvCheckReq{
				NodeId: nodeID, Missing: missing,
			}); err != nil {
				log.Warn("env check re-report failed", zap.Error(err))
			} else {
				log.Info("env check re-reported on cmds change",
					zap.Strings("missing", missing),
					zap.Int("cmds", len(cmds)),
				)
			}
		}()
	}
	if wsMgr != nil {
		// server 全局配置 agent_ws_port == 0 的语义是"沿用 agent.yaml"——
		// 此时绝对不能调用 ApplyConfig("")，那会立刻关闭 EnsureInitial 起的 ws server。
		// 仅在 ac.WsPort > 0 时才用下发值覆盖本地 yaml 起的 ws。
		if ac.WsPort > 0 {
			newAddr := fmt.Sprintf("0.0.0.0:%d", ac.WsPort)
			var maxS int
			if ac.MaxWsPerNode > 0 {
				maxS = int(ac.MaxWsPerNode)
			} else if cfg != nil {
				maxS = cfg.WS.MaxSessions
			}
			wsMgr.ApplyConfig(newAddr, ac.WsSessionSecret, maxS, ac.WsUseSsl, ac.WsCertPem, ac.WsKeyPem)
		}
		if port := wsMgr.CurrentPort(); port != "" && localIP != "" {
			rt.setWSAddr(localIP + ":" + port)
		} else {
			rt.setWSAddr("")
		}
	}
	_ = ctx
}

// waitOrCancel 等待 d 时间或 ctx 取消；返回 true 表示 ctx 已取消（调用方应退出）。
func waitOrCancel(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return true
	case <-time.After(d):
		return false
	}
}

// nextBackoff 简单指数退避：1s → 2s → 4s → 8s → 上限。
func nextBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		return max
	}
	return next
}

func runDispatched(parent context.Context, cli *client.HTTPClient, mgr *executor.Manager, td *client.TaskDispatch, logDir string, pidDir string, metadataPathTpl string, log *zap.Logger) {
	if mgr.Has(td.TaskId) {
		return // 重复下发保护
	}
	taskCtx, done := mgr.BeginWithInfo(parent, executor.RunningInfo{
		TaskID: td.TaskId,
		Name:   td.Name,
		RunID:  td.RunId,
	})
	defer done()

	log.Info("task start",
		zap.String("task_id", td.TaskId),
		zap.String("name", td.Name),
		zap.Int64("run_id", td.RunId),
		zap.Int32("timeout", td.TimeoutSec),
	)
	res := executor.Run(taskCtx, &executor.TaskSpec{
		TaskID:     td.TaskId,
		RunID:      td.RunId,
		Cmd:        td.Cmd,
		CPULimit:   td.CpuLimit,
		MemLimitMB: td.MemLimitMb,
		TimeoutSec: td.TimeoutSec,
		Metadata:   td.Metadata,
		LogDir:     logDir,
		PIDDir:     pidDir,
		OnStarted: func(pid int32) {
			mgr.SetPID(td.TaskId, pid)
			log.Info("task pid", zap.String("task_id", td.TaskId), zap.Int32("pid", pid))
		},
	})
	log.Info("task finish",
		zap.String("task_id", td.TaskId),
		zap.String("state", res.State),
		zap.Int32("exit", res.ExitCode),
	)

	// 单任务 metadata 浅合并：在终态上报前，按 server 下发的路径模板读取本地文件，
	// 与任务原 metadata（td.Metadata）做 top-level 浅合并（文件覆盖原值），
	// 结果写入 report.Metadata 由 server 直接落库（server 端不做大小校验、不再二次合并）。
	mergedMeta := mergeTaskMetadata(td.Metadata, strconv.FormatInt(td.NamespaceId, 10), td.TaskId, metadataPathTpl, log)

	// 上报（重试 3 次）
	report := &client.TaskReportReq{
		TaskId:     td.TaskId,
		RunId:      td.RunId,
		State:      res.State,
		ExitCode:   res.ExitCode,
		StdoutTail: res.StdoutTail,
		StderrTail: res.StderrTail,
		StdoutPath: res.StdoutPath,
		StderrPath: res.StderrPath,
		StartedAt:  res.StartedAt.Unix(),
		FinishedAt: res.FinishedAt.Unix(),
		Metadata:   mergedMeta,
	}
	for i := 0; i < 3; i++ {
		rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := cli.ReportTask(rctx, report)
		rcancel()
		if err == nil {
			return
		}
		log.Warn("report task failed, retry", zap.Error(err), zap.Int("attempt", i+1))
		time.Sleep(time.Duration(1<<i) * time.Second)
	}
}

// defaultTaskMetadataPathTemplate 是 agent 端兜底常量；与 server 端
// agent.DefaultTaskMetadataPathTemplate 保持一致。
// 仅在 server 下发模板为空（极端情况下：seed 行被改空、或老版本 server 未回带字段）时使用。
const defaultTaskMetadataPathTemplate = "/data/secr/task/metadata/{namespace_id}/{task_id}/metadata.json"

// mergeTaskMetadata 在任务终态上报前，将本地单任务 metadata 文件浅合并到原 metadata。
//
// 行为约束：
//   - origMeta 为空时，以 "{}" 作为基准；非空但非合法 JSON object 时，保留原字符串不动并直接返回。
//   - 路径模板支持 {namespace_id} / {task_id} 占位符；模板为空时走 defaultTaskMetadataPathTemplate。
//   - 文件不存在 / 内容为空 / 非合法 JSON object → 返回原 metadata（不视为错误，仅 debug 日志）。
//   - 浅合并：文件中的 top-level key 覆盖原 metadata 中同名 key；不递归。
//   - 不做大小校验——原始 metadata 大小校验已在 server 创建/更新链路完成，agent 不重复约束。
func mergeTaskMetadata(origMeta string, namespaceID, taskID, pathTpl string, log *zap.Logger) string {
	tpl := strings.TrimSpace(pathTpl)
	if tpl == "" {
		tpl = defaultTaskMetadataPathTemplate
	}
	path := strings.ReplaceAll(tpl, "{namespace_id}", namespaceID)
	path = strings.ReplaceAll(path, "{task_id}", taskID)

	// 原 metadata 必须是合法 JSON object 才能合并；否则保留原字符串不动。
	base := map[string]any{}
	if s := strings.TrimSpace(origMeta); s != "" {
		if err := json.Unmarshal([]byte(s), &base); err != nil {
			log.Debug("task metadata merge skipped: orig not json object",
				zap.String("task_id", taskID), zap.Error(err))
			return origMeta
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		// ENOENT 或权限不足等：跳过合并，返回原 metadata。
		log.Debug("task metadata file not readable",
			zap.String("path", path), zap.String("task_id", taskID), zap.Error(err))
		return origMeta
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return origMeta
	}
	var fileObj map[string]any
	if err := json.Unmarshal(raw, &fileObj); err != nil {
		log.Warn("task metadata file invalid json object, skip merge",
			zap.String("path", path), zap.String("task_id", taskID), zap.Error(err))
		return origMeta
	}
	for k, v := range fileObj {
		base[k] = v
	}
	out, err := json.Marshal(base)
	if err != nil {
		log.Warn("task metadata merged marshal failed",
			zap.String("task_id", taskID), zap.Error(err))
		return origMeta
	}
	return string(out)
}

// detectLocalIP 通过向 server 端口 dial 一次 UDP，借由内核选路结果获取本机出口 IP。
//
// 入参 serverGRPCAddr 为 grpc 客户端的 target，形如 "127.0.0.1:9090"，
// 不应再带 http/https scheme（自 gRPC 化后 base_url 已下线）。
// 若入参不含端口（兼容极端误配置），用 :9090 兜底。
func detectLocalIP(serverGRPCAddr string) string {
	host := strings.TrimSpace(serverGRPCAddr)
	// 兜底：意外没带端口时拼一个，避免 net.DialTimeout 报 "missing port"
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = host + ":9090"
	}
	conn, err := net.DialTimeout("udp4", host, 2*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr := conn.LocalAddr().(*net.UDPAddr)
	parsedIP := addr.IP
	// link-local 地址回退到 127.0.0.1
	if parsedIP.IsLinkLocalUnicast() || parsedIP.IsLinkLocalMulticast() {
		return "127.0.0.1"
	}
	// 如果 Server 在本机，也用 127.0.0.1
	serverHost, _, _ := net.SplitHostPort(host)
	if serverHost == "127.0.0.1" || serverHost == "localhost" {
		return "127.0.0.1"
	}
	return parsedIP.String()
}

// unused import guard
var _ = fmt.Sprintf

// runtimeState 集中持有可被 server 心跳响应热更新的 agent 运行时状态。
//
// 字段语义：
//   - logDir：派发任务的日志根目录；server 改 "全局配置 → Agent 配置" 中 LogDir 后，
//     新派发任务立即落到新目录；已在跑的任务保留原目录。
//   - wsAddr：上报给 server 的本机 WS 地址（IP:port）；端口随 ws.Manager 重启而变。
//   - oss：对象存储连接配置；WS 指令 log_upload 始终读取此处最新值。
//   - envCheckCmds：环境检查命令；目前仅注册阶段使用，缓存供后续可能的重检。
//   - nodeID：注册返回的节点 ID；嵌入到 OSS object key 中区分多节点。
//
// 并发：所有读写都走 mu，避免 heartbeatLoop 与上传/任务派发路径竞争。
type runtimeState struct {
	mu           sync.RWMutex
	logDir       string
	wsAddr       string
	oss          ws.OSSSnapshot
	envCheckCmds []string
	nodeID       string
	// taskMetadataPathTpl 由 server 下发，用于在任务终态上报前定位\"单任务 metadata 文件\"。
	// 占位符：{namespace_id} / {task_id}。空值时 runDispatched 走兜底常量
	// /data/secr/task/metadata/{namespace_id}/{task_id}/metadata.json。
	taskMetadataPathTpl string
}

func (r *runtimeState) LogDir() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.logDir
}

func (r *runtimeState) setLogDir(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logDir = s
}

func (r *runtimeState) WSAddr() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.wsAddr
}

func (r *runtimeState) setWSAddr(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wsAddr = s
}

func (r *runtimeState) setNodeID(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nodeID = id
}

// setEnvCheckCmds 缓存最新一份 env_check_cmds，并返回是否相对上一次发生变化。
// 调用方据此触发"环境重检 + 缺失项上报"，确保运维改 env_check_cmds 后 agent 端立即重跑。
func (r *runtimeState) setEnvCheckCmds(cmds []string) (changed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !stringSliceEqual(r.envCheckCmds, cmds) {
		changed = true
	}
	if len(cmds) == 0 {
		r.envCheckCmds = nil
		return
	}
	cp := make([]string, len(cmds))
	copy(cp, cmds)
	r.envCheckCmds = cp
	return
}

// EnvCheckCmds 返回当前缓存命令清单的拷贝。
func (r *runtimeState) EnvCheckCmds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.envCheckCmds) == 0 {
		return nil
	}
	cp := make([]string, len(r.envCheckCmds))
	copy(cp, r.envCheckCmds)
	return cp
}

// TaskMetadataPathTemplate 返回 server 下发的单任务 metadata 文件路径模板（可能为空）。
func (r *runtimeState) TaskMetadataPathTemplate() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.taskMetadataPathTpl
}

// setTaskMetadataPathTemplate 由 applyAgentConfig 在每次 server 下发后调用。
func (r *runtimeState) setTaskMetadataPathTemplate(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.taskMetadataPathTpl = s
}

// stringSliceEqual 顺序敏感地比较两份命令清单。
// 控制台编辑场景下命令本身就以"行序"存储，所以无需先做集合化。
func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// setOSSFromConfig 从心跳响应中的 AgentRuntimeConfig 刷新 OSS 配置。
func (r *runtimeState) setOSSFromConfig(ac *client.AgentRuntimeConfig) {
	if ac == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.oss = ws.OSSSnapshot{
		Enabled:   ac.OssEnabled,
		Provider:  ac.OssProvider,
		Endpoint:  ac.OssEndpoint,
		Region:    ac.OssRegion,
		Bucket:    ac.OssBucket,
		AccessKey: ac.OssAccessKey,
		SecretKey: ac.OssSecretKey,
		Prefix:    ac.OssPrefix,
		UseSSL:    ac.OssUseSsl,
		NodeID:    r.nodeID,
	}
}

// setOSSFromYAML 进程启动时从本地 yaml 兜底初始化 OSS 配置；
// 之后心跳一旦带回 agent_config.oss_*，会被覆盖为 server 下发版本。
func (r *runtimeState) setOSSFromYAML(o config.OSSConf, nodeID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nodeID = nodeID
	r.oss = ws.OSSSnapshot{
		Enabled:   o.Enabled,
		Provider:  o.Provider,
		Endpoint:  o.Endpoint,
		Region:    o.Region,
		Bucket:    o.Bucket,
		AccessKey: o.AccessKey,
		SecretKey: o.SecretKey,
		Prefix:    o.Prefix,
		UseSSL:    o.UseSSL,
		NodeID:    nodeID,
	}
}

// OSSSnapshot 实现 ws.OSSConfigProvider 接口；每次调用都返回当前最新值的拷贝
// （NodeID 兜底从 r.nodeID 取，避免 oss 字段刷新得早于 nodeID 注册返回时为空）。
func (r *runtimeState) OSSSnapshot() ws.OSSSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	snap := r.oss
	if snap.NodeID == "" {
		snap.NodeID = r.nodeID
	}
	return snap
}
