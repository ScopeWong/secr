/**
 * docs.ts — API 文档页（proto 清单 / proto.zip 下载）。
 *
 * 对应 server proto DocsService（`server/api/openapi/v1/docs.proto`），HTTP 路由：
 *   GET /api/v1/docs/proto       proto 文件清单
 *   GET /api/v1/docs/proto.zip   stdlib 二进制流（不走 proto），由 stdlib_handlers.go 注册
 */

import { http } from './http'

export interface ProtoFile {
  path: string
  size: number
}

export interface ProtoListResp {
  list: ProtoFile[]
  total: number
  root: string
  available: boolean
  download_url?: string
  hint?: string
}

export const docsApi = {
  list: () => http.get<unknown, ProtoListResp>('/api/v1/docs/proto'),
  /** 直链路径，前端用 window.open 触发下载。 */
  zipUrl: '/api/v1/docs/proto.zip'
}
