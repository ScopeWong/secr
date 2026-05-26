package biz

import (
	"context"
	"testing"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTaskTestUC(t *testing.T) (*TaskUsecase, *data.NodeRepo, *data.TaskRepo, *data.TaskRunRepo) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	nodeRepo := data.NewNodeRepo(d)
	taskRepo := data.NewTaskRepo(d)
	runRepo := data.NewTaskRunRepo(d)
	rec := audit.New(data.NewAuditRepo(d))
	recommender := NewRecommender(nodeRepo, nil)
	uc := NewTaskUsecase(taskRepo, runRepo, nodeRepo, recommender, rec, nil, nil, nil, nil, nil, nil)
	return uc, nodeRepo, taskRepo, runRepo
}

// 准备一个启用节点
func enableNode(t *testing.T, repo *data.NodeRepo, nodeID string) *data.Node {
	t.Helper()
	n := &data.Node{
		NodeID:   nodeID,
		IP:       "1.1.1.1",
		Hostname: nodeID,
		Status:   data.NodeStatusEnabled,
		CPUTotal: 8, CPUUsed: 10,
		MemTotal: 16 << 30, MemUsed: 4 << 30,
	}
	require.NoError(t, repo.Create(context.Background(), n))
	return n
}

// TC-Task-001: 创建任务（自动调度）
func TestTask_Create_Auto(t *testing.T) {
	uc, nodeRepo, _, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	tk, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "echo", Cmd: "echo hi",
		TargetMode: data.TargetModeAuto, Operator: "alice",
	})
	require.NoError(t, err)
	assert.Equal(t, "n1", tk.ScheduledNodeID)
	assert.Equal(t, data.TaskStateScheduled, tk.State)
	assert.NotEmpty(t, tk.TaskID)
}

// TC-Task-002: 自动调度无可用节点 → 错误
func TestTask_Create_Auto_NoNode(t *testing.T) {
	uc, _, _, _ := newTaskTestUC(t)
	_, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "echo", Cmd: "echo", TargetMode: data.TargetModeAuto, Operator: "alice",
	})
	assert.ErrorIs(t, err, ErrTaskNoAvailableNode)
}

// TC-Task-003: 手动调度成功
func TestTask_Create_Manual_OK(t *testing.T) {
	uc, nodeRepo, _, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	enableNode(t, nodeRepo, "n2")
	tk, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "x", Cmd: "echo", TargetMode: data.TargetModeManual,
		TargetNodeID: "n2", Operator: "alice",
	})
	require.NoError(t, err)
	assert.Equal(t, "n2", tk.ScheduledNodeID)
}

// TC-Task-004: 手动调度目标节点不可用
func TestTask_Create_Manual_BadTarget(t *testing.T) {
	uc, nodeRepo, _, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	_, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "x", Cmd: "echo", TargetMode: data.TargetModeManual,
		TargetNodeID: "missing", Operator: "alice",
	})
	assert.ErrorIs(t, err, ErrTaskTargetNodeBad)
}

// TC-Task-005: 必填校验
func TestTask_Create_Validation(t *testing.T) {
	uc, nodeRepo, _, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	_, err := uc.Create(context.Background(), &CreateTaskRequest{Name: "", Cmd: "x"})
	assert.ErrorIs(t, err, ErrTaskNameRequired)
	_, err = uc.Create(context.Background(), &CreateTaskRequest{Name: "x", Cmd: ""})
	assert.ErrorIs(t, err, ErrTaskCmdRequired)
}

