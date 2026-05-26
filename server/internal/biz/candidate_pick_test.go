package biz

import (
	"context"
	"testing"
	"time"

	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubConfig 仅用于 candidate_pick 单测：覆盖 HeartbeatPriorityPct 行为，
// 其它方法返回零值以满足 ConfigProvider 接口。
type stubConfig struct {
	pct int32
}

func (s *stubConfig) EnvCheckCmds(ctx context.Context) []string         { return nil }
func (s *stubConfig) HeartbeatPriorityPct(ctx context.Context) int32    { return s.pct }
func (s *stubConfig) NodeDisableAfterSeconds(ctx context.Context) int32 { return 0 }
func (s *stubConfig) TaskMetadataMaxBytes(ctx context.Context) int32    { return 0 }
func (s *stubConfig) AgentRuntimeSnapshot(ctx context.Context) (*AgentRuntimeSnapshot, error) {
	return nil, nil
}
func (s *stubConfig) Get(ctx context.Context) (*GlobalConfigSnapshot, error) { return nil, nil }

// M8.4：GlobalConfigProvider 接口新增的开关方法，测试桩默认返回 true。
func (s *stubConfig) AuditEnabled(ctx context.Context) bool { return true }
func (s *stubConfig) AlertEnabled(ctx context.Context) bool { return true }

// helper：建一组节点（已 enabled）
func mkNode(t *testing.T, repo *data.NodeRepo, nodeID string, cpuUsed int32, memUsed, memTotal int64, runningTasks int32) *data.Node {
	t.Helper()
	n := &data.Node{
		NodeID:       nodeID,
		IP:           "1.1.1." + nodeID,
		Hostname:     nodeID,
		Status:       data.NodeStatusEnabled,
		CPUTotal:     8,
		CPUUsed:      cpuUsed,
		MemTotal:     memTotal,
		MemUsed:      memUsed,
		RunningTasks: runningTasks,
	}
	require.NoError(t, repo.Create(context.Background(), n))
	return n
}

// TC-Sched-001: 空节点池 → 返回 nil
func TestRecommender_NoNodes(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	s := NewRecommender(repo, nil)
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	assert.Nil(t, picked)
}

// TC-Sched-002: 自动调度选 CPU/MEM/任务最低（综合得分最高）
func TestRecommender_PickAuto_BestScore(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	mkNode(t, repo, "n1", 80, 12<<30, 16<<30, 5) // 高负载
	mkNode(t, repo, "n2", 10, 2<<30, 16<<30, 0)  // 低负载（应胜出）
	mkNode(t, repo, "n3", 50, 8<<30, 16<<30, 2)
	s := NewRecommender(repo, nil)
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	require.NotNil(t, picked)
	assert.Equal(t, "n2", picked.NodeID)
}

// TC-Sched-003: 仅有禁用节点 → nil
func TestRecommender_OnlyDisabled(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	n := &data.Node{NodeID: "x", Status: data.NodeStatusDisabled}
	require.NoError(t, repo.Create(context.Background(), n))
	s := NewRecommender(repo, nil)
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	assert.Nil(t, picked)
}

// TC-Sched-004: 手动指定存在但已禁用 → nil
func TestRecommender_PickManual_Disabled(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	n := &data.Node{NodeID: "n-dis", Status: data.NodeStatusDisabled}
	require.NoError(t, repo.Create(context.Background(), n))
	s := NewRecommender(repo, nil)
	picked, err := s.PickManual(context.Background(), "n-dis")
	require.NoError(t, err)
	assert.Nil(t, picked)
}

// TC-Sched-005: 手动指定不存在 → nil
func TestRecommender_PickManual_NotFound(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	s := NewRecommender(repo, nil)
	picked, err := s.PickManual(context.Background(), "missing")
	require.NoError(t, err)
	assert.Nil(t, picked)
}

// TC-Sched-006: tie-breaker：得分相同时，running_tasks 少者优先
func TestRecommender_TieBreakByRunningTasks(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	// 两个节点资源完全相同，仅 running_tasks 不同
	mkNode(t, repo, "a", 30, 4<<30, 16<<30, 5)
	mkNode(t, repo, "b", 30, 4<<30, 16<<30, 1)
	s := NewRecommender(repo, nil)
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "b", picked.NodeID)
}

