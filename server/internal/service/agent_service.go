package service

import (
	"context"

	agentpb "github.com/secr/server/api/gen/agent/v1"
	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// =============================================================================
// 通信契约 DTO 全部来自 github.com/secr/server/api/gen/agent/v1（agentpb，由 proto
// 生成）。为避免大范围调用方改动，这里以 type alias 把 agentpb 类型转发到 service 包；
// 字段定义请改 server/api/agent/v1/agent.proto 后重新 protoc。
// =============================================================================

// AgentRegisterReq / AgentRegisterResp 注册接口 DTO（HTTP 路径 /agent/v1/register）
type (
	AgentRegisterReq  = agentpb.RegisterReq
	AgentRegisterResp = agentpb.RegisterResp
)

// EnvCheckReq 环境检查上报（HTTP 路径 /agent/v1/env_check）
type EnvCheckReq = agentpb.EnvCheckReq

// AgentRuntimeConfig 心跳响应回带的"运行时配置"快照。
//
// 核心目的：让"全局配置 → Agent 配置"页签下保存的字段可在不重启 agent 的前提下
// 由 agent 端按字段差异决定是否触发 ws 重启 / 仅热更新（log_dir / report_interval 等）。
//
// 仅承载需要下发的字段；agent 私有字段（state_file / fake_ip 等）不在此范围。
type AgentRuntimeConfig = agentpb.AgentRuntimeConfig

// 心跳协议 DTO（嵌套结构）。
type (
	HeartbeatReq               = agentpb.HeartbeatReq
	HeartbeatResp              = agentpb.HeartbeatResp
	HeartbeatCPUInfo           = agentpb.CPUInfo
	HeartbeatMemInfo           = agentpb.MemInfo
	HeartbeatDiskInfo          = agentpb.DiskInfo
	HeartbeatTopProcess        = agentpb.TopProcess
	HeartbeatTopProcessesGroup = agentpb.TopProcessesGroup
)

// AgentService Agent 端面向接口（HTTP/JSON）：注册 + 上报环境检查 + 心跳
type AgentService struct {
	uc       *biz.NodeUsecase
	taskUC   *biz.TaskUsecase
	fetchLim int
	running  *RunningRegistry

	// cfg 实时全局配置取值器；nil 时心跳响应仅返回 defaultInterval（兼容历史装配）。
	cfg biz.ConfigProvider
}

// NewAgentService 构造。cfg 为 nil 时退化为旧行为（不下发 agent_config 全量）。
func NewAgentService(uc *biz.NodeUsecase, taskUC *biz.TaskUsecase, cfg biz.ConfigProvider) *AgentService {
	return &AgentService{uc: uc, taskUC: taskUC, fetchLim: 8, running: NewRunningRegistry(), cfg: cfg}
}

// RunningRegistry 暴露进程内运行中任务缓存（HTTPServer 用其读取）
func (s *AgentService) RunningRegistry() *RunningRegistry { return s.running }

// Register 处理注册
func (s *AgentService) Register(ctx context.Context, req *AgentRegisterReq) (*AgentRegisterResp, error) {
	r, err := s.uc.Register(ctx, &biz.RegisterRequest{
		NodeID: req.GetNodeId(), IP: req.GetIp(), Hostname: req.GetHostname(), Labels: req.GetLabels(),
	})
	if err != nil {
		return nil, err
	}
	return &AgentRegisterResp{
		NodeId:       r.Node.NodeID,
		Status:       r.Node.Status,
		IsNew:        r.IsNew,
		EnvCheckCmds: r.EnvCheckCmds,
	}, nil
}

func (s *AgentService) FinishEnvCheck(ctx context.Context, req *EnvCheckReq) error {
	return s.uc.FinishEnvCheck(ctx, req.GetNodeId(), req.GetMissing())
}

func (s *AgentService) Heartbeat(ctx context.Context, req *HeartbeatReq, defaultInterval int) (*HeartbeatResp, error) {
	// service 层只做"传输 DTO → biz 结构"的字段平移；GB→字节换算和 TopProcesses
	// JSON 序列化都已下沉到 biz.Heartbeat，保持 service 纯传输适配层定位。
	//
	// agentpb 嵌套字段是指针（CPU/Mem/Disk 来自 proto message），全部用 GetXxx()
	// getter 统一处理 nil（agent 永远会带，但 grpc/http 边界仍按防御性编码处理）。
	cpu := req.GetCpu()
	tp := cpu.GetTopProcesses()
	bizReq := &biz.HeartbeatRequest{
		NodeID: req.GetNodeId(),
		IP:     req.GetIp(),
		CPU: biz.CPUInfo{
			Total:     cpu.GetTotal(),
			UsedPct:   cpu.GetUsedPct(),
			IdlePct:   cpu.GetIdlePct(),
			SystemPct: cpu.GetSystemPct(),
			IoWaitPct: cpu.GetIoWaitPct(),
			AgentPct:  cpu.GetAgentPct(),
			TopProcesses: biz.TopProcessesGroup{
				TopUsedMinPct: tp.GetTopUsedMinPct(),
				ProcessList:   convertTopProcesses(tp.GetProcessList()),
			},
		},
		Mem: biz.MemInfo{
			Total:   req.GetMem().GetTotal(),
			Used:    req.GetMem().GetUsed(),
			UsedPct: req.GetMem().GetUsedPct(),
		},
		Disk: biz.DiskInfo{
			Total:   req.GetDisk().GetTotal(),
			Used:    req.GetDisk().GetUsed(),
			Avail:   req.GetDisk().GetAvail(),
			UsedPct: req.GetDisk().GetUsedPct(),
		},
		RunningTasks: req.GetRunningTasks(),
		Running:      convertRunningTasks(req.GetRunning()),
		WSAddr:       req.GetWsAddr(),
	}
	if err := s.uc.Heartbeat(ctx, bizReq); err != nil {
		return nil, err
	}
	// 刷新运行中任务缓存（即使为空也覆盖，表示"心跳到了，但无任务在跑"）
	if s.running != nil && req.GetNodeId() != "" {
		s.running.Update(req.GetNodeId(), req.GetRunning())
	}
	if defaultInterval <= 0 {
		defaultInterval = 10
	}
	resp := &HeartbeatResp{Interval: int32(defaultInterval)}

	// 实时拉最新 GlobalConfig，仅用 ReportInterval 覆盖兜底值。
	// 注意（PR-Subscribe）：HeartbeatResp 已不再回带 agent_config / tasks；
	// 这两路下发改由 AgentService.Subscribe（server-streaming）承担。
	if s.cfg != nil {
		if snap, e := s.cfg.AgentRuntimeSnapshot(ctx); e == nil && snap != nil {
			if snap.ReportInterval > 0 {
				resp.Interval = snap.ReportInterval
			}
		}
	}
	return resp, nil
}

// AgentConfigSnapshot 返回当前下发给 agent 的运行时配置 protobuf 快照，
// 用于 Subscribe 流建立时立即推送一次首发配置。
//
// 实现接口 agentsrv.ConfigSnapshotProvider：
//   - cfg 为 nil 或读 DB 失败 → 返回 nil（hub 跳过首发，agent 继续运行）
func (s *AgentService) AgentConfigSnapshot(ctx context.Context) *agentpb.AgentRuntimeConfig {
	if s == nil || s.cfg == nil {
		return nil
	}
	snap, err := s.cfg.AgentRuntimeSnapshot(ctx)
	if err != nil || snap == nil {
		return nil
	}
	return agentRuntimeFromSnapshot(snap)
}

// FetchPendingTasksForNode 兜底/调度时使用的"已 scheduled 任务推 push"批量入口。
//
// 当某次任务派发完成后，service 层会调用本方法把刚 schedule 的任务转成
// agentpb.TaskDispatch 并通过 Hub.PushTask 投递给 agent。
//
// 注意（D3 决策 = A）：本方法仍走 FetchPendingForNode → CAS scheduled→running
// 路径，与 agent 端 mgr.Has() 形成"双重重复下发保护"。
func (s *AgentService) FetchPendingTasksForNode(ctx context.Context, nodeID string, limit int) []*agentpb.TaskDispatch {
	if s == nil || s.taskUC == nil || nodeID == "" {
		return nil
	}
	if limit <= 0 {
		limit = s.fetchLim
	}
	pending, err := s.taskUC.FetchPendingForNode(ctx, nodeID, limit)
	if err != nil || len(pending) == 0 {
		return nil
	}
	out := make([]*agentpb.TaskDispatch, 0, len(pending))
	for _, p := range pending {
		out = append(out, &agentpb.TaskDispatch{
			TaskId:      p.Task.TaskID,
			Name:        p.Task.Name,
			RunId:       p.RunID,
			Cmd:         p.Task.Cmd,
			CpuLimit:    p.Task.CPULimit,
			MemLimitMb:  p.Task.MemLimitMB,
			TimeoutSec:  p.Task.TimeoutSec,
			Metadata:    p.Task.Metadata,
			NamespaceId: p.Task.NamespaceID,
		})
	}
	return out
}

// convertTopProcesses agentpb.TopProcess（指针切片）→ biz.TopProcess（值切片）。
// agent 端 biz 内部继续沿用历史命名（PID/CPU/VirtKB/...），只在 service 边界做一次平移。
func convertTopProcesses(in []*agentpb.TopProcess) []biz.TopProcess {
	if len(in) == 0 {
		return nil
	}
	out := make([]biz.TopProcess, 0, len(in))
	for _, p := range in {
		if p == nil {
			continue
		}
		out = append(out, biz.TopProcess{
			PID:     p.GetPid(),
			Cmd:     p.GetCmd(),
			CPU:     p.GetCpu(),
			User:    p.GetUser(),
			MemPct:  p.GetMemPct(),
			TimeSec: p.GetTimeSec(),
			State:   p.GetState(),
			VirtKB:  p.GetVirtKb(),
			ResKB:   p.GetResKb(),
			ShrKB:   p.GetShrKb(),
			Command: p.GetCommand(),
		})
	}
	return out
}

// convertRunningTasks agentpb.RunningTask（指针切片）→ biz.RunningTask（值切片）
func convertRunningTasks(in []*agentpb.RunningTask) []biz.RunningTask {
	if len(in) == 0 {
		return nil
	}
	out := make([]biz.RunningTask, 0, len(in))
	for _, r := range in {
		if r == nil {
			continue
		}
		out = append(out, biz.RunningTask{
			TaskID:    r.GetTaskId(),
			Name:      r.GetName(),
			PID:       r.GetPid(),
			RunID:     r.GetRunId(),
			StartedAt: r.GetStartedAt(),
		})
	}
	return out
}

// agentRuntimeFromSnapshot 把 biz 中立的 AgentRuntimeSnapshot DTO 转换为 protobuf
// 下行 DTO（agentpb.AgentRuntimeConfig）。biz 不依赖 agentpb，故所有 wire 适配在
// service 边界一次性完成；字段集合与 server/api/agent/v1/agent.proto 对齐。
func agentRuntimeFromSnapshot(s *biz.AgentRuntimeSnapshot) *agentpb.AgentRuntimeConfig {
	if s == nil {
		return nil
	}
	return &agentpb.AgentRuntimeConfig{
		ReportInterval:  s.ReportInterval,
		LogDir:          s.LogDir,
		MaxWsPerNode:    s.MaxWsPerNode,
		WsPort:          s.WsPort,
		WsSessionSecret: s.WsSessionSecret,
		WsUseSsl:        s.WsUseSsl,
		WsCertPem:       s.WsCertPem,
		WsKeyPem:        s.WsKeyPem,
		OssEnabled:      s.OssEnabled,
		OssProvider:     s.OssProvider,
		OssEndpoint:     s.OssEndpoint,
		OssRegion:       s.OssRegion,
		OssBucket:       s.OssBucket,
		OssAccessKey:    s.OssAccessKey,
		OssSecretKey:    s.OssSecretKey,
		OssPrefix:       s.OssPrefix,
		OssUseSsl:       s.OssUseSsl,
		EnvCheckCmds:    append([]string(nil), s.EnvCheckCmds...),

		TaskMetadataPathTemplate: s.TaskMetadataPathTemplate,
	}
}

var _ = data.Node{} // 防 import 优化（部分 IDE 误删）
