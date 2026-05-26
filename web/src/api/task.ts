import { http } from './http'
import type { CreateTaskReq, ListResp, TaskItem, TaskRunItem, TaskState } from './types'

export interface ListTaskParams {
  page?: number
  size?: number
  keyword?: string
  state?: string
  node_id?: string
  namespace_id?: number
  group_id?: number
}

/**
 * BulkCleanReq —— M8.3 一键清理参数。
 *
 * - states: 任务状态白名单（终态居多：succeeded / failed / canceled / timeout / draft）。
 *   空数组视为 noop；运行中状态（pending / scheduled / running）一般不允许，由 UI 限制。
 * - include_instances: 是否级联删除 task_runs（按业务 task_id 批量）。
 */
export interface BulkCleanReq {
  states: TaskState[]
  include_instances: boolean
}

export interface BulkCleanResp {
  deleted_tasks: number
  deleted_runs: number
}

export const taskApi = {
  list: (params: ListTaskParams) =>
    http.get<unknown, ListResp<TaskItem>>('/api/v1/tasks', { params }),
  get: (id: number) => http.get<unknown, TaskItem>(`/api/v1/tasks/${id}`),
  create: (req: CreateTaskReq) => http.post<unknown, TaskItem>('/api/v1/tasks', req),
  cancel: (id: number) => http.post<unknown, void>(`/api/v1/tasks/${id}/cancel`),
  rerun: (id: number) => http.post<unknown, TaskItem>(`/api/v1/tasks/${id}/rerun`),
  submit: (id: number) => http.post<unknown, TaskItem>(`/api/v1/tasks/${id}/submit`),
  removeDraft: (id: number) => http.post<unknown, void>(`/api/v1/tasks/${id}/delete_draft`),
  runs: (id: number) =>
    http.get<unknown, ListResp<TaskRunItem>>(`/api/v1/tasks/${id}/runs`),
  draftFree: (params?: { operator?: string; limit?: number }) =>
    http.get<unknown, { list: TaskItem[] }>('/api/v1/tasks/draft_free', { params }),
  /** M8.3：按状态批量清理独立任务（group_id=0） */
  bulkClean: (req: BulkCleanReq) =>
    http.post<unknown, BulkCleanResp>('/api/v1/tasks/bulk_clean', req)
}
