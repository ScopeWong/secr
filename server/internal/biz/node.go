package biz

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// 业务错误（保持 i18n key 风格，service 层翻译）
var (
	ErrNodeNotFound          = errors.New("node.not_found")
	ErrNodeAlreadyDisabled   = errors.New("node.already_disabled")
	ErrNodeAlreadyEnabled    = errors.New("node.already_enabled")
	ErrNodeHasRunningTasks   = errors.New("node.has_running_tasks")
	ErrDisableReasonRequired = errors.New("node.disable_reason_required")
	ErrInvalidParam          = errors.New("common.invalid_param")
)

// RegisterRequest 节点注册参数
type RegisterRequest struct {
	NodeID   string // 可空：空则由 Server 生成
	IP       string
	Hostname string
	Labels   string // json
}

// RegisterResult 注册结果
type RegisterResult struct {
	Node       *data.Node
	IsNew      bool
	EnvCheckCmds []string
}

// HeartbeatRequest 心跳上报参数
//
// 协议契约：本结构与 agent/internal/client/client.go 中的 HeartbeatReq 严格保持一致
// （字段名、类型、json tag、嵌套形态完全对齐）；service 层只做透传转换，确保
// 跨进程协议、内部业务模型、agent 上行 DTO 三者同源。
//
// 协议要点：
//   - cpu / mem / disk 三个子对象分别承载维度细分指标；
//   - mem.total/used 与 disk.total/used/avail 单位统一为 GB（float64，两位小数），
//     biz.Heartbeat 内部按需换算成字节落 DB（保持 mem_total/mem_used/disk_total/
//     disk_used 列语义不变）；
//   - cpu.top_processes 是嵌套对象 { top_used_min_pct, process_list }，biz 层
//     marshal 成 JSON 字符串落 top_processes 列；
//   - running 字段承载运行中任务的实时元信息（service 层使用，biz 层透传）。
type HeartbeatRequest struct {
	NodeID string   `json:"node_id"`
	IP     string   `json:"ip"`
	CPU    CPUInfo  `json:"cpu"`
	Mem    MemInfo  `json:"mem"`
	Disk   DiskInfo `json:"disk"`

	RunningTasks int32         `json:"running_tasks"`
	Running      []RunningTask `json:"running,omitempty"` // 运行中任务的元信息（心跳实时上报）
	WSAddr       string        `json:"ws_addr,omitempty"` // WebSocket 地址（IP:Port）
}

// CPUInfo CPU 维度（百分比 0~100，两位小数）
type CPUInfo struct {
	Total        int32             `json:"total"`         // 总核心数
	UsedPct      float64           `json:"used_pct"`      // 总占用率
	IdlePct      float64           `json:"idle_pct"`      // 闲置率
	SystemPct    float64           `json:"system_pct"`    // 系统占用率
	IoWaitPct    float64           `json:"io_wait_pct"`   // I/O wait 占用率
	AgentPct     float64           `json:"agent_pct"`     // Agent 启动的进程合计占用率（已归一化到"占系统总核 %"维度）
	TopProcesses TopProcessesGroup `json:"top_processes"` // 高占用进程
}

// TopProcessesGroup 高占用进程分组：阈值 + 命中列表
type TopProcessesGroup struct {
	TopUsedMinPct float64      `json:"top_used_min_pct"`       // 入选阈值（百分比 0~100，默认 10）
	ProcessList   []TopProcess `json:"process_list,omitempty"` // 单核占用 ≥ 阈值的进程
}

// TopProcess 高占用进程项（与 agent.client.TopProcess 字段对齐）
//
// 扩展字段（与 top 命令展示对齐）：
//   MemPct  %MEM 物理内存使用百分比（0~100）
//   TimeSec TIME+ 进程使用的 CPU 时间总计（秒；前端按 hh:mm:ss 展示）
//   State   S 进程状态（D/R/S/T/Z 等单字母）
//   VirtKB  VIRT 虚拟内存（kb）
//   ResKB   RES  常驻物理内存（kb）
//   ShrKB   SHR  共享内存（kb，仅 Linux 非 0）
//   Command COMMAND 命令名（短名，不含参数）
type TopProcess struct {
	PID     int32   `json:"pid"`
	Cmd     string  `json:"cmd"`
	CPU     float64 `json:"cpu"`
	User    string  `json:"user,omitempty"`
	MemPct  float64 `json:"mem_pct,omitempty"`
	TimeSec float64 `json:"time_sec,omitempty"`
	State   string  `json:"state,omitempty"`
	VirtKB  uint64  `json:"virt_kb,omitempty"`
	ResKB   uint64  `json:"res_kb,omitempty"`
	ShrKB   uint64  `json:"shr_kb,omitempty"`
	Command string  `json:"command,omitempty"`
}

