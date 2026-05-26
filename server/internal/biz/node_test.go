package biz

import (
	"context"
	"testing"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// helper：构建一套全新的内存 DB + uc
func newTestUC(t *testing.T) (*NodeUsecase, *data.NodeRepo, *data.Data) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	repo := data.NewNodeRepo(d)
	ar := audit.New(data.NewAuditRepo(d))
	uc := NewNodeUsecase(repo, ar, nil, nil)
	return uc, repo, d
}

// TC-Node-001: 首次注册 → 待注册 + 审计
func TestRegister_FirstTime(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	res, err := uc.Register(context.Background(), &RegisterRequest{
		IP: "10.0.0.1", Hostname: "h-1",
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.IsNew)
	assert.NotEmpty(t, res.Node.NodeID)
	assert.Equal(t, data.NodeStatusPending, res.Node.Status)

	// 持久化校验
	got, err := repo.FindByNodeID(context.Background(), res.Node.NodeID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "10.0.0.1", got.IP)
}

// TC-Node-002: 重复注册（幂等） → 不变更状态，仅更新基本信息
func TestRegister_Idempotent(t *testing.T) {
	uc, _, _ := newTestUC(t)
	r1, err := uc.Register(context.Background(), &RegisterRequest{
		NodeID: "node-fixed", IP: "10.0.0.1", Hostname: "h-1",
	})
	require.NoError(t, err)
	// 先把它设置为启用
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r1.Node.NodeID, nil))

	r2, err := uc.Register(context.Background(), &RegisterRequest{
		NodeID: "node-fixed", IP: "10.0.0.2", Hostname: "h-2",
	})
	require.NoError(t, err)
	assert.False(t, r2.IsNew)
	assert.Equal(t, "10.0.0.2", r2.Node.IP)
	assert.Equal(t, data.NodeStatusEnabled, r2.Node.Status, "重复注册不能改变 enabled 状态")
}

// TC-Node-002b: 同一 IP 多次"无 node_id"注册（模拟 Agent 丢失 state_file 反复重启）
// → 应复用首次的 node_id，nodes 表只保留一条记录
func TestRegister_ReuseByIP_WhenNodeIDEmpty(t *testing.T) {
	uc, repo, d := newTestUC(t)
	ctx := context.Background()

	// 第 1 次：node_id 为空 → 新建
	r1, err := uc.Register(ctx, &RegisterRequest{IP: "10.0.0.1", Hostname: "h-1"})
	require.NoError(t, err)
	require.True(t, r1.IsNew)
	require.NotEmpty(t, r1.Node.NodeID)
	firstID := r1.Node.NodeID

	// 通过 env_check 让其变 enabled
	require.NoError(t, uc.FinishEnvCheck(ctx, firstID, nil))

	// 第 2 次：node_id 仍为空（state_file 丢失）→ 应复用同一条
	r2, err := uc.Register(ctx, &RegisterRequest{IP: "10.0.0.1", Hostname: "h-1-renamed"})
	require.NoError(t, err)
	assert.False(t, r2.IsNew, "同 IP 重新注册不应被视为新节点")
	assert.Equal(t, firstID, r2.Node.NodeID, "应复用首次分配的 node_id")
	assert.Equal(t, "h-1-renamed", r2.Node.Hostname, "应同步更新 hostname")
	assert.Equal(t, data.NodeStatusEnabled, r2.Node.Status, "复用时不应回退 enabled 状态")

	// 第 3 次：再来一次，依然复用
	r3, err := uc.Register(ctx, &RegisterRequest{IP: "10.0.0.1", Hostname: "h-1-again"})
	require.NoError(t, err)
	assert.False(t, r3.IsNew)
	assert.Equal(t, firstID, r3.Node.NodeID)

	// 表里同 IP 仅 1 条记录
	var cnt int64
	require.NoError(t, d.DB.Model(&data.Node{}).Where("ip = ?", "10.0.0.1").Count(&cnt).Error)
	assert.Equal(t, int64(1), cnt, "同一 IP 不应堆积多条记录")

	// 不同 IP 仍正常新建
	r4, err := uc.Register(ctx, &RegisterRequest{IP: "10.0.0.2", Hostname: "h-2"})
	require.NoError(t, err)
	assert.True(t, r4.IsNew)
	assert.NotEqual(t, firstID, r4.Node.NodeID)

	// 模拟该 IP 经历过多次启停（DB 中残留多条历史记录的极端场景）：
	// 先手动插入一条"旧"记录，再发起注册，应复用 last_heartbeat_at 最近的一条。
	older := &data.Node{
		NodeID:          "node-stale-old",
		IP:              "10.0.0.3",
		Hostname:        "stale",
		Status:          data.NodeStatusOffline,
		LastHeartbeatAt: time.Now().Add(-2 * time.Hour),
	}
	require.NoError(t, repo.Create(ctx, older))
	newer := &data.Node{
		NodeID:          "node-stale-new",
		IP:              "10.0.0.3",
		Hostname:        "stale",
		Status:          data.NodeStatusOffline,
		LastHeartbeatAt: time.Now().Add(-10 * time.Minute),
	}
	require.NoError(t, repo.Create(ctx, newer))

	r5, err := uc.Register(ctx, &RegisterRequest{IP: "10.0.0.3", Hostname: "stale"})
	require.NoError(t, err)
	assert.False(t, r5.IsNew)
	assert.Equal(t, "node-stale-new", r5.Node.NodeID, "应复用最近心跳的那条")
	// PR-Subscribe：Register 不再自动 offline → enabled 恢复，节点真正"启用"的
	// 唯一入口收敛到 Subscribe 流建立（NodeUsecase.MarkOnline）。
	assert.Equal(t, data.NodeStatusOffline, r5.Node.Status, "Register 不应改变状态，offline 应保持")
}

