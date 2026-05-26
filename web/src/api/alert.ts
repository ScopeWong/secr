/**
 * alert.ts — 告警渠道 / 告警事件 / 任务回调日志。
 *
 * 对应 server proto AlertService（`server/api/openapi/v1/alert.proto`），HTTP 路由：
 *   GET    /api/v1/alerts/channels
 *   POST   /api/v1/alerts/channels
 *   PUT    /api/v1/alerts/channels/{id}
 *   DELETE /api/v1/alerts/channels/{id}
 *   POST   /api/v1/alerts/channels/{id}/test
 *   GET    /api/v1/alerts/events
 *   GET    /api/v1/tasks/{id}/callbacks      ← 沿用旧契约路径
 */

import { http } from './http'
import type {
  AlertChannel,
  AlertChannelType,
  AlertConfig,
  AlertEvent,
  CallbackLog,
  ListResp
} from './types'

/**
 * 注意：server proto AlertChannel.config 是 oneof（AlertConfig），
 * protojson 序列化形如：
 *   SMTP : { config: { smtp:     { host, port, ... } } }
 *   WeCom: { config: { wecombot: { hook_url } } }
 * 「不更新 config」的请求请省略 config 字段（如仅切启停时 { enabled }）。
 */
export interface CreateAlertChannelReq {
  name: string
  type: AlertChannelType
  enabled: boolean
  config?: AlertConfig
}

/**
 * UpdateAlertChannelReq —— 部分更新；不带的字段后端不更新。
 *
 * 语义：缺省 config 字段 → server 跳过 config 列；带 config 时必须同时带 type，
 *      server 按 type 重新拼存储 JSON。「只切启停」传 `{ enabled }` 即可。
 */
export interface UpdateAlertChannelReq {
  type?: AlertChannelType
  name?: string
  enabled?: boolean
  config?: AlertConfig
}

export interface ListAlertEventsParams {
  event_type?: string
  target_id?: string
  page?: number
  size?: number
}

export const alertApi = {
  listChannels: () =>
    http.get<unknown, ListResp<AlertChannel>>('/api/v1/alerts/channels'),
  createChannel: (req: CreateAlertChannelReq) =>
    http.post<unknown, AlertChannel>('/api/v1/alerts/channels', req),
  updateChannel: (id: number, req: UpdateAlertChannelReq) =>
    http.put<unknown, { ok: boolean }>(`/api/v1/alerts/channels/${id}`, req),
  deleteChannel: (id: number) =>
    http.delete<unknown, { ok: boolean }>(`/api/v1/alerts/channels/${id}`),
  testChannel: (id: number) =>
    http.post<unknown, { ok: boolean }>(`/api/v1/alerts/channels/${id}/test`),
  listEvents: (params: ListAlertEventsParams) =>
    http.get<unknown, ListResp<AlertEvent>>('/api/v1/alerts/events', { params }),
  /**
   * 任务回调日志：按 task 数据库 id 拉取该 task 全部 callback 记录。
   * 后端归在 AlertService 下（业务上属于"告警/通知"领域），路径仍保留旧契约。
   */
  listCallbacksByTask: (taskNumericId: number) =>
    http.get<unknown, ListResp<CallbackLog>>(`/api/v1/tasks/${taskNumericId}/callbacks`)
}