// TC-Sched-007: 评分公式校验
func TestRecommender_ScoreMonotonic(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	s := NewRecommender(repo, nil)
	low := &data.Node{CPUUsed: 10, MemTotal: 100, MemUsed: 10, RunningTasks: 0}
	high := &data.Node{CPUUsed: 90, MemTotal: 100, MemUsed: 90, RunningTasks: 10}
	assert.Greater(t, s.Score(low), s.Score(high))
}

// helper：建带心跳时间的节点
func mkNodeHB(t *testing.T, repo *data.NodeRepo, nodeID string, cpuUsed int32, memUsed, memTotal int64, runningTasks int32, hb time.Time) *data.Node {
	t.Helper()
	n := &data.Node{
		NodeID:          nodeID,
		IP:              "2.2.2." + nodeID,
		Hostname:        nodeID,
		Status:          data.NodeStatusEnabled,
		CPUTotal:        8,
		CPUUsed:         cpuUsed,
		MemTotal:        memTotal,
		MemUsed:         memUsed,
		RunningTasks:    runningTasks,
		LastHeartbeatAt: hb,
	}
	require.NoError(t, repo.Create(context.Background(), n))
	return n
}

// TC-Sched-008: 心跳优先未启用（pct=0）→ 仍按评分顺序
func TestRecommender_HeartbeatPriority_Disabled(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	now := time.Now()
	// best-score: hb-old；second: hb-new
	mkNodeHB(t, repo, "best", 10, 1<<30, 16<<30, 0, now.Add(-10*time.Minute))
	mkNodeHB(t, repo, "fresh", 12, 2<<30, 16<<30, 0, now)
	s := NewRecommender(repo, &stubConfig{pct: 0})
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	require.NotNil(t, picked)
	assert.Equal(t, "best", picked.NodeID)
}

// TC-Sched-009: 心跳优先启用，且评分相差在阈值内 → 选心跳更近者
func TestRecommender_HeartbeatPriority_PicksFreshWithinTolerance(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	now := time.Now()
	// 两节点评分非常接近（差 <5%），但 fresh 心跳更新
	mkNodeHB(t, repo, "best", 10, 1<<30, 16<<30, 0, now.Add(-10*time.Minute))
	mkNodeHB(t, repo, "fresh", 12, 2<<30, 16<<30, 0, now)
	s := NewRecommender(repo, &stubConfig{pct: 10}) // 10% 容忍
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	require.NotNil(t, picked)
	assert.Equal(t, "fresh", picked.NodeID)
}

// TC-Sched-010: 心跳优先启用，但评分差距超出阈值 → 仍取评分最优
func TestRecommender_HeartbeatPriority_OutOfTolerance(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	now := time.Now()
	// best 远优于 stale
	mkNodeHB(t, repo, "best", 5, 1<<30, 16<<30, 0, now.Add(-10*time.Minute))
	mkNodeHB(t, repo, "stale", 90, 14<<30, 16<<30, 8, now)
	s := NewRecommender(repo, &stubConfig{pct: 5}) // 5% 很严格
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	require.NotNil(t, picked)
	assert.Equal(t, "best", picked.NodeID)
}

// TC-Sched-011: pct 超过 20 → 自动裁剪到 20，不影响行为正确性
func TestRecommender_HeartbeatPriority_ClampUpper(t *testing.T) {
	d, _ := data.NewForTest()
	repo := data.NewNodeRepo(d)
	now := time.Now()
	mkNodeHB(t, repo, "best", 10, 1<<30, 16<<30, 0, now.Add(-time.Hour))
	mkNodeHB(t, repo, "fresh", 18, 3<<30, 16<<30, 0, now)
	s := NewRecommender(repo, &stubConfig{pct: 99}) // 会裁剪到 20
	picked, err := s.PickAuto(context.Background())
	require.NoError(t, err)
	require.NotNil(t, picked)
	assert.Equal(t, "fresh", picked.NodeID)
}
