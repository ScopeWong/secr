// Copyright (c) Secr.
//
// openapi_adapter_node.go — NodeService Adapter + Node 资源/运行情况映射 helpers。
//
// 设计要点（与 server/api/agent/v1/agent.proto::HeartbeatReq 严格对齐）：
//   - cpu / mem / disk 三个子对象与 HeartbeatReq 同名子消息字段同名同型；
//   - mem.total/used、disk.total/used/avail 单位为 GB（double，保留两位小数），
//     DB 列是字节（int64），这里 /1024^3 后回填；
//   - top_processes 在 DB 是 JSON 字符串（兼容旧扁平数组与新 group 结构），
//     adapter 反序列化回 NodeTopProcessesGroup；
//   - running 列表来自 server 内存的 RunningRegistry（agent 心跳实时 push）。
//
// 任何对外暴露 Node 的 adapter 必须经过本组 helper，禁止再出现"列表/详情各拼一份"。

package openapisrv

import (
	"context"
	"encoding/json"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

// =================== Node 资源 / 运行情况：DB → openapi 嵌套结构 ===================

const bytesPerGB = float64(1024 * 1024 * 1024)

// roundGB 字节 → GB（两位小数），与 agent collector 上报口径一致。
func roundGB(b int64) float64 {
	if b <= 0 {
		return 0
	}
	v := float64(b) / bytesPerGB
	// 与 agent collector 一致的两位小数对齐
	return float64(int64(v*100+0.5)) / 100
}

// roundPct 百分比保留两位小数（处理 DB 中可能存在的多位小数浮点）。
func roundPct(p float64) float64 {
	if p <= 0 {
		return 0
	}
	if p > 100 {
		p = 100
	}
	return float64(int64(p*100+0.5)) / 100
}

// parseTopProcesses 把 DB 中 top_processes 的 JSON 字符串还原为嵌套结构。
// 兼容两种历史格式：
//
//	1) 新版（agent collector 输出）：{"top_used_min_pct":10,"process_list":[...]}
//	2) 旧版扁平数组：[{pid,cmd,cpu}, ...]
//
// 解析失败或为空返回 nil（前端做了空保护）。
func parseTopProcesses(raw string) *openapipb.NodeTopProcessesGroup {
	if raw == "" {
		return nil
	}
	type rawProc struct {
		PID     int32   `json:"pid"`
		Cmd     string  `json:"cmd"`
		CPU     float64 `json:"cpu"`
		User    string  `json:"user"`
		MemPct  float64 `json:"mem_pct"`
		TimeSec float64 `json:"time_sec"`
		State   string  `json:"state"`
		VirtKB  uint64  `json:"virt_kb"`
		ResKB   uint64  `json:"res_kb"`
		ShrKB   uint64  `json:"shr_kb"`
		Command string  `json:"command"`
	}
	type rawGroup struct {
		TopUsedMinPct float64    `json:"top_used_min_pct"`
		ProcessList   []*rawProc `json:"process_list"`
	}
	convert := func(list []*rawProc) []*openapipb.NodeTopProcess {
		out := make([]*openapipb.NodeTopProcess, 0, len(list))
		for _, p := range list {
			if p == nil {
				continue
			}
			out = append(out, &openapipb.NodeTopProcess{
				Pid: p.PID, Cmd: p.Cmd, Cpu: p.CPU, User: p.User,
				MemPct: p.MemPct, TimeSec: p.TimeSec, State: p.State,
				VirtKb: p.VirtKB, ResKb: p.ResKB, ShrKb: p.ShrKB, Command: p.Command,
			})
		}
		return out
	}
	// 新版格式优先
	var g rawGroup
	if err := json.Unmarshal([]byte(raw), &g); err == nil && (g.TopUsedMinPct != 0 || len(g.ProcessList) > 0) {
		return &openapipb.NodeTopProcessesGroup{
			TopUsedMinPct: g.TopUsedMinPct,
			ProcessList:   convert(g.ProcessList),
		}
	}
	// 旧版扁平数组兜底
	var arr []*rawProc
	if err := json.Unmarshal([]byte(raw), &arr); err == nil {
		return &openapipb.NodeTopProcessesGroup{
			TopUsedMinPct: 10, // 历史阈值默认 10%
			ProcessList:   convert(arr),
		}
	}
	return nil
}

// dataNodeCPU 把 DB Node 的 CPU 列还原成 NodeCPUInfo。
func dataNodeCPU(n *data.Node) *openapipb.NodeCPUInfo {
	if n == nil {
		return nil
	}
	// 旧 agent 不上报细分指标时，cpu_used_pct 为 0；
	// 兜底用历史整数列 cpu_used 近似（保持与前端旧行为一致）。
	usedPct := roundPct(n.CPUUsedPct)
	if usedPct == 0 && n.CPUUsed > 0 {
		usedPct = roundPct(float64(n.CPUUsed))
	}
	idlePct := roundPct(n.CPUIdlePct)
	if idlePct == 0 && usedPct > 0 {
		idlePct = roundPct(100 - usedPct)
	}
	return &openapipb.NodeCPUInfo{
		Total:        n.CPUTotal,
		UsedPct:      usedPct,
		IdlePct:      idlePct,
		SystemPct:    roundPct(n.CPUSystemPct),
		IoWaitPct:    roundPct(n.CPUIoWaitPct),
		AgentPct:     roundPct(n.CPUAgentPct),
		TopProcesses: parseTopProcesses(n.TopProcesses),
	}
}

// dataNodeMem 把字节列还原成 GB 视图。
func dataNodeMem(n *data.Node) *openapipb.NodeMemInfo {
	if n == nil {
		return nil
	}
	pct := 0.0
	if n.MemTotal > 0 {
		pct = roundPct(float64(n.MemUsed) / float64(n.MemTotal) * 100)
	}
	return &openapipb.NodeMemInfo{
		Total:   roundGB(n.MemTotal),
		Used:    roundGB(n.MemUsed),
		UsedPct: pct,
	}
}

// dataNodeDisk 同上；avail = total - used。
func dataNodeDisk(n *data.Node) *openapipb.NodeDiskInfo {
	if n == nil {
		return nil
	}
	avail := n.DiskTotal - n.DiskUsed
	if avail < 0 {
		avail = 0
	}
	pct := 0.0
	if n.DiskTotal > 0 {
		pct = roundPct(float64(n.DiskUsed) / float64(n.DiskTotal) * 100)
	}
	return &openapipb.NodeDiskInfo{
		Total:   roundGB(n.DiskTotal),
		Used:    roundGB(n.DiskUsed),
		Avail:   roundGB(avail),
		UsedPct: pct,
	}
}

// runningTasksOf 从 server 内存的 RunningRegistry 取节点 running 列表，
// 转成 openapi NodeRunningTask（与 HeartbeatReq.RunningTask 字段一致）。
// reg 为 nil 时返回空切片，保持 JSON 出 `[]` 而非 `null`。
func runningTasksOf(reg *service.RunningRegistry, nodeID string) []*openapipb.NodeRunningTask {
	out := []*openapipb.NodeRunningTask{}
	if reg == nil || nodeID == "" {
		return out
	}
	for _, t := range reg.Get(nodeID) {
		if t == nil {
			continue
		}
		out = append(out, &openapipb.NodeRunningTask{
			TaskId:    t.GetTaskId(),
			Name:      t.GetName(),
			Pid:       t.GetPid(),
			RunId:     t.GetRunId(),
			StartedAt: t.GetStartedAt(),
		})
	}
	return out
}

// fillNodeMeta 把"节点元信息"（非 HeartbeatReq 范畴）写入 proto。
func fillNodeMeta(p *openapipb.Node, n *data.Node, online, disabled bool) {
	if p == nil || n == nil {
		return
	}
	p.Id = n.ID
	p.NodeId = n.NodeID
	p.Hostname = n.Hostname
	p.Ip = n.IP
	p.Status = n.Status
	p.DisableReason = n.DisableReason
	p.LastHeartbeatAt = fmtTime(n.LastHeartbeatAt)
	p.CreatedAt = fmtTime(n.CreatedAt)
	p.UpdatedAt = fmtTime(n.UpdatedAt)
	p.WsEnabled = n.WSEnabled
	p.WsAllowExec = n.WSAllowExec
	p.WsAddr = n.WSAddr
	p.Online = online
	p.Disabled = disabled
	p.Labels = n.Labels
}

// dataNodeToProto 把 *data.Node + 派生 online/disabled + RunningRegistry
// 组装成 openapi Node（含 cpu/mem/disk/running 嵌套）。reg 为 nil 时 running=[]。
func dataNodeToProto(n *data.Node, online, disabled bool, reg *service.RunningRegistry) *openapipb.Node {
	if n == nil {
		return nil
	}
	p := &openapipb.Node{
		Cpu:          dataNodeCPU(n),
		Mem:          dataNodeMem(n),
		Disk:         dataNodeDisk(n),
		RunningTasks: n.RunningTasks,
		Running:      runningTasksOf(reg, n.NodeID),
	}
	fillNodeMeta(p, n, online, disabled)
	return p
}

func nodeListItemToProto(n *service.NodeListItem, reg *service.RunningRegistry) *openapipb.Node {
	if n == nil || n.Node == nil {
		return nil
	}
	return dataNodeToProto(n.Node, n.Online, n.Disabled, reg)
}

func nodeDetailToProto(n *service.NodeDetail, reg *service.RunningRegistry) *openapipb.Node {
	if n == nil || n.Node == nil {
		return nil
	}
	return dataNodeToProto(n.Node, n.Online, n.Disabled, reg)
}

// =================== NodeService Adapter ===================

// NodeServiceAdapter 适配 ConsoleService（节点 CRUD）+ RunningRegistry（节点 running 任务）。
type NodeServiceAdapter struct {
	openapipb.UnimplementedNodeServiceServer
	console *service.ConsoleService
	running *service.RunningRegistry
}

func NewNodeServiceAdapter(c *service.ConsoleService, r *service.RunningRegistry) *NodeServiceAdapter {
	return &NodeServiceAdapter{console: c, running: r}
}

func (a *NodeServiceAdapter) List(ctx context.Context, in *openapipb.ListNodesReq) (*openapipb.ListNodesResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.console.ListNodes(ctx, &service.ListNodesReq{
		Status: in.Status, Keyword: in.Keyword, Page: page, Size: size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.Node, 0, len(resp.List))
	for _, n := range resp.List {
		out = append(out, nodeListItemToProto(n, a.running))
	}
	return &openapipb.ListNodesResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}

func (a *NodeServiceAdapter) Get(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.Node, error) {
	n, err := a.console.GetNode(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, server.ErrNotFound("node.not_found")
	}
	return nodeDetailToProto(n, a.running), nil
}

func (a *NodeServiceAdapter) Delete(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.console.DeleteNode(ctx, &service.DeleteReq{ID: in.Id, Operator: operatorOf(ctx)}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *NodeServiceAdapter) Enable(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.console.EnableNode(ctx, &service.EnableReq{ID: in.Id, Operator: operatorOf(ctx)}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *NodeServiceAdapter) Disable(ctx context.Context, in *openapipb.DisableNodeReq) (*openapipb.OK, error) {
	if err := a.console.DisableNode(ctx, &service.DisableReq{
		ID: in.Id, Reason: in.Reason, Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *NodeServiceAdapter) ToggleWS(ctx context.Context, in *openapipb.ToggleWSReq) (*openapipb.OK, error) {
	if err := a.console.ToggleWS(ctx, &service.ToggleWSReq{
		ID: in.Id, WSEnabled: in.WsEnabled, WSAllowExec: in.WsAllowExec, Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// ListRunningTasks 从 RunningRegistry 内存缓存读取，先解析节点 id 再以 NodeID 字符串查。
func (a *NodeServiceAdapter) ListRunningTasks(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.ListRunningTasksResp, error) {
	n, err := a.console.GetNode(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, server.ErrNotFound("node.not_found")
	}
	tasks := a.running.Get(n.NodeID)
	out := make([]*openapipb.RunningTaskBrief, 0, len(tasks))
	for _, t := range tasks {
		if t == nil {
			continue
		}
		out = append(out, &openapipb.RunningTaskBrief{
			TaskId:    t.GetTaskId(),
			Name:      t.GetName(),
			Pid:       t.GetPid(),
			RunId:     t.GetRunId(),
			StartedAt: t.GetStartedAt(),
		})
	}
	return &openapipb.ListRunningTasksResp{
		List:   out,
		Total:  int32(len(out)),
		NodeId: n.NodeID,
	}, nil
}
