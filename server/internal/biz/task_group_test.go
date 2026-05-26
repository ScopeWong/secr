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

// TestClampLimit 任务组级资源钳制规则
func TestClampLimit(t *testing.T) {
	cases := []struct {
		name        string
		taskCPU     int32
		taskMem     int32
		groupCPU    int32
		groupMem    int32
		wantCPU     int32
		wantMem     int32
	}{
		{"both unlimited", 0, 0, 0, 0, 0, 0},
		{"task only", 80, 512, 0, 0, 80, 512},
		{"group only", 0, 0, 20, 128, 20, 128},
		{"task larger than group", 80, 512, 20, 128, 20, 128},
		{"task smaller than group", 10, 64, 50, 256, 10, 64},
		{"mixed", 80, 64, 20, 0, 20, 64},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cpu, mem := ClampTaskLimits(c.taskCPU, c.taskMem, c.groupCPU, c.groupMem)
			assert.Equal(t, c.wantCPU, cpu)
			assert.Equal(t, c.wantMem, mem)
		})
	}
}

// newTGTestUC 构造 TaskGroupUsecase + 必要依赖
func newTGTestUC(t *testing.T) (*TaskGroupUsecase, *TaskUsecase, *data.NodeRepo, *data.TaskRepo) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	nodeRepo := data.NewNodeRepo(d)
	taskRepo := data.NewTaskRepo(d)
	runRepo := data.NewTaskRunRepo(d)
	tgRepo := data.NewTaskGroupRepo(d)
	rec := audit.New(data.NewAuditRepo(d))
	recommender := NewRecommender(nodeRepo, nil)
	// 解环装配（与 wire 等价）：先构造 TaskUsecase（groupGW=nil）→ 构造 TaskGroupUsecase
	// （以 taskUC 作为 TaskScheduler）→ 回填 groupGW
	taskUC := NewTaskUsecase(taskRepo, runRepo, nodeRepo, recommender, rec, nil, nil, nil, nil, nil, nil)
	tgUC := NewTaskGroupUsecase(tgRepo, taskRepo, nodeRepo, taskUC, rec)
	taskUC.SetGroupGateway(tgUC)
	return tgUC, taskUC, nodeRepo, taskRepo
}

// TestMaybeFinalize_AllSucceeded 全部成功 → succeeded
func TestMaybeFinalize_AllSucceeded(t *testing.T) {
	tgUC, _, _, taskRepo := newTGTestUC(t)
	ctx := context.Background()

	// 直接构造一个 submitted 的任务组 + 2 个 succeeded 子任务
	g, err := tgUC.Create(ctx, &CreateTaskGroupReq{Name: "g", Operator: "op"})
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, tgUC.groups.Update(ctx, g.ID, map[string]any{
		"state":        data.TaskGroupStateSubmitted,
		"submitted_at": &now,
	}))
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateSucceeded)
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateSucceeded)

	tgUC.MaybeFinalize(ctx, g.ID)

	got, err := tgUC.FindByID(ctx, g.ID)
	require.NoError(t, err)
	assert.Equal(t, data.TaskGroupStateSucceeded, got.State)
	assert.NotNil(t, got.FinishedAt)
}

// TestMaybeFinalize_AllFailed 全部失败 → failed
func TestMaybeFinalize_AllFailed(t *testing.T) {
	tgUC, _, _, taskRepo := newTGTestUC(t)
	ctx := context.Background()
	g, err := tgUC.Create(ctx, &CreateTaskGroupReq{Name: "g", Operator: "op"})
	require.NoError(t, err)
	now := time.Now()
	_ = tgUC.groups.Update(ctx, g.ID, map[string]any{
		"state": data.TaskGroupStateSubmitted, "submitted_at": &now,
	})
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateFailed)
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateTimeout)

	tgUC.MaybeFinalize(ctx, g.ID)
	got, _ := tgUC.FindByID(ctx, g.ID)
	assert.Equal(t, data.TaskGroupStateFailed, got.State)
}

