package audit

import (
	"context"
	"encoding/json"

	"github.com/secr/server/internal/data"
)

// SwitchProvider 仅暴露"审计开关"的最小接口。
//
// 由 biz.GlobalConfigUsecase 隐式实现（已有 AuditEnabled(ctx) bool 方法），
// 通过 wire 注入到 Recorder，避免 audit 子包反向依赖 biz。
//
// 关闭后 Record 直接 noop（return nil），跳过 DB 写入与 JSON 序列化开销。
//
// 为兼容 wire 装配早期 / 测试场景，cfg 字段允许为 nil；nil 时按"默认开启"处理。
type SwitchProvider interface {
	AuditEnabled(ctx context.Context) bool
}

// ProvideAuditRecorder 审计日志 把 *data.AuditRepo 包装为 *audit.Recorder。
//
// 放在 main 包：audit 包独立、不引 wire；此 provider 仅用于 wire 装配。
// 这里不直接注入 SwitchProvider，是为了解开
//
//	GlobalConfigUsecase → Recorder → SwitchProvider(=GlobalConfigUsecase) 循环。
//
// wire injector 装配完 *GlobalConfigUsecase 后调用 recorder.SetSwitchProvider(gcUC)
// 完成闭环。
func ProvideAuditRecorder(repo *data.AuditRepo) *Recorder {
	return New(repo)
}

// Recorder 审计日志记录器
type Recorder struct {
	repo *data.AuditRepo
	cfg  SwitchProvider // M8.4：nil 时按"始终开启"
}

// New 构造一个 Recorder。
//
// cfg 为可变参（0 或 1 个）：
//   - 不传 / 传 nil：Record 始终落库，与 M8.4 之前行为一致（测试场景常用）
//   - 传非 nil（如 *biz.GlobalConfigUsecase）：Record 根据 AuditEnabled(ctx) 决定是否短路
//
// 采用可变参签名而不是必填参数，是为了让现有 audit.New(repo) 单参调用方
// （主要是各 *_test.go）无需修改即可继续工作。
//
// 也可在构造后通过 SetSwitchProvider 后置注入，用于解决 wire 装配期的
// "GlobalConfigUsecase ↔ Recorder 互相依赖"循环。
func New(repo *data.AuditRepo, cfg ...SwitchProvider) *Recorder {
	r := &Recorder{repo: repo}
	if len(cfg) > 0 {
		r.cfg = cfg[0]
	}
	return r
}

// SetSwitchProvider 后置注入审计开关源。
//
// 必要性：*biz.GlobalConfigUsecase 构造时需要 *Recorder，导致 wire 装配链上
// 无法在 Recorder 构造期就拿到 GlobalConfigUsecase；故在 wire injector 装配
// 完 GCUC 之后，调用 SetSwitchProvider 完成闭环注入。允许多次调用，
// 最后一次生效。p==nil 时清空注入，Record 退化为始终落库。
func (r *Recorder) SetSwitchProvider(p SwitchProvider) {
	if r == nil {
		return
	}
	r.cfg = p
}

// 常量动作
const (
	ActionRegister   = "register"
	ActionEnable     = "enable"
	ActionDisable    = "disable"
	ActionDelete     = "delete"
	ActionWSToggle   = "ws_toggle" // 节点 WebSocket 终端开关
	ActionTaskCreate = "task_create"
	ActionTaskCancel = "task_cancel"
	ActionTaskRerun  = "task_rerun"
	// ActionTaskSuspend / ActionTaskResume 实例挂起与恢复（Agent SIGSTOP / SIGCONT）。
	ActionTaskSuspend = "task_suspend"
	ActionTaskResume  = "task_resume"
	// ActionTaskKill 终止任务进程（SIGTERM / SIGKILL，按控制级别）。
	ActionTaskKill           = "task_kill"
	ActionTaskFinish         = "task_finish"
	ActionTaskCallback       = "task_callback"
	ActionConfigUpdate       = "config_update"
	ActionAlertChannelCreate = "alert_channel_create"
	ActionAlertChannelUpdate = "alert_channel_update"
	ActionAlertChannelDelete = "alert_channel_delete"
	ActionAlertTrigger       = "alert_trigger"
	ActionClusterTaskSubmit  = "cluster_task_submit"
	ActionCallbackHookCreate = "callback_hook_create"
	ActionCallbackHookUpdate = "callback_hook_update"
	ActionCallbackHookDelete = "callback_hook_delete"
)

const (
	TargetNode         = "node"
	TargetTask         = "task"
	TargetConfig       = "config"
	TargetAlertChannel = "alert_channel"
	TargetAlertEvent   = "alert_event"
	TargetTaskGroup    = "task_group"
	TargetClusterTask  = "cluster_task"
	TargetCallbackHook = "callback_hook"
)

// Record 写一条审计日志
//
// M8.4：cfg 非 nil 且 AuditEnabled(ctx)==false 时直接 noop 返回 nil，
// 跳过 JSON 序列化与 DB 写入。
func (r *Recorder) Record(ctx context.Context, operator, action, targetType, targetID string, detail any) error {
	if r.cfg != nil && !r.cfg.AuditEnabled(ctx) {
		return nil
	}
	var detailStr string
	if detail != nil {
		b, _ := json.Marshal(detail)
		detailStr = string(b)
	}
	return r.repo.Create(ctx, &data.AuditLog{
		Operator:   operator,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Detail:     detailStr,
	})
}
