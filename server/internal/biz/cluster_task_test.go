package biz

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubRunner 同步执行的安装 runner，模拟"分阶段上报进度"
type stubRunner struct {
	mu       sync.Mutex
	called   bool
	gotTaget InstallAgentTarget
	done     chan struct{} // 每次 Run 完后会被 close，便于测试同步等待
}

func newStubRunner() *stubRunner {
	return &stubRunner{done: make(chan struct{}, 1)}
}

func (s *stubRunner) Run(ctx context.Context, taskID int64, t *InstallAgentTarget,
	report func(status string, percent int32, line string)) {
	s.mu.Lock()
	s.called = true
	s.gotTaget = *t
	s.mu.Unlock()
	report(data.ClusterTaskStatusRunning, 20, "stub: started")
	report(data.ClusterTaskStatusRunning, 60, "stub: mid")
	report(data.ClusterTaskStatusSuccess, 100, "stub: done")
	// 非阻塞通知（缓冲 1）。测试可多次提交，需要消费方主动 reset
	select {
	case s.done <- struct{}{}:
	default:
	}
}

// wait 阻塞等待 Run 完成，超时 fail
func (s *stubRunner) wait(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(d):
		t.Fatalf("stub runner did not finish within %s", d)
	}
}

func newClusterTaskTestUC(t *testing.T) (*ClusterTaskUsecase, data.ClusterTaskRepo, *stubRunner) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	repo := data.NewClusterTaskRepo(d)
	rec := audit.New(data.NewAuditRepo(d))
	uc := NewClusterTaskUsecase(repo, rec, nil, nil)
	runner := newStubRunner()
	uc.SetRunner(runner)
	return uc, repo, runner
}

// TC-Cluster-001: 参数校验
func TestClusterTask_Submit_InvalidParam(t *testing.T) {
	uc, _, _ := newClusterTaskTestUC(t)
	_, err := uc.SubmitInstallAgent(context.Background(), nil, "alice")
	assert.ErrorIs(t, err, ErrClusterTaskInvalid)

	_, err = uc.SubmitInstallAgent(context.Background(), &InstallAgentTarget{
		Host: "", User: "root", Password: "x",
	}, "alice")
	assert.ErrorIs(t, err, ErrClusterTaskInvalid)

	_, err = uc.SubmitInstallAgent(context.Background(), &InstallAgentTarget{
		Host: "1.2.3.4", User: "root", // 缺鉴权
	}, "alice")
	assert.ErrorIs(t, err, ErrClusterTaskInvalid)
}

// TC-Cluster-002: 提交后立即返回 task_id；落库时 password 被抹掉
func TestClusterTask_Submit_RedactCredentials(t *testing.T) {
	uc, repo, runner := newClusterTaskTestUC(t)
	id, err := uc.SubmitInstallAgent(context.Background(), &InstallAgentTarget{
		Host: "10.0.0.1", User: "root", Password: "super-secret",
	}, "alice")
	require.NoError(t, err)
	require.Greater(t, id, int64(0))
	runner.wait(t, 2*time.Second)

	got, err := repo.FindByID(context.Background(), id)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, data.ClusterTaskKindInstallAgent, got.Kind)

	// target 中 password 必须被抹掉
	var persisted InstallAgentTarget
	require.NoError(t, json.Unmarshal([]byte(got.Target), &persisted))
	assert.Equal(t, "10.0.0.1", persisted.Host)
	assert.Equal(t, "***", persisted.Password)
	assert.NotEqual(t, "super-secret", persisted.Password)
}

// TC-Cluster-003: 异步 runner 真正被调用并完成；进度推进到 success/100
func TestClusterTask_Submit_AsyncRunnerInvoked(t *testing.T) {
	uc, repo, runner := newClusterTaskTestUC(t)
	id, err := uc.SubmitInstallAgent(context.Background(), &InstallAgentTarget{
		Host: "1.1.1.1", User: "root", Password: "p",
	}, "alice")
	require.NoError(t, err)
	runner.wait(t, 2*time.Second)

	got, err := repo.FindByID(context.Background(), id)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, runner.called)
	assert.Equal(t, "1.1.1.1", runner.gotTaget.Host)
	// runner 内部用的是带密的原始 target；不会被 redact 影响
	assert.Equal(t, "p", runner.gotTaget.Password)
	assert.Equal(t, data.ClusterTaskStatusSuccess, got.Status)
	assert.Equal(t, int32(100), got.Progress)
	assert.Contains(t, got.Log, "stub: done")
}

// TC-Cluster-004: List 过滤
func TestClusterTask_List_Filter(t *testing.T) {
	uc, _, runner := newClusterTaskTestUC(t)
	// 提交 2 个 install_agent
	for i := 0; i < 2; i++ {
		_, err := uc.SubmitInstallAgent(context.Background(), &InstallAgentTarget{
			Host: "h", User: "u", Password: "p",
		}, "alice")
		require.NoError(t, err)
		runner.wait(t, 2*time.Second)
	}

	list, total, err := uc.List(context.Background(),
		data.ClusterTaskKindInstallAgent, "", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, list, 2)

	// 用错误类型筛选 → 0（使用一个不存在的 kind 字符串）
	list2, total2, err := uc.List(context.Background(),
		"non_existent_kind_for_filter_test", "", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(0), total2)
	assert.Len(t, list2, 0)
}

// TC-Cluster-005: 默认端口 22；默认 install_dir
func TestClusterTask_Submit_Defaults(t *testing.T) {
	uc, repo, runner := newClusterTaskTestUC(t)
	id, err := uc.SubmitInstallAgent(context.Background(), &InstallAgentTarget{
		Host: "h", User: "u", Password: "p",
	}, "alice")
	require.NoError(t, err)
	runner.wait(t, 2*time.Second)
	got, _ := repo.FindByID(context.Background(), id)
	require.NotNil(t, got)
	assert.Equal(t, 22, runner.gotTaget.Port)
	assert.Equal(t, "/opt/secr-agent", runner.gotTaget.InstallDir)
}
