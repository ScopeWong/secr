package biz

// 任务控制级别：决定执行侧（secr/Agent）把 suspend / kill 翻译成哪一组信号。
//
// 为什么要分级：
//   - 服务业务级（默认）：SIGTSTP / SIGTERM 都是**可被捕获**的信号，被托管服务可以
//     落检查点、释放连接、优雅退出，甚至直接忽略——这正是"由服务自己决定如何处理"；
//   - 系统进程级：SIGSTOP / SIGKILL 不可捕获，内核强制冻结/杀死，用于兜底。
//
// 语义边界：secr 只做"透传级别"，不替服务解释信号；级别非法一律按 service。
const (
	// ControlLevelService 服务业务级（默认）。
	ControlLevelService = "service"
	// ControlLevelSystem 系统进程级。
	ControlLevelSystem = "system"
)

// NormalizeControlLevel 归一化级别：空值/未知值一律落到 service（优雅优先）。
func NormalizeControlLevel(level string) string {
	if level == ControlLevelSystem {
		return ControlLevelSystem
	}
	return ControlLevelService
}