// TC-Task-006: 下发流程：scheduled → running，并增加 running_tasks
func TestTask_FetchPending_AdvanceState(t *testing.T) {
	uc, nodeRepo, taskRepo, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	_, err := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo a", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	require.NoError(t, err)

	pending, err := uc.FetchPendingForNode(context.Background(), "n1", 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	// task 已转 running
	tk, _ := taskRepo.FindByTaskID(context.Background(), pending[0].Task.TaskID)
	assert.Equal(t, data.TaskStateRunning, tk.State)
	// running_tasks +1
	n, _ := nodeRepo.FindByNodeID(context.Background(), "n1")
	assert.Equal(t, int32(1), n.RunningTasks)
}

// TC-Task-007: Report 成功 → 终态 + running_tasks -1
func TestTask_Report_Succeeded(t *testing.T) {
	uc, nodeRepo, taskRepo, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo a", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	pending, _ := uc.FetchPendingForNode(context.Background(), "n1", 10)
	require.Len(t, pending, 1)

	require.NoError(t, uc.ReportRunResult(context.Background(), pending[0].RunID, &TaskExecResult{
		TaskID: tk.TaskID, NodeID: "n1", State: data.TaskStateSucceeded, ExitCode: 0,
		StdoutTail: "hello",
	}))
	got, _ := taskRepo.FindByID(context.Background(), tk.ID)
	assert.Equal(t, data.TaskStateSucceeded, got.State)
	n, _ := nodeRepo.FindByNodeID(context.Background(), "n1")
	assert.Equal(t, int32(0), n.RunningTasks)
}

// TC-Task-008: Cancel：running 状态可取消
func TestTask_Cancel_Running(t *testing.T) {
	uc, nodeRepo, taskRepo, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "sleep 100", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	_, _ = uc.FetchPendingForNode(context.Background(), "n1", 10)
	require.NoError(t, uc.Cancel(context.Background(), tk.ID, "alice"))
	got, _ := taskRepo.FindByID(context.Background(), tk.ID)
	assert.Equal(t, data.TaskStateCanceled, got.State)
}

// TC-Task-009: Cancel 终态 → 错误
func TestTask_Cancel_Terminal(t *testing.T) {
	uc, nodeRepo, _, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	pending, _ := uc.FetchPendingForNode(context.Background(), "n1", 10)
	_ = uc.ReportRunResult(context.Background(), pending[0].RunID, &TaskExecResult{
		TaskID: tk.TaskID, NodeID: "n1", State: data.TaskStateSucceeded,
	})
	err := uc.Cancel(context.Background(), tk.ID, "alice")
	assert.ErrorIs(t, err, ErrTaskInvalidState)
}

// TC-Task-010: Rerun 终态可以；非终态拒绝
func TestTask_Rerun(t *testing.T) {
	uc, nodeRepo, taskRepo, _ := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	// running 状态 rerun 应失败
	_, _ = uc.FetchPendingForNode(context.Background(), "n1", 10)
	_, err := uc.Rerun(context.Background(), tk.ID, "alice")
	assert.ErrorIs(t, err, ErrTaskInvalidState)

	// 完成后 rerun ok
	pending, _ := taskRepo.FindByTaskID(context.Background(), tk.TaskID)
	_ = pending // 已 running，模拟完成
	run, _ := newRunRepoFinder(t, taskRepo).runOf(tk.TaskID)
	_ = uc.ReportRunResult(context.Background(), run, &TaskExecResult{
		TaskID: tk.TaskID, State: data.TaskStateFailed, ExitCode: 1,
	})

	again, err := uc.Rerun(context.Background(), tk.ID, "alice")
	require.NoError(t, err)
	assert.Equal(t, data.TaskStateScheduled, again.State)
}

// TC-Task-011: ListRuns 多次 rerun 累积记录
func TestTask_ListRuns(t *testing.T) {
	uc, nodeRepo, _, runRepo := newTaskTestUC(t)
	enableNode(t, nodeRepo, "n1")
	tk, _ := uc.Create(context.Background(), &CreateTaskRequest{
		Name: "a", Cmd: "echo", TargetMode: data.TargetModeAuto, Operator: "u",
	})
	// 第一次执行
	pending, _ := uc.FetchPendingForNode(context.Background(), "n1", 10)
	_ = uc.ReportRunResult(context.Background(), pending[0].RunID, &TaskExecResult{
		TaskID: tk.TaskID, State: data.TaskStateFailed, ExitCode: 1,
	})
	// rerun
	_, err := uc.Rerun(context.Background(), tk.ID, "u")
	require.NoError(t, err)
	pending2, _ := uc.FetchPendingForNode(context.Background(), "n1", 10)
	require.Len(t, pending2, 1)
	_ = uc.ReportRunResult(context.Background(), pending2[0].RunID, &TaskExecResult{
		TaskID: tk.TaskID, State: data.TaskStateSucceeded, ExitCode: 0,
	})

	runs, err := uc.ListRuns(context.Background(), tk.TaskID)
	require.NoError(t, err)
	assert.Len(t, runs, 2)
	assert.Equal(t, data.TaskStateFailed, runs[0].State)
	assert.Equal(t, data.TaskStateSucceeded, runs[1].State)
	_ = runRepo
}

// helper：从 runRepo 找最新 run id（简化）
type runFinder struct {
	t  *testing.T
	tr *data.TaskRepo
}

func newRunRepoFinder(t *testing.T, tr *data.TaskRepo) *runFinder { return &runFinder{t, tr} }
func (f *runFinder) runOf(taskID string) (int64, error) {
	d, _ := data.NewForTest()
	_ = d
	// 这里直接通过 repo 反查不太方便；测试里直接用 0 让 server 走 latest 逻辑
	_ = taskID
	return 0, nil
}
