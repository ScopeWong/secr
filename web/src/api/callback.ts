/**
 * callback.ts — 任务回调日志 / 临时辅助工具（thin wrapper）。
 *
 * M11 起回调方式 CRUD 走 `callbackHookApi`（proto 路由 /api/v1/callbacks/hooks/*），
 * 任务创建走 `taskApi.create`（proto CreateTaskReq.callbacks）。
 * 本文件保留：
 *   - listByTask: 历史回调日志（与 AlertService 共用）
 *   - testMySQL / previewMySQLSQL: 旧 stdlib 端点，保留是为了让任务创建表单中
 *     "临时新建 MySQL 回调"场景仍能复用 DSN 拼装好的 testing / preview 能力
 *     （TaskList 表单中存的是结构化字段，但向用户仍展示 DSN 文本框）。
 *
 * 新页面（CallbackHookList）应直接使用 callbackHookApi，无需经过本文件。
 */

import { alertApi } from './alert'
import { http } from './http'
import type { CallbackLog, ListResp, MySQLSQLPreview } from './types'

export type { CallbackLog, MySQLSQLPreview }

/** MySQL 连通性测试结果。ok=false 时 error 给出 driver 错误原文。 */
export interface MySQLTestResult {
  ok: boolean
  error?: string
}

export const callbackApi = {
  listByTask: (taskNumericId: number): Promise<ListResp<CallbackLog>> =>
    alertApi.listCallbacksByTask(taskNumericId),

  testMySQL: (dsn: string): Promise<MySQLTestResult> =>
    http.post<unknown, MySQLTestResult>('/api/v1/callbacks/test-mysql', { dsn }),

  previewMySQLSQL: (req: {
    sql: string
    payload?: Record<string, unknown>
    metadata?: Record<string, unknown>
  }): Promise<MySQLSQLPreview> =>
    http.post<unknown, MySQLSQLPreview>(
      '/api/v1/callbacks/preview-mysql-sql',
      req
    )
}
