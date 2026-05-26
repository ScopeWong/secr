/**
 * auth_key.ts — Auth Key（API 凭据）管理。
 *
 * 对应 server proto AuthKeyService（`server/api/openapi/v1/auth_key.proto`），HTTP 路由：
 *   GET    /api/v1/auth_keys
 *   POST   /api/v1/auth_keys
 *   POST   /api/v1/auth_keys/{id}/enable
 *   POST   /api/v1/auth_keys/{id}/disable
 *   DELETE /api/v1/auth_keys/{id}
 *
 * 创建接口返回 *一次性* 明文 key，前端弹一次性展示框；之后只能看 prefix。
 */

import { http } from './http'
import type { ListResp } from './types'

export type AuthKeyScope = 'login' | 'api' | 'both'
export type AuthKeyStatus = 'active' | 'disabled'

export interface AuthKey {
  id: number
  name: string
  scope: AuthKeyScope
  status: AuthKeyStatus
  key_prefix: string
  last_used_at?: string
  created_at: string
}

/** 创建接口返回值，多一个一次性明文 `key` 字段。 */
export interface CreatedAuthKey extends AuthKey {
  key: string
}

export interface CreateAuthKeyReq {
  name: string
  scope: AuthKeyScope
}

export const authKeyApi = {
  list: () => http.get<unknown, ListResp<AuthKey>>('/api/v1/auth_keys'),
  create: (req: CreateAuthKeyReq) =>
    http.post<unknown, CreatedAuthKey>('/api/v1/auth_keys', req),
  enable: (id: number) =>
    http.post<unknown, void>(`/api/v1/auth_keys/${id}/enable`),
  disable: (id: number) =>
    http.post<unknown, void>(`/api/v1/auth_keys/${id}/disable`),
  remove: (id: number) => http.delete<unknown, void>(`/api/v1/auth_keys/${id}`)
}
