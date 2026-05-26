package biz

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// alertCapture 收集 Trigger 出来的告警事件，方便断言
type alertCapture struct {
	mu     sync.Mutex
	alerts []*Alert
}

func (c *alertCapture) trigger(_ context.Context, a *Alert) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.alerts = append(c.alerts, a)
	return nil
}

func (c *alertCapture) snapshot() []*Alert {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Alert, len(c.alerts))
	copy(out, c.alerts)
	return out
}

// 辅助：构造带告警捕获 + 真实 callback dispatcher（带 repo）的 TaskUsecase
func newTaskUCWithAlert(t *testing.T) (*TaskUsecase, *data.NodeRepo, *data.TaskRepo, *alertCapture, *data.CallbackLogRepo) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	nodeRepo := data.NewNodeRepo(d)
	taskRepo := data.NewTaskRepo(d)
	runRepo := data.NewTaskRunRepo(d)
	cbRepo := data.NewCallbackLogRepo(d)
	rec := audit.New(data.NewAuditRepo(d))
	recommender := NewRecommender(nodeRepo, nil)
	cap := &alertCapture{}
	cbDispatcher := NewCallbackDispatcher(cbRepo)
	uc := NewTaskUsecase(taskRepo, runRepo, nodeRepo, recommender, rec, cbDispatcher, cap.trigger, nil, nil, nil, nil)
	return uc, nodeRepo, taskRepo, cap, cbRepo
}

// TC-Task-Dispatch-001: 节点离线后，scheduled 任务被回滚为 failed，并触发 task.dispatch_failed 告警
func TestTask_MarkDispatchFailedForNode_Basic(t *testing.T) {
	uc, nodeRepo, taskRepo, cap, _ := newTaskUCWithAlert(t)
	enableNode(t, nodeRepo, "n1")

	// 创建 2 个 scheduled 任务
	tk1, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo a", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	require.NoError(t, err)
	tk2, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "b", Cmd: "echo b", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	require.NoError(t, err)
	require.Equal(t, data.TaskStateScheduled, tk1.State)
	require.Equal(t, data.TaskStateScheduled, tk2.State)

	// 模拟节点离线 → 触发清理
	failed, err := uc.MarkDispatchFailedForNode(context.Background(), "n1", "node_offline:n1")
	require.NoError(t, err)
	assert.Len(t, failed, 2)

	// DB 状态：均推进到 failed + finished_at 已写
	got1, _ := taskRepo.FindByID(context.Background(), tk1.ID)
	got2, _ := taskRepo.FindByID(context.Background(), tk2.ID)
	assert.Equal(t, data.TaskStateFailed, got1.State)
	assert.Equal(t, data.TaskStateFailed, got2.State)
	assert.NotNil(t, got1.FinishedAt)
	assert.NotNil(t, got2.FinishedAt)
	assert.Equal(t, int32(-1), got1.ExitCode)

	// 告警：每个任务一条，事件类型为 task.dispatch_failed
	alerts := cap.snapshot()
	require.Len(t, alerts, 2)
	for _, a := range alerts {
		assert.Equal(t, data.AlertEventTaskDispatchFailed, a.EventType)
		assert.Contains(t, a.Title, "Task dispatch failed:")
		assert.Contains(t, a.Message, "reason=dispatch_failed")
		assert.Equal(t, "warn", a.Severity)
	}
}

// TC-Task-Dispatch-002: running 状态的任务不会被回滚（只动 scheduled）
func TestTask_MarkDispatchFailedForNode_SkipRunning(t *testing.T) {
	uc, nodeRepo, taskRepo, cap, _ := newTaskUCWithAlert(t)
	enableNode(t, nodeRepo, "n1")

	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	// 使其转为 running
	pending, err := uc.FetchPendingForNode(context.Background(), "n1", 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)

	failed, err := uc.MarkDispatchFailedForNode(context.Background(), "n1", "node_offline:n1")
	require.NoError(t, err)
	assert.Empty(t, failed)

	got, _ := taskRepo.FindByID(context.Background(), tk.ID)
	assert.Equal(t, data.TaskStateRunning, got.State)
	assert.Empty(t, cap.snapshot())
}

