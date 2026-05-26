package collector

import (
	"net"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/process"
)

// TopProcess 单核占用 ≥ 阈值（默认 10%）的进程信息
//
// 基础字段：
//   - PID   进程号
//   - Cmd   完整启动命令（process.Cmdline()），缺省时回退到 process.Name()
//   - CPU   该进程占用 CPU 百分比（gopsutil 语义：单颗核心打满 = 100%，多核可超过 100）
//   - User  进程启动用户（process.Username()），失败回退 "<unknown>"
//
// 扩展字段（与 top 命令展示对齐）：
//   - MemPct   %MEM 物理内存使用百分比（process.MemoryPercent，0~100）
//   - TimeSec  TIME+ 进程使用的 CPU 时间总计（user + system，单位：秒；前端展示时换算为 hh:mm:ss）
//   - State    S 进程状态：D=不可中断睡眠 R=运行 S=睡眠 T=跟踪/停止 Z=僵尸（process.Status 返回值取首字母大写）
//   - VirtKB   VIRT 虚拟内存总量（kb，VIRT = SWAP+RES）
//   - ResKB    RES 常驻物理内存（kb，RES = CODE+DATA）
//   - ShrKB   SHR 共享内存（kb）
//   - Command  COMMAND 命令名（process.Name()，与 Cmd 的完整 cmdline 区分）
type TopProcess struct {
	PID     int32   `json:"pid"`
	Cmd     string  `json:"cmd"`
	CPU     float64 `json:"cpu"`
	User    string  `json:"user"`
	MemPct  float64 `json:"mem_pct,omitempty"`
	TimeSec float64 `json:"time_sec,omitempty"`
	State   string  `json:"state,omitempty"`
	VirtKB  uint64  `json:"virt_kb,omitempty"`
	ResKB   uint64  `json:"res_kb,omitempty"`
	ShrKB   uint64  `json:"shr_kb,omitempty"`
	Command string  `json:"command,omitempty"`
}

// Snapshot 资源快照
//
// CPU 维度（百分比均保留两位小数，0~100）：
//   - CPUTotal       总核心数
//   - CPUUsedPct     总占用率（用户态 + 内核态 + 其他）
//   - CPUIdlePct     闲置率
//   - CPUSystemPct   系统占用率（kernel/system 部分，由两次 cpu.Times 采样差值计算）
//   - CPUIoWaitPct   I/O wait 占用率
//   - CPUAgentPct    Agent 启动的所有任务进程合计占用率（已归一化到"占系统总容量 %" 维度）
//   - TopCPUMinPct   高占用进程入选阈值（默认 10）
//   - TopProcesses   单核占用 > 阈值 的进程列表（PID + 启动命令 + CPU% + User）
//
// 内存 / 磁盘按 GB 输出（float64，两位小数）：MemTotalGB / MemUsedGB / MemUsedPct，DiskTotalGB / DiskUsedGB / DiskAvailGB / DiskUsedPct。
// 同时保留字节型字段 MemTotal / MemUsed / DiskTotal / DiskUsed 兼容上游 server 现有列。
//
// 兼容字段：CPUUsed（int 百分比，0~100）保留以避免存量 server 反序列化失败，
// 数值与 CPUUsedPct 截断后一致。
type Snapshot struct {
	IP        string
	Hostname  string
	CPUTotal  int32
	CPUUsed   int32 // 兼容字段：与 CPUUsedPct 整数化值一致
	MemTotal  int64
	MemUsed   int64
	DiskTotal int64
	DiskUsed  int64

	// 新版 CPU 细分指标
	CPUUsedPct   float64
	CPUIdlePct   float64
	CPUSystemPct float64
	CPUIoWaitPct float64
	CPUAgentPct  float64
	TopCPUMinPct float64
	TopProcesses []TopProcess

	// GB 维度（两位小数），用于新协议中 mem/disk 子对象上报
	MemTotalGB  float64
	MemUsedGB   float64
	MemUsedPct  float64
	DiskTotalGB float64
	DiskUsedGB  float64
	DiskAvailGB float64
	DiskUsedPct float64
}

