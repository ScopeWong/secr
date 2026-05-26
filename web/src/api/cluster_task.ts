/**
 * cluster_task.ts — 集群任务管理（远程安装 Agent 等）。
 *
 * 对应 server proto ClusterTaskService（`server/api/openapi/v1/cluster_task.proto`），HTTP 路由：
 *   GET  /api/v1/cluster_tasks
 *   GET  /api/v1/cluster_tasks/{id}
 *   POST /api/v1/cluster_tasks/install_agent
 *
 * 注意：历史的 `/api/v1/cluster_tasks/upload_log` 已重构为 Agent 直连 OSS（WebSocket
 * 指令 `log_upload`），server 端不再实现，本前端模块也不再暴露该方法。
 */

import { http } from './http'
import type { ListResp } from './types'

export type ClusterTaskStatus = 'pending' | 'running' | 'success' | 'failed'

export interface ClusterTask {
  id: number
  kind: string
  status: ClusterTaskStatus
  progress: number
  target: string
  log: string
  result: string
  operator: string
  created_at: string
  updated_at: string
}

export interface ListClusterTaskParams {
  page?: number
  size?: number
}

export interface InstallAgentReq {
  host: string
  port: number
  user: string
  /** password / private_key 二选一；调用方按 auth_method 只下发对应字段 */
  password?: string
  private_key?: string
  install_dir?: string
}

export interface InstallAgentResp {
  task_id: number
}

export const clusterTaskApi = {
  list: (params: ListClusterTaskParams) =>
    http.get<unknown, ListResp<ClusterTask>>('/api/v1/cluster_tasks', { params }),
  get: (id: number) =>
    http.get<unknown, ClusterTask>(`/api/v1/cluster_tasks/${id}`),
  installAgent: (req: InstallAgentReq) =>
    http.post<unknown, InstallAgentResp>('/api/v1/cluster_tasks/install_agent', req)
}