// TC-Node-003: 注册参数缺失
func TestRegister_InvalidParam(t *testing.T) {
	uc, _, _ := newTestUC(t)
	_, err := uc.Register(context.Background(), &RegisterRequest{IP: ""})
	assert.ErrorIs(t, err, ErrInvalidParam)
	_, err = uc.Register(context.Background(), nil)
	assert.ErrorIs(t, err, ErrInvalidParam)
}

// TC-Node-004: 环境检查通过 → 启用
func TestFinishEnvCheck_OK(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))
	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusEnabled, got.Status)
}

// TC-Node-005: 环境缺失 → 自动禁用并记录原因
func TestFinishEnvCheck_Missing(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, []string{"python3"}))
	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusDisabled, got.Status)
	assert.Contains(t, got.DisableReason, "env_missing")
	assert.Contains(t, got.DisableReason, "python3")
}

// TC-Node-006: 心跳更新资源
func TestHeartbeat_UpdateResources(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))

	err := uc.Heartbeat(context.Background(), &HeartbeatRequest{
		NodeID: r.Node.NodeID, IP: "1.1.1.1",
		CPU: CPUInfo{Total: 8, UsedPct: 30},
		Mem: MemInfo{Total: 16, Used: 4}, // GB
	})
	require.NoError(t, err)

	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, int32(8), got.CPUTotal)
	assert.Equal(t, int32(30), got.CPUUsed)
}

// TC-Node-007: 心跳找不到节点
func TestHeartbeat_NodeNotFound(t *testing.T) {
	uc, _, _ := newTestUC(t)
	err := uc.Heartbeat(context.Background(), &HeartbeatRequest{NodeID: "nope"})
	assert.ErrorIs(t, err, ErrNodeNotFound)
}

// TC-Node-008: 离线 → 心跳不再恢复；MarkOnline（Subscribe 建立）才是唯一启用入口。
//
// PR-Subscribe 改造：心跳/注册不再自动把节点拉回 enabled。流式上线由 server 端
// AgentService.Subscribe handler 调用 NodeUsecase.MarkOnline 触发。
func TestHeartbeat_RecoverFromOffline(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))

	// 手动置为离线
	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	require.NoError(t, repo.UpdateStatus(context.Background(), got.ID, data.NodeStatusOffline, ""))

	// PR-Subscribe：心跳不应触发恢复，节点保持 offline
	err := uc.Heartbeat(context.Background(), &HeartbeatRequest{NodeID: r.Node.NodeID, IP: "1.1.1.1"})
	require.NoError(t, err)
	got, _ = repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusOffline, got.Status, "Heartbeat 不应自动恢复 offline → enabled")

	// PR-Subscribe：MarkOnline（Subscribe 流建立）才能拉回 enabled
	require.NoError(t, uc.MarkOnline(context.Background(), r.Node.NodeID))
	got, _ = repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusEnabled, got.Status, "MarkOnline 应把 offline 节点拉回 enabled")
}