// CollectOption 采集时的可选输入
//
// AgentPIDs 由调用方（main 心跳循环）从 executor.Manager.Snapshot() 抽出，
//
//	避免 collector 反向依赖 executor。空切片表示当前没有 agent 启动的任务进程，
//	此时 CPUAgentPct = 0。
//
// TopCPUThreshold 单核占用阈值（百分比 0~100），>= 才进入 TopProcesses；
//
//	0 时按默认值 10 处理，与产品需求一致。
type CollectOption struct {
	FakeIP          string
	FakeHostname    string
	AgentPIDs       []int32
	TopCPUThreshold float64
}

// Collect 采集资源（向后兼容旧签名：fakeIP/fakeHostname 不为空时用于本地多节点测试）
//
// 内部委托 CollectWithOption；不做 agent-pid / top-process 采集（保持与现有调用兼容）。
func Collect(fakeIP, fakeHostname string) *Snapshot {
	return CollectWithOption(CollectOption{FakeIP: fakeIP, FakeHostname: fakeHostname})
}

// CollectWithOption 采集资源（增强版）。
//
// 关键实现说明：
//  1. 总占用 / 系统占用 / IoWait：使用一次 cpu.Times（间隔 200ms）做两点差分，
//     比直接调用 cpu.Percent 更精确，并且能拆出 system / iowait 子项；
//  2. Agent 进程占用：对 opt.AgentPIDs 中每个 pid 的 process.CPUPercent() 累加，
//     该接口返回值是"占用 CPUTotal 颗核心 × 100% 的总和"——即满载 8 核可达 800%，
//     上报时再除以 CPUTotal 归一化到 0~100 区间，方便与 CPUUsedPct 同维度展示；
//  3. Top 进程：遍历全部进程，CPUPercent > threshold（"单核占用率"语义）即入选，
//     按 CPU 降序，最多保留前 20 条避免过大 payload。
func CollectWithOption(opt CollectOption) *Snapshot {
	s := &Snapshot{}
	if opt.FakeHostname != "" {
		s.Hostname = opt.FakeHostname
	} else {
		s.Hostname, _ = os.Hostname()
	}
	if opt.FakeIP != "" {
		s.IP = opt.FakeIP
	} else {
		s.IP = ResolveReportIP()
	}

	// CPU 核心数
	cnt, _ := cpu.Counts(true)
	if cnt <= 0 {
		cnt = 1
	}
	s.CPUTotal = int32(cnt)

	// CPU 总占用率 / 系统占用率 / IoWait（两次 cpu.Times 采样差分，更稳）
	t1, err1 := cpu.Times(false)
	time.Sleep(200 * time.Millisecond)
	t2, err2 := cpu.Times(false)
	if err1 == nil && err2 == nil && len(t1) > 0 && len(t2) > 0 {
		a, b := t1[0], t2[0]
		totalDelta := totalCPUTime(b) - totalCPUTime(a)
		idleDelta := (b.Idle + b.Iowait) - (a.Idle + a.Iowait)
		systemDelta := b.System - a.System
		iowaitDelta := b.Iowait - a.Iowait
		if totalDelta > 0 {
			used := (totalDelta - idleDelta) / totalDelta * 100
			idle := idleDelta / totalDelta * 100
			sys := systemDelta / totalDelta * 100
			iow := iowaitDelta / totalDelta * 100
			s.CPUUsedPct = round2(clamp(used))
			s.CPUIdlePct = round2(clamp(idle))
			s.CPUSystemPct = round2(clamp(sys))
			s.CPUIoWaitPct = round2(clamp(iow))
		}
	}
	// 兜底：cpu.Times 失败时回退 cpu.Percent
	if s.CPUUsedPct == 0 && s.CPUIdlePct == 0 {
		if percents, err := cpu.Percent(0, false); err == nil && len(percents) > 0 {
			s.CPUUsedPct = round2(clamp(percents[0]))
			s.CPUIdlePct = round2(100 - s.CPUUsedPct)
		}
	}
	// 兼容字段
	s.CPUUsed = int32(s.CPUUsedPct)

	// Agent 启动的程序占用率（按 PID 累加，归一化到"占系统总容量 %"维度）
	if len(opt.AgentPIDs) > 0 {
		var sum float64
		for _, pid := range opt.AgentPIDs {
			if pid <= 0 {
				continue
			}
			p, err := process.NewProcess(pid)
			if err != nil {
				continue
			}
			if pct, err := p.CPUPercent(); err == nil {
				sum += pct
			}
		}
		// 单进程 CPUPercent 是"满核 = 100% × 核数"，归一化除以核数
		if cnt > 0 {
			sum /= float64(cnt)
		}
		s.CPUAgentPct = round2(clamp(sum))
	}

	// Top 进程列表（单核占用 > threshold）
	threshold := opt.TopCPUThreshold
	if threshold <= 0 {
		threshold = 10
	}
	s.TopCPUMinPct = threshold
	s.TopProcesses = collectTopProcesses(threshold)

	// MEM
	if v, err := mem.VirtualMemory(); err == nil {
		s.MemTotal = int64(v.Total)
		s.MemUsed = int64(v.Used)
		s.MemTotalGB = round2(float64(v.Total) / (1024 * 1024 * 1024))
		s.MemUsedGB = round2(float64(v.Used) / (1024 * 1024 * 1024))
		s.MemUsedPct = round2(clamp(v.UsedPercent))
	}

	// DISK（取根分区）
	if u, err := disk.Usage("/"); err == nil {
		s.DiskTotal = int64(u.Total)
		s.DiskUsed = int64(u.Used)
		s.DiskTotalGB = round2(float64(u.Total) / (1024 * 1024 * 1024))
		s.DiskUsedGB = round2(float64(u.Used) / (1024 * 1024 * 1024))
		s.DiskAvailGB = round2(float64(u.Free) / (1024 * 1024 * 1024))
		s.DiskUsedPct = round2(clamp(u.UsedPercent))
	}
	return s
}

