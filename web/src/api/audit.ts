/**
 * audit.ts — 审计日志查询。
 *
 * 对应 server proto AuditService（`server/api/openapi/v1/audit.proto`），HTTP 路由：
 *   GET /api/v1/audits
 */

import { http } from './http'
import type { AuditLog, ListResp } from './types'

export interface ListAuditParams {
  operator?: string
  action?: string
  target_type?: string
  target_id?: string
  start_at?: string
  end_at?: string
  page?: number
  size?: number
}

export const auditApi = {
  list: (params: ListAuditParams) =>
    http.get<unknown, ListResp<AuditLog>>('/api/v1/audits', { params })
}
