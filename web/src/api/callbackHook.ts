/**
 * callbackHook.ts —— 任务回调方式（M11）CRUD 客户端。
 *
 * 后端 proto：server/api/openapi/v1/callback.proto::CallbackHookService。
 * 全部走 RESTful HTTP 路由（gRPC-Gateway 风格），URL 见 proto 内 google.api.http。
 *
 * 字段命名严格按 protojson UseProtoNames（snake_case），与 server 透传保持一致。
 */
import { http } from './http'
import type {
  CallbackHook,
  CallbackHookList,
  CallbackHttpPostConfig,
  CallbackMySQLConfig,
  CreateCallbackHookReq,
  ListCallbackHooksParams,
  MySQLSQLPreview,
  PageReq,
  UpdateCallbackHookReq
} from './types'

export type {
  CallbackHook,
  CallbackHttpPostConfig,
  CallbackMySQLConfig,
  CreateCallbackHookReq,
  UpdateCallbackHookReq
}

/**
 * 回调方式 API 集合。
 *
 * 注意 oneof 序列化：proto3 oneof 在 protojson 表现为对象中"同时只出现一个 key"；
 * 因此构造 Create/Update payload 时按 type 二选一填充 mysql 或 http 字段即可。
 */
export const callbackHookApi = {
  list: (params: ListCallbackHooksParams = {}): Promise<CallbackHookList> => {
    const { type, keyword, page, size } = params
    const pageReq: PageReq | undefined =
      page || size ? { page: page || 1, size: size || 20 } : undefined
    return http.get<unknown, CallbackHookList>('/api/v1/callbacks/hooks', {
      params: {
        type: type || undefined,
        keyword: keyword || undefined,
        // gRPC-gateway 自动把嵌套 PageReq 拍平为 page.page / page.size 查询参数
        'page.page': pageReq?.page,
        'page.size': pageReq?.size
      }
    })
  },

  get: (id: number | string): Promise<CallbackHook> =>
    http.get<unknown, CallbackHook>(`/api/v1/callbacks/hooks/${id}`),

  create: (req: CreateCallbackHookReq): Promise<CallbackHook> =>
    http.post<unknown, CallbackHook>('/api/v1/callbacks/hooks', req),

  update: (
    id: number | string,
    req: UpdateCallbackHookReq
  ): Promise<{ ok?: boolean }> =>
    http.put<unknown, { ok?: boolean }>(`/api/v1/callbacks/hooks/${id}`, {
      ...req,
      id: typeof id === 'string' ? Number(id) : id
    }),

  remove: (id: number | string): Promise<{ ok?: boolean }> =>
    http.delete<unknown, { ok?: boolean }>(`/api/v1/callbacks/hooks/${id}`),

  /**
   * 测试连通性。
   *   - mysql: 仅 Ping，不执行业务 SQL；
   *   - http : 试发一次轻量请求。
   * 失败时 server 走业务错误返回，前端通过拦截器/catch 提取 error.message。
   */
  test: (req: {
    type: 'mysql' | 'http'
    mysql?: CallbackMySQLConfig
    http?: CallbackHttpPostConfig
  }): Promise<{ ok?: boolean }> =>
    http.post<unknown, { ok?: boolean }>('/api/v1/callbacks/hooks/test', req),

  /**
   * SQL 模板预览（与旧 stdlib /preview-mysql-sql 等价，但走 proto 路由）。
   * 后端返回字段为 args_json（string），前端解析后映射为 args: unknown[]，
   * 以兼容现有 MySQLSQLPreview 形态。
   */
  previewMySQLSQL: async (req: {
    sql_template: string
    payload?: Record<string, unknown>
    metadata?: Record<string, unknown>
  }): Promise<MySQLSQLPreview> => {
    const resp = await http.post<
      unknown,
      {
        sql_with_placeholders: string
        args_json: string
        preview: string
        missing?: string[]
      }
    >('/api/v1/callbacks/hooks/preview-mysql-sql', {
      sql_template: req.sql_template,
      payload_json: req.payload ? JSON.stringify(req.payload) : '',
      metadata_json: req.metadata ? JSON.stringify(req.metadata) : ''
    })
    let args: unknown[] = []
    if (resp.args_json) {
      try {
        const parsed = JSON.parse(resp.args_json)
        if (Array.isArray(parsed)) {
          args = parsed
        }
      } catch {
        // args_json 异常时仍展示原始字符串以利排错
        args = [resp.args_json]
      }
    }
    return {
      sql_with_placeholders: resp.sql_with_placeholders,
      args,
      preview: resp.preview,
      missing: resp.missing
    }
  }
}
