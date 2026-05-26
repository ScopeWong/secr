import { http } from './http'
import type { ListResp, NodeItem } from './types'

export interface NamespaceItem {
  id: number
  name: string
  description: string
  created_by?: string
  created_at?: string
  updated_at?: string
}

export interface NamespaceDetail extends NamespaceItem {
  nodes: NodeItem[]
}

export interface ListNamespaceParams {
  page?: number
  size?: number
  keyword?: string
}

export interface CreateNamespaceReq {
  name: string
  description?: string
}

export interface UpdateNamespaceReq {
  description?: string
}

export interface BindNodesReq {
  node_ids: number[]
}

export const namespaceApi = {
  list: (params: ListNamespaceParams) =>
    http.get<unknown, ListResp<NamespaceItem>>('/api/v1/namespaces', { params }),
  get: (id: number) =>
    http.get<unknown, NamespaceDetail>(`/api/v1/namespaces/${id}`),
  create: (body: CreateNamespaceReq) =>
    http.post<unknown, NamespaceItem>('/api/v1/namespaces', body),
  update: (id: number, body: UpdateNamespaceReq) =>
    http.put<unknown, void>(`/api/v1/namespaces/${id}`, body),
  remove: (id: number) =>
    http.delete<unknown, void>(`/api/v1/namespaces/${id}`),
  bindNodes: (id: number, body: BindNodesReq) =>
    http.put<unknown, void>(`/api/v1/namespaces/${id}/nodes`, body)
}