// MemInfo 内存维度（单位：GB，两位小数）
type MemInfo struct {
	Total   float64 `json:"total"`    // 总内存（GB）
	Used    float64 `json:"used"`     // 已用内存（GB）
	UsedPct float64 `json:"used_pct"` // 内存使用率（%）
}

// DiskInfo 磁盘维度（单位：GB，两位小数；取根分区）
type DiskInfo struct {
	Total   float64 `json:"total"`    // 总空间（GB）
	Used    float64 `json:"used"`     // 已用空间（GB）
	Avail   float64 `json:"avail"`    // 剩余空间（GB）
	UsedPct float64 `json:"used_pct"` // 使用率（%）
}

// RunningTask 心跳上报的运行中任务（与 agent.client.RunningTask 字段对齐）
type RunningTask struct {
	TaskID    string `json:"task_id"`
	Name      string `json:"name,omitempty"`
	PID       int32  `json:"pid,omitempty"`
	RunID     int64  `json:"run_id,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"` // unix 秒
}

// NodeUsecase 节点用例
type NodeUsecase struct {
	repo  *data.NodeRepo
	audit *audit.Recorder
	now   func() time.Time // 测试可注入

	// 通过构造参数显式注入；wire 自动绑定 *GlobalConfigUsecase / AlertUsecase.Trigger。
	// cfg 为 nil 时 envCheckCmds 退化到 defaultEnvCheckCmds；alertFn 为 nil 时跳过告警。
	cfg     ConfigProvider
	alertFn AlertTrigger
}

// NewNodeUsecase 构造。cfg / alertFn 可为 nil（测试场景）。
//   - cfg: 实时配置提供者（用于动态环境检查命令）
//   - alertFn: 告警触发器（节点 env 缺失 / 离线扫描时调用）
func NewNodeUsecase(repo *data.NodeRepo, ar *audit.Recorder,
	cfg ConfigProvider, alertFn AlertTrigger) *NodeUsecase {
	return &NodeUsecase{repo: repo, audit: ar, now: time.Now, cfg: cfg, alertFn: alertFn}
}

// envCheckCmds 返回当前 env_check 命令列表（优先 cfg，否则默认）
func (uc *NodeUsecase) envCheckCmds(ctx context.Context) []string {
	if uc.cfg != nil {
		if cmds := uc.cfg.EnvCheckCmds(ctx); len(cmds) > 0 {
			return cmds
		}
	}
	return defaultEnvCheckCmds()
}

// Register 注册（首次/再次幂等）
//
// 复用规则（修复同一 IP 多次启停产生多条 "僵尸" 节点记录的 Bug）：
//  1. 请求携带 node_id：按 node_id 精确查找；命中即复用，未命中则用该 node_id 新建。
//  2. 请求未携带 node_id（典型场景：Agent state_file 丢失/容器无持久卷）：
//     先按 IP 查找最近心跳的现有节点；命中则复用其 node_id，避免重复建表行；
//     未命中再生成新 UUID 创建。
//
// 复用时统一更新 IP/Hostname/Labels/LastHeartbeatAt，并在原状态为 offline 时自动恢复为 enabled。
func (uc *NodeUsecase) Register(ctx context.Context, req *RegisterRequest) (*RegisterResult, error) {
	if req == nil || req.IP == "" {
		return nil, ErrInvalidParam
	}
	now := uc.now()

	// 1) 优先按 node_id 命中
	var exist *data.Node
	if req.NodeID != "" {
		n, err := uc.repo.FindByNodeID(ctx, req.NodeID)
		if err != nil {
			return nil, err
		}
		exist = n
	} else {
		// 2) node_id 为空：按 IP 复用最近的一条记录
		//    （Agent 丢失 state_file 后再次注册时，避免在同 IP 下堆积多条记录）
		n, err := uc.repo.FindByIPLatest(ctx, req.IP)
		if err != nil {
			return nil, err
		}
		exist = n
	}

	if exist != nil {
		exist.IP = req.IP
		exist.Hostname = req.Hostname
		exist.Labels = req.Labels
		exist.LastHeartbeatAt = now
		// 注意（PR-Subscribe）：此处不再做 offline → enabled 的自动恢复。
		// 节点真正"启用"的唯一入口收敛到 Subscribe 流建立（NodeUsecase.MarkOnline）。
		// Register 仅用于身份握手 + 元信息更新，不动状态字段。
		if err := uc.repo.Save(ctx, exist); err != nil {
			return nil, err
		}
		return &RegisterResult{Node: exist, IsNew: false, EnvCheckCmds: uc.envCheckCmds(ctx)}, nil
	}

	// 3) 全新节点：生成 node_id（若调用方未提供）
	//    历史方案使用完整 UUID（"node-<36 字符 UUID>"），在前端列表/详情/任务关联中显示过长。
	//    现改为 "Agent-<UUID 前 8 位>"，更易读；理论上 8 位 hex（4G 空间）碰撞概率极低，
	//    仍做唯一性校验并最多重试 5 次，命中即复用前缀，触底失败时回退到完整 UUID 兜底，
	//    保证注册一定能成功。
	nodeID := req.NodeID
	if nodeID == "" {
		const maxTry = 5
		for i := 0; i < maxTry; i++ {
			candidate := "Agent-" + uuid.NewString()[:8]
			n, err := uc.repo.FindByNodeID(ctx, candidate)
			if err != nil {
				return nil, err
			}
			if n == nil {
				nodeID = candidate
				break
			}
		}
		if nodeID == "" {
			// 兜底：极端碰撞场景使用完整 UUID，保证注册不失败
			nodeID = "Agent-" + uuid.NewString()
		}
	}
	n := &data.Node{
		NodeID:          nodeID,
		IP:              req.IP,
		Hostname:        req.Hostname,
		Labels:          req.Labels,
		Status:          data.NodeStatusPending,
		LastHeartbeatAt: now,
	}
	if err := uc.repo.Create(ctx, n); err != nil {
		return nil, err
	}
	_ = uc.audit.Record(ctx, "system", audit.ActionRegister, audit.TargetNode, nodeID,
		map[string]any{"ip": req.IP, "hostname": req.Hostname})
	return &RegisterResult{Node: n, IsNew: true, EnvCheckCmds: uc.envCheckCmds(ctx)}, nil
}