// collectTopProcesses 遍历当前所有进程，挑出 CPUPercent > threshold 的，按 CPU 降序最多 20 条
//
// 注意：
//   - process.Processes() 在 macOS / Linux 主流环境下耗时 < 50ms，与 cpu.Times 采样在同一心跳内串行执行可接受；
//   - 单进程 CPUPercent 首次调用可能返回 0（gopsutil 内部需要一次基准采样），由心跳周期内多次累计自然修复；
//   - Cmd 优先 process.Cmdline()（含参数），失败回退 process.Name()，再失败用 "<unknown>"；
//   - User 取 process.Username()；权限不足或进程已退出时回退 "<unknown>"。
//   - 扩展字段（MemPct/TimeSec/State/Virt/Res/Shr/Command）失败时静默回退 0/空串，不影响主流程。
func collectTopProcesses(threshold float64) []TopProcess {
	procs, err := process.Processes()
	if err != nil {
		return nil
	}
	out := make([]TopProcess, 0, 16)
	for _, p := range procs {
		pct, err := p.CPUPercent()
		if err != nil || pct <= threshold {
			continue
		}
		cmd, err := p.Cmdline()
		if err != nil || cmd == "" {
			if name, e2 := p.Name(); e2 == nil && name != "" {
				cmd = name
			} else {
				cmd = "<unknown>"
			}
		}
		// 命令行可能很长，截断到 256 字符避免心跳 payload 过大
		if len(cmd) > 256 {
			cmd = cmd[:256] + "..."
		}
		user, uerr := p.Username()
		if uerr != nil || user == "" {
			user = "<unknown>"
		}
		// 扩展字段（任一失败均静默 0/空串）
		var (
			memPct  float64
			timeSec float64
			stateS  string
			virtKB  uint64
			resKB   uint64
			shrKB   uint64
			cmdName string
		)
		if v, e := p.MemoryPercent(); e == nil {
			memPct = round2(clamp(float64(v)))
		}
		if t, e := p.Times(); e == nil {
			timeSec = round2(t.User + t.System)
		}
		// process.Status() 在 v3 返回 []string，每个元素为单字母状态（"R"/"S"/"D"/"T"/"Z"/"I" 等）
		if statuses, e := p.Status(); e == nil && len(statuses) > 0 {
			s := strings.ToUpper(strings.TrimSpace(statuses[0]))
			if s != "" {
				// 只取首字母，规避平台差异（部分实现返回 "running"/"sleep" 等长串）
				stateS = s[:1]
			}
		}
		if mi, e := p.MemoryInfo(); e == nil && mi != nil {
			// gopsutil MemoryInfo 字段单位为 byte：VMS=虚拟内存，RSS=常驻物理内存。
			// VIRT(kb) = VMS / 1024；RES(kb) = RSS / 1024。
			virtKB = mi.VMS / 1024
			resKB = mi.RSS / 1024
		}
		// SHR：仅 Linux 下 process.MemoryInfoEx() 返回的结构含 Shared 字段（其它平台为空 struct，
		// 直接访问字段无法跨平台编译，此处用反射动态读取，缺失时返回 0）。
		if mix, e := p.MemoryInfoEx(); e == nil && mix != nil {
			shrKB = readSharedBytes(mix) / 1024
		}
		if name, e := p.Name(); e == nil {
			cmdName = name
		}
		out = append(out, TopProcess{
			PID:     p.Pid,
			Cmd:     cmd,
			CPU:     round2(pct),
			User:    user,
			MemPct:  memPct,
			TimeSec: timeSec,
			State:   stateS,
			VirtKB:  virtKB,
			ResKB:   resKB,
			ShrKB:   shrKB,
			Command: cmdName,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CPU > out[j].CPU })
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// readSharedBytes 用反射从 process.MemoryInfoExStat 中读出 Shared 字段（bytes）。
//
// 不同平台 MemoryInfoExStat 是不同的具体类型：
//   - Linux：含 Shared 字段；
//   - 其它平台：空 struct，无 Shared 字段。
//
// 反射写法保证跨平台编译都能通过；找不到字段或类型不为 uint64 时返回 0。
// 此函数只在 collectTopProcesses 命中阈值的小批进程上调用，反射开销可忽略。
func readSharedBytes(v interface{}) uint64 {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return 0
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return 0
	}
	f := rv.FieldByName("Shared")
	if !f.IsValid() || !f.CanInterface() {
		return 0
	}
	if f.Kind() == reflect.Uint64 {
		return f.Uint()
	}
	return 0
}

// totalCPUTime 把 cpu.TimesStat 中的所有可计费时间相加（含 idle）
func totalCPUTime(t cpu.TimesStat) float64 {
	return t.User + t.System + t.Idle + t.Nice + t.Iowait +
		t.Irq + t.Softirq + t.Steal + t.Guest + t.GuestNice
}

// round2 保留两位小数
func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100.0
}

