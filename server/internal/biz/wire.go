// Copyright (c) Secr.
//
// wire.go — biz 层 ProviderSet 声明（PR2）。
//
// 设计：
//   - 把全部 *Usecase 构造器纳入 ProviderSet，配套 wire.Bind 声明接口绑定，
//     使 wire 在装配时能自动注入跨用例依赖（ConfigProvider / NamespaceBindingProvider /
//     TaskScheduler）。
//   - GlobalConfigUsecase 的 3 个默认值参数（int32 / int32 / []string）通过强类型别名
//     避免与其它同型参数撞类型，这是 wire 推荐的"派生标量参数"做法。
//   - ClusterTaskUsecase 的 serverBaseURL 同样用强类型别名 ServerBaseURL 区分。
//   - TaskUsecase 在构造时 groupGW=nil（由 ProvideNilTaskGroupGateway 喂），
//     由 main 在 wire injector 末尾通过 (*TaskUsecase).SetGroupGateway 闭环。
//     这是消除 TaskUsecase ↔ TaskGroupUsecase 构造期循环的标准 post-wire wiring。
//   - alertFn AlertTrigger 由 ProvideAlertTrigger 从 *AlertUsecase.Trigger 提取。
package biz

import (
	"github.com/google/wire"
	"github.com/secr/server/internal/conf"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// =============================================================================
// 强类型别名：派生标量参数
//
// wire 按"类型"匹配 provider，多个 int32/string 参数会撞类型导致歧义。
// 用别名把"语义不同的同型参数"区分开来；所有 Provide* 由 main 侧从 *conf.Config 派生。
// =============================================================================

// DefaultReportInterval 心跳默认上报间隔（秒），来源 policy.cluster.default_report_interval。
type DefaultReportInterval int32

// DefaultDisableAfterSec 默认离线判定秒数，来源 policy.cluster.node_disable_after_seconds。
type DefaultDisableAfterSec int32

// DefaultEnvCheckCmds 默认 env_check 命令清单（NewGlobalConfigUsecase 兜底用）。
type DefaultEnvCheckCmds []string

// =============================================================================
// 适配 provider：把别名参数还原成具体类型再委托给原构造器
// =============================================================================

// ProvideGlobalConfigUsecase 把强类型别名 unwrap 后委托给 NewGlobalConfigUsecase。
func ProvideGlobalConfigUsecase(
	repo *data.GlobalConfigRepo,
	ar *audit.Recorder,
	cfg *conf.Config,
) *GlobalConfigUsecase {
	return NewGlobalConfigUsecase(repo, ar, cfg)
}

// ProvideClusterTaskUsecase 把 ServerBaseURL 别名 unwrap 后委托给 NewClusterTaskUsecase。
func ProvideClusterTaskUsecase(
	repo data.ClusterTaskRepo,
	rec *audit.Recorder,
	acp AgentConfigProvider,
	cfg *conf.Config,
) *ClusterTaskUsecase {
	return NewClusterTaskUsecase(repo, rec, acp, cfg)
}

// ProvideAlertTrigger 从 *AlertUsecase 提取 Trigger 方法值作为 AlertTrigger 函数类型。
//
// 必要性：biz.NewTaskUsecase / NewNodeUsecase 都接受 AlertTrigger 函数类型；
// 用 method value 让其能在测试中替换为捕获桩，wire 通过此 provider 衔接。
func ProvideAlertTrigger(uc *AlertUsecase) AlertTrigger {
	if uc == nil {
		return nil
	}
	return uc.Trigger
}

// ProvideNilTaskGroupGateway 在 wire 阶段为 NewTaskUsecase 喂 nil TaskGroupGateway，
// 由 wire injector 在装配末尾通过 (*TaskUsecase).SetGroupGateway(tgUC) 完成闭环。
//
// 必要性：TaskUsecase 与 TaskGroupUsecase 互为对方的依赖（接口），构造期无法同时存在；
// 经 PR2 设计，仅保留这一个 setter 完成"post-wire wiring"，所有其它 SetXxx 已删除。
func ProvideNilTaskGroupGateway() TaskGroupGateway { return nil }

// =============================================================================
// ProviderSet
// =============================================================================

// ProviderSet biz 层全部用例 + 接口绑定 + 派生 provider 的集合。
//
// wire injector 引用此 set 即可拿到：
//   - 全部 *Usecase 实例
//   - 自动绑定的接口：ConfigProvider / NamespaceBindingProvider / TaskScheduler
//
// 注意：TaskGroupGateway 接口由 ProvideNilTaskGroupGateway 喂 nil；wire injector
// 必须在装配末尾额外调用 SetGroupGateway 完成闭环，否则任务组终态聚合 / 限额钳制
// 将退化为零值。
var ProviderSet = wire.NewSet(
	NewNamespaceUsecase,
	NewRecommender,
	NewCallbackDispatcher,
	NewCallbackHookUsecase,
	NewAlertUsecase,
	NewNodeUsecase,
	NewTaskUsecase,
	NewTaskGroupUsecase,
	NewAuthKeyUsecase,

	ProvideGlobalConfigUsecase,
	ProvideClusterTaskUsecase,
	ProvideAlertTrigger,
	ProvideNilTaskGroupGateway,

	// 接口绑定：让下游构造既可以接受"具体 *Usecase"也可以接受"接口"。
	wire.Bind(new(GlobalConfigProvider), new(*GlobalConfigUsecase)),
	wire.Bind(new(NamespaceBindingProvider), new(*NamespaceUsecase)),
	wire.Bind(new(TaskScheduler), new(*TaskUsecase)),
)
