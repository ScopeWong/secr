/**
 * auth.ts — 控制台账号密码登录 / 登出（对应 server proto AuthService）。
 *
 * - 后端契约见 `server/api/openapi/v1/auth.proto`，HTTP 路由：
 *     POST /api/v1/auth/login
 *     POST /api/v1/auth/logout
 * - 登录返回的 token 由 HMAC 签名，前端把它当作 Bearer 写入 ui store；
 *   后续所有请求由 http.ts 拦截器自动附加。
 *
 * 注意：登录接口故意不走全局 http 实例，避免 401 触发全局拦截器（清登录态 + 跳登录页），
 * 否则用户输错密码会有 UX 抖动。请直接使用 `loginRaw`，并在调用方手动处理状态码。
 */

import axios, { AxiosError } from 'axios'
import { http } from './http'
import { useUiStore } from '../store/ui'

export interface LoginReq {
  username: string
  password: string
}

export interface LoginResp {
  token: string
  username: string
  expires_at: number
}

export interface LogoutResp {
  ok: boolean
}

/**
 * loginRaw — 用裸 axios 调登录接口，不触发全局 401 拦截。
 * 调用方需自行 try/catch 处理错误响应。
 */
export async function loginRaw(req: LoginReq, timeoutMs = 10000): Promise<LoginResp> {
  const resp = await axios.post<LoginResp>('/api/v1/auth/login', req, {
    headers: {
      'Content-Type': 'application/json',
      'Accept-Language': useUiStore.getState().lang
    },
    timeout: timeoutMs
  })
  return resp.data
}

export const authApi = {
  /** 登录（推荐用 loginRaw 以避免全局 401 拦截器）。 */
  login: (req: LoginReq) => loginRaw(req),
  /** 登出：服务端无状态，失败也不影响本地登出。 */
  logout: () =>
    http.post<unknown, LogoutResp>('/api/v1/auth/logout').catch(() => ({ ok: false }))
}

/** 类型守卫：判断是否 axios error，并取出 status / message。 */
export function isAxiosErrorWithStatus(
  err: unknown
): err is AxiosError<{ message?: string }> {
  return axios.isAxiosError(err)
}