// clamp 限定到 [0, 100]
func clamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// ResolveReportIP 决定上报给 server 的 IP。
//
// 规则（优先级从高到低）：
//  1. 若识别到运行在容器内（Docker / Kubernetes），优先读取环境变量 HOST_IP
//     —— 这是 K8s downward API 注入宿主机内网 IP 的惯例
//     （`fieldRef: status.hostIP`），便于运维直接连到承载该 Pod 的物理/虚拟机；
//  2. 容器内但没有 HOST_IP，回退到容器内网卡 IP（仍可用于集群内通信）；
//  3. 非容器环境，直接探测本机首个非回环 IPv4。
//
// 抽出独立函数便于单测与他处复用。
func ResolveReportIP() string {
	if isContainerEnv() {
		if hostIP := strings.TrimSpace(os.Getenv("HOST_IP")); hostIP != "" {
			return hostIP
		}
	}
	return detectIP()
}

// isContainerEnv 判断当前进程是否运行在 Docker / Kubernetes 容器内。
//
// 判定依据（任一命中即视为容器环境）：
//   - 环境变量 KUBERNETES_SERVICE_HOST 存在（K8s 注入到每个 Pod）；
//   - /.dockerenv 文件存在（Docker 默认会创建）；
//   - /run/.containerenv 文件存在（Podman / 部分 OCI 运行时）；
//   - /proc/1/cgroup 内容包含 docker / kubepods / containerd / cri-o 等关键字。
//
// 这里只做"启发式"判断，足够覆盖绝大多数生产场景；不必追求 100% 精确，
// 因为最终回退到 detectIP() 也是合法的 IP。
func isContainerEnv() bool {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	if data, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(data)
		for _, kw := range []string{"docker", "kubepods", "containerd", "cri-o", "/lxc/"} {
			if strings.Contains(s, kw) {
				return true
			}
		}
	}
	return false
}

// detectIP 探测本机首个非回环 IPv4
func detectIP() string {
	ifs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range ifs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		if v4 := ipnet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return "127.0.0.1"
}
