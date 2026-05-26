/**
 * run_log.ts — TaskRun 日志下载 URL。
 *
 * 对应 server stdlib handler（不经 proto，由 stdlib_handlers.go 注册）：
 *   GET /api/v1/runs/{id}/log/download?stream=stdout|stderr
 *
 * 当前 server 实现尚未完成"从 Agent ws 转发文件流"，暂返回 503 + hint；
 * 真要看日志走 LogTailModal（WebSocket /api/v1/nodes/{id}/ws read_file 协议）。
 */

export type LogStream = 'stdout' | 'stderr'

export const runLogApi = {
  /** 构造下载 URL；前端用 <a href> 或 window.open 触发，避免 axios JSON 拦截器。 */
  downloadUrl: (runId: number, stream: LogStream): string =>
    `/api/v1/runs/${runId}/log/download?stream=${stream}`
}
