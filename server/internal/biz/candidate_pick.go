package biz

import (
	"context"
	"sort"

	"github.com/secr/server/internal/data"
)

// Recommender 节点推荐器：自动模式下从启用节点中按打分挑选候选节点
//
// 评分（越大越优）：
//
//	score = w_cpu * cpu_idle_pct/100
//	      + w_mem * (1 - mem_used/mem_total)
//	      + w_task * 1/(1 + running_tasks)
//
// CPU 子项：
//   - 优先使用 agent 上报的 CPUIdlePct（闲置率，0~100，由 collector 保留两位小数）；
//   - 旧 agent 不上报（CPUIdlePct == 0 且 CPUUsed > 0）时回退到 1 - CPUUsed/100；
//   - 都为 0 视为"无 CPU 数据"，按 cpuFree=1 处理（不歧视新接入未上报心跳的节点）。
//
// 默认权重：cpu=0.5 mem=0.3 task=0.2
//
// 心跳优先（可选）：
//
//	若 cfg.HeartbeatPriorityPct 返回 pct ∈ (0, 20]，
//	则以"评分最高节点 top.score × pct%"为容忍窗口，
//	所有得分 ≥ top.score - tolerance 的候选节点构成"近似最优窗口"，
//	窗口内按 LastHeartbeatAt 距当前时间最近者优先（更近=更新鲜）。
//	pct = 0 或 cfg 为 nil → 不启用，保持原排序。
type Recommender struct {
	repo  *data.NodeRepo
	WCPU  float64
	WMem  float64
	WTask float64

	// cfg 心跳优先评分百分比的实时取值器，由 wire 注入；为 nil 等同禁用。
	// 测试场景可通过 NewRecommenderWithCfg 注入自定义实现，或保持 nil 走默认禁用。
	cfg ConfigProvider
}

// NewRecommender 默认权重；cfg 为 nil 时心跳优先策略禁用，保持纯静态评分排序。
// 生产环境由 wire 注入 *GlobalConfigUsecase 作为 cfg。
func NewRecommender(repo *data.NodeRepo, cfg ConfigProvider) *Recommender {
	return &Recommender{repo: repo, WCPU: 0.5, WMem: 0.3, WTask: 0.2, cfg: cfg}
}

// PickAuto 自动选节点（返回 nil 表示无可用节点）
func (s *Recommender) PickAuto(ctx context.Context) (*data.Node, error) {
	nodes, err := s.repo.ListEnabled(ctx)
	if err != nil {
		return nil, err
	}
	return s.pickFrom(nodes), nil
}

// PickAutoIn 在给定的"启用且属于命名空间"的节点池中选择
// allowedNodeIDs 是节点主键 ID 列表（空列表 → 无可用节点）
func (s *Recommender) PickAutoIn(ctx context.Context, allowedNodeIDs []int64) (*data.Node, error) {
	if len(allowedNodeIDs) == 0 {
		return nil, nil
	}
	allowed := make(map[int64]struct{}, len(allowedNodeIDs))
	for _, id := range allowedNodeIDs {
		allowed[id] = struct{}{}
	}
	nodes, err := s.repo.ListEnabled(ctx)
	if err != nil {
		return nil, err
	}
	filtered := make([]*data.Node, 0, len(nodes))
	for _, n := range nodes {
		if _, ok := allowed[n.ID]; ok {
			filtered = append(filtered, n)
		}
	}
	return s.pickFrom(filtered), nil
}

