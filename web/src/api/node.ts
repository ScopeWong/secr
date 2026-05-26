import { http } from './http'
import type { ListResp, NodeItem, RunningTaskInfo } from './types'

export interface ListNodeParams {
  page?: number
  size?: number
  keyword?: string
  status?: number
}

export const nodeApi = {
  list: (params: ListNodeParams) =>
    http.get<unknown, ListResp<NodeItem>>('/api/v1/nodes', { params }),
  get: (id: number) => http.get<unknown, NodeItem>(`/api/v1/nodes/${id}`),
  enable: (id: number) => http.post<unknown, void>(`/api/v1/nodes/${id}/enable`),
  disable: (id: number, reason: string) =>
    http.post<unknown, void>(`/api/v1/nodes/${id}/disable`, { reason }),
  remove: (id: number) => http.delete<unknown, void>(`/api/v1/nodes/${id}`),
  // 运行中任务（agent 心跳实时上报，server 内存缓存）
  runningTasks: (id: number) =>
    http.get<unknown, { node_id: string; list: RunningTaskInfo[]; total: number }>(
      `/api/v1/nodes/${id}/running_tasks`
    ),
  // WebSocket 开关
  wsToggle: (id: number, wsEnabled: boolean, wsAllowExec: boolean) =>
    http.post<unknown, void>(`/api/v1/nodes/${id}/ws_toggle`, {
      ws_enabled: wsEnabled,
      ws_allow_exec: wsAllowExec
    })
}
