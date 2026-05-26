import { http } from './http'
import type { ListResp, TaskItem } from './types'

export type TaskGroupState =
  | 'draft'
  | 'submitted'
  | 'succeeded'
  | 'failed'
  | 'partial_succeeded'

export interface TaskGroupItem {
  id: number
  group_id: string
  name: string
  description?: string
  namespace_id?: number
  state: TaskGroupState
  operator?: string
  cpu_limit?: number
  mem_limit_mb?: number
  submitted_at?: string
  finished_at?: string
  created_at?: string
  updated_at?: string
}

export interface TaskGroupDetail extends TaskGroupItem {
  tasks: TaskItem[]
}

export interface ListTaskGroupParams {
  page?: number
  size?: number
  state?: TaskGroupState
  keyword?: string
  namespace_id?: number
}

export interface CreateTaskGroupReq {
  name: string
  description?: string
  namespace_id?: number
  cpu_limit?: number
  mem_limit_mb?: number
}

export interface UpdateTaskGroupReq {
  name?: string
  description?: string
  namespace_id?: number
  cpu_limit?: number
  mem_limit_mb?: number
}

export interface AddTaskInGroupReq {
  name: string
  cmd: string
  cpu_limit?: number
  mem_limit_mb?: number
  timeout_sec?: number
  target_mode: 'auto' | 'manual'
  target_node_id?: string
  callback_url?: string
  callback_auth?: '' | 'bearer' | 'basic'
  callback_cred?: string
}

export interface SubmitGroupResp {
  group: TaskGroupItem
  submitted: number[]
  failed: { task_id: number; reason: string }[]
}

export const taskGroupApi = {
  list: (params: ListTaskGroupParams) =>
    http.get<unknown, ListResp<TaskGroupItem>>('/api/v1/task_groups', { params }),
  get: (id: number) => http.get<unknown, TaskGroupDetail>(`/api/v1/task_groups/${id}`),
  create: (req: CreateTaskGroupReq) =>
    http.post<unknown, TaskGroupItem>('/api/v1/task_groups', req),
  update: (id: number, req: UpdateTaskGroupReq) =>
    http.put<unknown, void>(`/api/v1/task_groups/${id}`, req),
  remove: (id: number) => http.delete<unknown, void>(`/api/v1/task_groups/${id}`),
  addTask: (id: number, req: AddTaskInGroupReq) =>
    http.post<unknown, TaskItem>(`/api/v1/task_groups/${id}/tasks`, req),
  attach: (id: number, taskIds: number[]) =>
    http.post<unknown, { attached: number }>(`/api/v1/task_groups/${id}/attach`, {
      task_ids: taskIds
    }),
  detach: (id: number, taskId: number) =>
    http.post<unknown, void>(`/api/v1/task_groups/${id}/detach/${taskId}`),
  submit: (id: number) =>
    http.post<unknown, SubmitGroupResp>(`/api/v1/task_groups/${id}/submit`)
}
