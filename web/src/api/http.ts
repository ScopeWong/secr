import axios, { AxiosInstance, AxiosError } from 'axios'
import { message } from 'antd'
import { useUiStore } from '../store/ui'

interface ApiError {
  code?: number
  message?: string
}

export const http: AxiosInstance = axios.create({
  baseURL: '/',
  timeout: 15000
})

http.interceptors.request.use((cfg) => {
  const { lang, operator, authKey } = useUiStore.getState()
  cfg.headers.set('Accept-Language', lang)
  cfg.headers.set('X-Operator', operator)
  if (authKey) {
    cfg.headers.set('Authorization', `Bearer ${authKey}`)
  }
  return cfg
})

http.interceptors.response.use(
  (resp) => resp.data,
  (err: AxiosError<ApiError>) => {
    // 401：通常是 Auth Key 失效/被禁用。清掉本地 key 并跳登录页（不在 /login 时才跳）。
    if (err.response?.status === 401) {
      const { setAuthKey } = useUiStore.getState()
      setAuthKey('')
      if (typeof window !== 'undefined' && !window.location.pathname.startsWith('/login')) {
        const from = window.location.pathname + window.location.search
        // 用 history-friendly 的方式跳转；React Router 会接管。
        window.location.replace(`/login?from=${encodeURIComponent(from)}`)
      }
    }
    const msg = err.response?.data?.message || err.message
    void message.error(msg || 'Request failed')
    return Promise.reject(err)
  }
)