// TC-Task-Dispatch-003: 仅处理 scheduled_node_id 匹配的任务
func TestTask_MarkDispatchFailedForNode_ScopeByNode(t *testing.T) {
	uc, nodeRepo, taskRepo, _, _ := newTaskUCWithAlert(t)
	enableNode(t, nodeRepo, "n1")
	enableNode(t, nodeRepo, "n2")

	// 手动调度到 n2
	tkN2, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo", TargetMode: data.TargetModeManual, TargetNodeID: "n2", Operator: "u",
	})
	require.NoError(t, err)

	// 触发 n1 的清理 — 不应影响 n2 的任务
	failed, err := uc.MarkDispatchFailedForNode(context.Background(), "n1", "node_offline:n1")
	require.NoError(t, err)
	assert.Empty(t, failed)

	got, _ := taskRepo.FindByID(context.Background(), tkN2.ID)
	assert.Equal(t, data.TaskStateScheduled, got.State)
}

// TC-Task-Dispatch-004: dispatch_failed 触发终态回调（用 httptest 接收）
func TestTask_MarkDispatchFailedForNode_TriggersCallback(t *testing.T) {
	var got int32
	var lastBody atomic.Value // []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&got, 1)
		b, _ := io.ReadAll(r.Body)
		lastBody.Store(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	uc, nodeRepo, _, _, cbRepo := newTaskUCWithAlert(t)
	uc.SetAsyncSend(false) // 同步，便于断言
	enableNode(t, nodeRepo, "n1")

	tk, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "with-cb", Cmd: "echo", TargetMode: data.TargetModeAuto,
		Operator:    "u",
		CallbackURL: srv.URL + "/cb",
	})
	require.NoError(t, err)

	_, err = uc.MarkDispatchFailedForNode(context.Background(), "n1", "node_offline:n1")
	require.NoError(t, err)

	// 同步发送，已完成
	require.Equal(t, int32(1), atomic.LoadInt32(&got))
	body, _ := lastBody.Load().([]byte)
	require.NotEmpty(t, body)

	var p CallbackPayload
	require.NoError(t, json.Unmarshal(body, &p))
	assert.Equal(t, tk.TaskID, p.TaskID)
	assert.Equal(t, data.TaskStateFailed, p.State)
	assert.Equal(t, "n1", p.NodeID)

	// callback_log 表已落库一条 succeeded
	logs, err := cbRepo.ListByTask(context.Background(), tk.TaskID)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, data.CallbackSucceeded, logs[0].Status)

	// 防止 ListenAndServe 端口尚未关闭引起 race（保险）
	time.Sleep(10 * time.Millisecond)
}

// TC-Task-Dispatch-005: nodeID 为空 → 参数错误
func TestTask_MarkDispatchFailedForNode_EmptyNodeID(t *testing.T) {
	uc, _, _, _, _ := newTaskUCWithAlert(t)
	_, err := uc.MarkDispatchFailedForNode(context.Background(), "", "x")
	assert.ErrorIs(t, err, ErrInvalidParam)
}

// TC-Task-Dispatch-006: 普通 task.failed（来自 ReportRunResult）不应被识别为 dispatch_failed
func TestTask_FireSideEffects_NormalFailed_NotDispatchFailed(t *testing.T) {
	uc, nodeRepo, _, cap, _ := newTaskUCWithAlert(t)
	enableNode(t, nodeRepo, "n1")
	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	pending, _ := uc.FetchPendingForNode(context.Background(), "n1", 10)
	require.Len(t, pending, 1)

	// agent 上报 failed 终态
	require.NoError(t, uc.ReportRunResult(context.Background(), pending[0].RunID, &TaskExecResult{
		TaskID: tk.TaskID, NodeID: "n1", State: data.TaskStateFailed, ExitCode: 2,
	}))

	alerts := cap.snapshot()
	require.Len(t, alerts, 1)
	assert.Equal(t, data.AlertEventTaskFailed, alerts[0].EventType)
	assert.True(t, strings.HasPrefix(alerts[0].Title, "Task failed:"))
}