// TC-Node-009: 禁用必须带原因
func TestDisable_RequireReason(t *testing.T) {
	uc, _, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))

	got := r.Node
	err := uc.Disable(context.Background(), got.ID, "alice", "")
	assert.ErrorIs(t, err, ErrDisableReasonRequired)
}

// TC-Node-010: 禁用 → 启用 → 重复启用错误
func TestEnableDisable_StateMachine(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))

	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	require.NoError(t, uc.Disable(context.Background(), got.ID, "alice", "维护"))
	got, _ = repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusDisabled, got.Status)
	assert.Equal(t, "维护", got.DisableReason)

	// 再次禁用 → 错误
	err := uc.Disable(context.Background(), got.ID, "alice", "again")
	assert.ErrorIs(t, err, ErrNodeAlreadyDisabled)

	// 启用 → ok
	require.NoError(t, uc.Enable(context.Background(), got.ID, "alice"))
	got, _ = repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusEnabled, got.Status)

	// 重复启用 → 错误
	err = uc.Enable(context.Background(), got.ID, "alice")
	assert.ErrorIs(t, err, ErrNodeAlreadyEnabled)
}

// TC-Node-011: 删除（有运行任务时拒绝）
func TestDelete_HasRunningTasks(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))

	// 直接通过 repo 设置 running_tasks
	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	require.NoError(t, repo.UpdateHeartbeat(context.Background(), got.NodeID, map[string]any{"running_tasks": 3}))

	err := uc.Delete(context.Background(), got.ID, "alice")
	assert.ErrorIs(t, err, ErrNodeHasRunningTasks)

	// 清零后可删除
	require.NoError(t, repo.UpdateHeartbeat(context.Background(), got.NodeID, map[string]any{"running_tasks": 0}))
	require.NoError(t, uc.Delete(context.Background(), got.ID, "alice"))
}

// TC-Node-012: 列表分页 + 关键字
func TestList_PaginateAndFilter(t *testing.T) {
	uc, _, _ := newTestUC(t)
	for i := 0; i < 12; i++ {
		_, _ = uc.Register(context.Background(), &RegisterRequest{IP: "10.0.0." + itoa(i+1), Hostname: "h-" + itoa(i+1)})
	}
	list, total, err := uc.List(context.Background(), data.ListFilter{Page: 1, Size: 5})
	require.NoError(t, err)
	assert.Equal(t, int64(12), total)
	assert.Len(t, list, 5)

	list, total, err = uc.List(context.Background(), data.ListFilter{Keyword: "10.0.0.1"})
	require.NoError(t, err)
	// 命中 10.0.0.1 / 10.0.0.10 / 10.0.0.11 / 10.0.0.12
	assert.Equal(t, int64(4), total)
	assert.NotEmpty(t, list)
}

// TC-Node-013: SweepOffline 把超时的启用节点置离线
func TestSweepOffline(t *testing.T) {
	uc, repo, _ := newTestUC(t)
	r, _ := uc.Register(context.Background(), &RegisterRequest{IP: "1.1.1.1"})
	require.NoError(t, uc.FinishEnvCheck(context.Background(), r.Node.NodeID, nil))

	// 手动把心跳调老
	got, _ := repo.FindByNodeID(context.Background(), r.Node.NodeID)
	require.NoError(t, repo.UpdateHeartbeat(context.Background(), got.NodeID, map[string]any{
		"last_heartbeat_at": time.Now().Add(-5 * time.Minute),
	}))

	nodes, err := uc.SweepOffline(context.Background(), 60*time.Second)
	require.NoError(t, err)
	var found bool
	for _, n := range nodes {
		if n.ID == got.ID {
			found = true
			break
		}
	}
	assert.True(t, found, "expected sweeped node ID %d in result", got.ID)
	got, _ = repo.FindByNodeID(context.Background(), r.Node.NodeID)
	assert.Equal(t, data.NodeStatusOffline, got.Status)
}

// itoa 不依赖 strconv 也不依赖 fmt（避免引入额外）
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := [20]byte{}
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