// TestMaybeFinalize_Partial 部分成功 → partial_succeeded
func TestMaybeFinalize_Partial(t *testing.T) {
	tgUC, _, _, taskRepo := newTGTestUC(t)
	ctx := context.Background()
	g, err := tgUC.Create(ctx, &CreateTaskGroupReq{Name: "g", Operator: "op"})
	require.NoError(t, err)
	now := time.Now()
	_ = tgUC.groups.Update(ctx, g.ID, map[string]any{
		"state": data.TaskGroupStateSubmitted, "submitted_at": &now,
	})
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateSucceeded)
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateFailed)

	tgUC.MaybeFinalize(ctx, g.ID)
	got, _ := tgUC.FindByID(ctx, g.ID)
	assert.Equal(t, data.TaskGroupStatePartialSucceeded, got.State)
}

// TestMaybeFinalize_StillRunning 仍有未完成子任务时不推进
func TestMaybeFinalize_StillRunning(t *testing.T) {
	tgUC, _, _, taskRepo := newTGTestUC(t)
	ctx := context.Background()
	g, err := tgUC.Create(ctx, &CreateTaskGroupReq{Name: "g", Operator: "op"})
	require.NoError(t, err)
	now := time.Now()
	_ = tgUC.groups.Update(ctx, g.ID, map[string]any{
		"state": data.TaskGroupStateSubmitted, "submitted_at": &now,
	})
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateSucceeded)
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateRunning)

	tgUC.MaybeFinalize(ctx, g.ID)
	got, _ := tgUC.FindByID(ctx, g.ID)
	assert.Equal(t, data.TaskGroupStateSubmitted, got.State)
}

// TestMaybeFinalize_OnlyDraft 只有 draft 子任务（极端情况：组提交后一个都没成功调度）→ 不推进
func TestMaybeFinalize_OnlyDraft(t *testing.T) {
	tgUC, _, _, taskRepo := newTGTestUC(t)
	ctx := context.Background()
	g, err := tgUC.Create(ctx, &CreateTaskGroupReq{Name: "g", Operator: "op"})
	require.NoError(t, err)
	now := time.Now()
	_ = tgUC.groups.Update(ctx, g.ID, map[string]any{
		"state": data.TaskGroupStateSubmitted, "submitted_at": &now,
	})
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateDraft)

	tgUC.MaybeFinalize(ctx, g.ID)
	got, _ := tgUC.FindByID(ctx, g.ID)
	assert.Equal(t, data.TaskGroupStateSubmitted, got.State)
}

// TestUpdateRejectedAfterTerminal 终态组拒绝编辑/删除
func TestUpdateRejectedAfterTerminal(t *testing.T) {
	tgUC, _, _, taskRepo := newTGTestUC(t)
	ctx := context.Background()
	g, err := tgUC.Create(ctx, &CreateTaskGroupReq{Name: "g", Operator: "op"})
	require.NoError(t, err)
	now := time.Now()
	_ = tgUC.groups.Update(ctx, g.ID, map[string]any{
		"state": data.TaskGroupStateSubmitted, "submitted_at": &now,
	})
	mustCreateTask(t, taskRepo, g.ID, data.TaskStateSucceeded)
	tgUC.MaybeFinalize(ctx, g.ID)

	cpu := int32(50)
	err = tgUC.Update(ctx, &UpdateTaskGroupReq{ID: g.ID, CPULimit: &cpu, Operator: "op"})
	assert.ErrorIs(t, err, ErrTaskGroupInvalidState)
	err = tgUC.Delete(ctx, g.ID, "op")
	assert.ErrorIs(t, err, ErrTaskGroupInvalidState)
}

func mustCreateTask(t *testing.T, repo *data.TaskRepo, groupID int64, state string) *data.Task {
	t.Helper()
	now := time.Now()
	tk := &data.Task{
		TaskID:    "task-" + state + "-" + time.Now().Format("150405.000000000"),
		Name:      "n",
		Cmd:       "echo",
		GroupID:   groupID,
		State:     state,
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, repo.Create(context.Background(), tk))
	return tk
}
