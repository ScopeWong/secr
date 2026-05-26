/**
 * config.ts — 全局配置（GlobalConfig）的读写。
 *
 * 对应 server proto ConfigService（`server/api/openapi/v1/config.proto`），HTTP 路由：
 *   GET /api/v1/config
 *   PUT /api/v1/config
 */

import { http } from './http'
import type { GlobalConfig } from './types'

export const configApi = {
  get: () => http.get<unknown, GlobalConfig>('/api/v1/config'),
  update: (req: Partial<GlobalConfig>) =>
    http.put<unknown, { ok: boolean }>('/api/v1/config', req)
}
