import { http } from './http'
import type { ListResp, TaskRunItem } from './types'

export interface InstanceItem extends TaskRunItem {
  task_name?: string
  group_name?: string
  group_biz_id?: string
  namespace_name?: string
}

export interface ListInstanceParams {
  page?: number
  size?: number
  state?: string
  source?: 'task' | 'group'
  node_id?: string
  namespace_id?: number
  group_id?: number
  keyword?: string
}

export const instanceApi = {
  list: (params: ListInstanceParams) =>
    http.get<unknown, ListResp<InstanceItem>>('/api/v1/instances', { params })
}