// defaultEnvCheckCmds 默认环境检查命令（M2 简化）
func defaultEnvCheckCmds() []string {
	return []string{
		"command -v python3",
		"command -v sh",
	}
}

// FinishEnvCheck 完成环境检查（M2 简化：通过则启用，缺失则禁用）
func (uc *NodeUsecase) FinishEnvCheck(ctx context.Context, nodeID string, missing []string) error {
	n, err := uc.repo.FindByNodeID(ctx, nodeID)
	if err != nil {
		return err
	}
	if n == nil {
		return ErrNodeNotFound
	}
	if len(missing) > 0 {
		reason := "env_missing: "
		for i, m := range missing {
			if i > 0 {
				reason += ","
			}
			reason += m
		}
		if err := uc.repo.UpdateStatus(ctx, n.ID, data.NodeStatusDisabled, reason); err != nil {
			return err
		}
		_ = uc.audit.Record(ctx, "system", audit.ActionDisable, audit.TargetNode, nodeID,
			map[string]any{"reason": reason})
		// M4：触发告警
		if uc.alertFn != nil {
			_ = uc.alertFn(ctx, &Alert{
				EventType: data.AlertEventNodeEnvMissing,
				TargetID:  nodeID,
				Title:     "Node env missing: " + nodeID,
				Message:   reason,
				Severity:  "warn",
			})
		}
		return nil
	}
	if err := uc.repo.UpdateStatus(ctx, n.ID, data.NodeStatusEnabled, ""); err != nil {
		return err
	}
	return uc.audit.Record(ctx, "system", audit.ActionEnable, audit.TargetNode, nodeID, nil)
}