// pickFrom 从给定 enabled 节点中按打分挑选
func (s *Recommender) pickFrom(nodes []*data.Node) *data.Node {
	if len(nodes) == 0 {
		return nil
	}
	scored := make([]nodeScore, 0, len(nodes))
	for _, n := range nodes {
		scored = append(scored, nodeScore{node: n, score: s.score(n)})
	}
	// 第一阶段：按 score 降序（保留原有 tie-breaker）
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			// tie-breaker：running_tasks 少的优先，再按 ID 升序
			if scored[i].node.RunningTasks == scored[j].node.RunningTasks {
				return scored[i].node.ID < scored[j].node.ID
			}
			return scored[i].node.RunningTasks < scored[j].node.RunningTasks
		}
		return scored[i].score > scored[j].score
	})

	// 第二阶段：心跳时间优先（可选）
	pct := s.heartbeatPriorityPct()
	if pct <= 0 {
		return scored[0].node
	}
	top := scored[0].score
	// 评分非正（极端情况：所有维度都打满）→ 容忍窗口无意义，回退原行为
	if top <= 0 {
		return scored[0].node
	}
	tolerance := top * float64(pct) / 100.0
	threshold := top - tolerance

	// 收集所有"近似最优窗口"内的节点，按 LastHeartbeatAt 倒序（更近优先）
	window := make([]nodeScore, 0, len(scored))
	for _, ns := range scored {
		if ns.score+1e-12 >= threshold {
			window = append(window, ns)
		} else {
			break // scored 已降序
		}
	}
	if len(window) <= 1 {
		return window[0].node
	}
	sort.SliceStable(window, func(i, j int) bool {
		ai := window[i].node.LastHeartbeatAt
		aj := window[j].node.LastHeartbeatAt
		if ai.Equal(aj) {
			// 心跳相同 → 回退到原打分顺序（score 高、running_tasks 少、ID 小）
			if window[i].score != window[j].score {
				return window[i].score > window[j].score
			}
			if window[i].node.RunningTasks != window[j].node.RunningTasks {
				return window[i].node.RunningTasks < window[j].node.RunningTasks
			}
			return window[i].node.ID < window[j].node.ID
		}
		return ai.After(aj)
	})
	return window[0].node
}

// PickManual 校验手动指定节点（必须为 enabled）
func (s *Recommender) PickManual(ctx context.Context, nodeID string) (*data.Node, error) {
	if nodeID == "" {
		return nil, ErrInvalidParam
	}
	return s.repo.FindEnabledByNodeID(ctx, nodeID)
}

// Score 暴露给测试
func (s *Recommender) Score(n *data.Node) float64 { return s.score(n) }

func (s *Recommender) score(n *data.Node) float64 {
	// CPU 子项：直接使用 agent 上报的闲置率（已是百分比 0~100）
	// 兼容路径：
	//   1) CPUIdlePct > 0 → 直接用（新 agent 路径）
	//   2) CPUIdlePct == 0 且 CPUUsed > 0 → 回退 1 - cpu_used/100（老 agent 兼容）
	//   3) 两者皆 0 → 视为"无数据"，cpuFree=1，避免新接入节点被打 0 分
	cpuFree := 1.0
	if n.CPUIdlePct > 0 {
		cpuFree = n.CPUIdlePct / 100.0
	} else if n.CPUUsed > 0 {
		cpuFree = 1.0 - float64(n.CPUUsed)/100.0
	}
	if cpuFree < 0 {
		cpuFree = 0
	}
	if cpuFree > 1 {
		cpuFree = 1
	}
	memFree := 1.0
	if n.MemTotal > 0 {
		memFree = 1.0 - float64(n.MemUsed)/float64(n.MemTotal)
		if memFree < 0 {
			memFree = 0
		}
	}
	taskFree := 1.0 / (1.0 + float64(n.RunningTasks))
	return s.WCPU*cpuFree + s.WMem*memFree + s.WTask*taskFree
}

// heartbeatPriorityPct 返回当前生效的心跳优先百分比，做范围裁剪 [0, 20]
func (s *Recommender) heartbeatPriorityPct() int32 {
	if s.cfg == nil {
		return 0
	}
	pct := s.cfg.HeartbeatPriorityPct(context.Background())
	if pct < 0 {
		return 0
	}
	if pct > 20 {
		return 20
	}
	return pct
}

type nodeScore struct {
	node  *data.Node
	score float64
}