// Heartbeat 心跳上报
//
// biz 层在内部完成两件事，使 service 层不再做协议→DB 的脏活，保持 service
// "纯传输适配层"定位：
//  1. mem/disk 单位换算：协议层是 GB（float64）→ DB 列保持字节（int64）；
//  2. cpu.top_processes 子对象 marshal 成 JSON 字符串落 top_processes 列。
func (uc *NodeUsecase) Heartbeat(ctx context.Context, req *HeartbeatRequest) error {
	if req == nil || req.NodeID == "" {
		return ErrInvalidParam
	}

	// GB → 字节：与历史 DB 列语义保持一致（前端旧逻辑读 mem_total/disk_total 仍可用）
	const gb = 1024 * 1024 * 1024
	memTotal := int64(req.Mem.Total * gb)
	memUsed := int64(req.Mem.Used * gb)
	diskTotal := int64(req.Disk.Total * gb)
	diskUsed := int64(req.Disk.Used * gb)

	// 高占用进程列表 + 阈值落库为 JSON 字符串：
	//   旧 agent 不上报 / 新 agent 上报空切片 → 写空串，避免 DB 残留过期 JSON
	topJSON := ""
	if len(req.CPU.TopProcesses.ProcessList) > 0 {
		payload := struct {
			TopUsedMinPct float64      `json:"top_used_min_pct"`
			ProcessList   []TopProcess `json:"process_list"`
		}{
			TopUsedMinPct: req.CPU.TopProcesses.TopUsedMinPct,
			ProcessList:   req.CPU.TopProcesses.ProcessList,
		}
		if b, err := json.Marshal(payload); err == nil {
			topJSON = string(b)
		}
	}

	fields := map[string]any{
		"ip":                req.IP,
		"cpu_total":         req.CPU.Total,
		"cpu_used":          int32(req.CPU.UsedPct), // DB 列历史语义：取整数百分比
		"cpu_used_pct":      req.CPU.UsedPct,
		"cpu_idle_pct":      req.CPU.IdlePct,
		"cpu_system_pct":    req.CPU.SystemPct,
		"cpu_io_wait_pct":   req.CPU.IoWaitPct,
		"cpu_agent_pct":     req.CPU.AgentPct,
		"top_processes":     topJSON,
		"mem_total":         memTotal,
		"mem_used":          memUsed,
		"disk_total":        diskTotal,
		"disk_used":         diskUsed,
		"running_tasks":     req.RunningTasks,
		"last_heartbeat_at": uc.now(),
	}
	// 更新 WS 地址（非空时才覆盖）
	if req.WSAddr != "" {
		fields["ws_addr"] = req.WSAddr
	}
	// 删除空 IP 字段，避免覆盖
	if req.IP == "" {
		delete(fields, "ip")
	}

	// 注意（PR-Subscribe）：此处不再做 offline → enabled 的自动恢复。
	// 心跳只承担"刷新指标 + 续约 last_heartbeat_at"职责；节点真正"启用"
	// 的唯一入口收敛到 Subscribe 流建立（NodeUsecase.MarkOnline）。
	exist, err := uc.repo.FindByNodeID(ctx, req.NodeID)
	if err != nil {
		return err
	}
	if exist == nil {
		return ErrNodeNotFound
	}
	return uc.repo.UpdateHeartbeat(ctx, req.NodeID, fields)
}

// Disable 禁用节点（带原因）
func (uc *NodeUsecase) Disable(ctx context.Context, id int64, operator, reason string) error {
	if reason == "" {
		return ErrDisableReasonRequired
	}
	n, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if n == nil {
		return ErrNodeNotFound
	}
	if n.Status == data.NodeStatusDisabled {
		return ErrNodeAlreadyDisabled
	}
	if err := uc.repo.UpdateStatus(ctx, n.ID, data.NodeStatusDisabled, reason); err != nil {
		return err
	}
	return uc.audit.Record(ctx, operator, audit.ActionDisable, audit.TargetNode, n.NodeID,
		map[string]any{"reason": reason})
}

// Enable 启用节点
func (uc *NodeUsecase) Enable(ctx context.Context, id int64, operator string) error {
	n, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if n == nil {
		return ErrNodeNotFound
	}
	if n.Status == data.NodeStatusEnabled {
		return ErrNodeAlreadyEnabled
	}
	if err := uc.repo.UpdateStatus(ctx, n.ID, data.NodeStatusEnabled, ""); err != nil {
		return err
	}
	return uc.audit.Record(ctx, operator, audit.ActionEnable, audit.TargetNode, n.NodeID, nil)
}

// Delete 删除节点（M2：暂不强制校验任务，预留 ErrNodeHasRunningTasks）
func (uc *NodeUsecase) Delete(ctx context.Context, id int64, operator string) error {
	n, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if n == nil {
		return ErrNodeNotFound
	}
	if n.RunningTasks > 0 {
		return ErrNodeHasRunningTasks
	}
	if err := uc.repo.Delete(ctx, id); err != nil {
		return err
	}
	return uc.audit.Record(ctx, operator, audit.ActionDelete, audit.TargetNode, n.NodeID, nil)
}

// List 分页列表
func (uc *NodeUsecase) List(ctx context.Context, f data.ListFilter) ([]*data.Node, int64, error) {
	return uc.repo.List(ctx, f)
}

// Get 详情
func (uc *NodeUsecase) Get(ctx context.Context, id int64) (*data.Node, error) {
	n, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, ErrNodeNotFound
	}
	return n, nil
}

// ToggleWS 开关节点 WebSocket 功能
func (uc *NodeUsecase) ToggleWS(ctx context.Context, id int64, wsEnabled bool, wsAllowExec bool, operator string) error {
	n, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if n == nil {
		return ErrNodeNotFound
	}
	if err := uc.repo.UpdateWS(ctx, id, wsEnabled, wsAllowExec); err != nil {
		return err
	}
	return uc.audit.Record(ctx, operator, audit.ActionWSToggle, audit.TargetNode, n.NodeID,
		map[string]any{"ws_enabled": wsEnabled, "ws_allow_exec": wsAllowExec})
}

// SweepOffline 把心跳过期的启用节点置离线
// 返回受影响的节点列表（包含 NodeID 用于上层告警）
func (uc *NodeUsecase) SweepOffline(ctx context.Context, disableAfter time.Duration) ([]*data.Node, error) {
	before := uc.now().Add(-disableAfter)
	nodes, err := uc.repo.MarkOfflineExpired(ctx, before)
	if err != nil {
		return nodes, err
	}
	for _, n := range nodes {
		_ = uc.audit.Record(ctx, "system", audit.ActionDisable, audit.TargetNode, n.NodeID,
			map[string]any{"reason": "heartbeat_timeout"})
		if uc.alertFn != nil {
			_ = uc.alertFn(ctx, &Alert{
				EventType: data.AlertEventNodeOffline,
				TargetID:  n.NodeID,
				Title:     "Node offline: " + n.NodeID,
				Message:   "node " + n.NodeID + " (" + n.IP + ") missed heartbeat",
				Severity:  "warn",
			})
		}
	}
	return nodes, nil
}

// MarkOnline 由 Subscribe 流握手建立时触发：把节点从 Pending/Disabled/Offline → Enabled。
//
// 适用场景：
//   - 全新节点首次接入：Register 落地为 Pending；Subscribe 一旦建立 → Enabled
//   - 失联恢复：节点曾经 Offline；Subscribe 重连后立即恢复
//   - env_check 失败被设为 Disabled：当 agent 端补齐依赖再次 Subscribe → 重新 Enabled
//
// 已经 Enabled 的节点不重复写库 / 不重复审计，保证幂等。
func (uc *NodeUsecase) MarkOnline(ctx context.Context, nodeID string) error {
	if nodeID == "" {
		return ErrInvalidParam
	}
	n, err := uc.repo.FindByNodeID(ctx, nodeID)
	if err != nil {
		return err
	}
	if n == nil {
		// 容忍：极端情况下 stream 先于 register 到（理论不应发生）
		return nil
	}
	if n.Status == data.NodeStatusEnabled {
		return nil
	}
	if err := uc.repo.UpdateStatus(ctx, n.ID, data.NodeStatusEnabled, ""); err != nil {
		return err
	}
	prev := n.Status
	_ = uc.audit.Record(ctx, "system", audit.ActionEnable, audit.TargetNode, nodeID,
		map[string]any{"reason": "subscribe_opened", "prev_status": prev})
	return nil
}

// MarkOffline 由 Subscribe 流断开时触发：仅 Enabled → Offline 推进。
//
// 与 SweepOffline 的关系（D1 决策 = C）：
//   - SweepOffline 处理"未断流但心跳超时"的兜底场景（Agent 进程被 SIGKILL 或网络分区）
//   - MarkOffline 处理"流主动断开"的快速通道（gRPC EOF / agent 优雅退出）
// 两者写到同一目标状态（Offline），下游 console / 告警语义统一。
func (uc *NodeUsecase) MarkOffline(ctx context.Context, nodeID, reason string) error {
	if nodeID == "" {
		return ErrInvalidParam
	}
	n, err := uc.repo.FindByNodeID(ctx, nodeID)
	if err != nil {
		return err
	}
	if n == nil {
		return nil
	}
	if n.Status != data.NodeStatusEnabled {
		// 仅从 Enabled 推进；其它状态（Pending/Disabled）保持原样
		return nil
	}
	if err := uc.repo.UpdateStatus(ctx, n.ID, data.NodeStatusOffline, ""); err != nil {
		return err
	}
	if reason == "" {
		reason = "subscribe_closed"
	}
	_ = uc.audit.Record(ctx, "system", audit.ActionDisable, audit.TargetNode, nodeID,
		map[string]any{"reason": reason})
	if uc.alertFn != nil {
		_ = uc.alertFn(ctx, &Alert{
			EventType: data.AlertEventNodeOffline,
			TargetID:  n.NodeID,
			Title:     "Node offline: " + n.NodeID,
			Message:   "node " + n.NodeID + " subscribe stream closed (" + reason + ")",
			Severity:  "warn",
		})
	}
	return nil
}
