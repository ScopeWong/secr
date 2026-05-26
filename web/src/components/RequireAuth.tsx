import React from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { useUiStore } from '../store/ui'

/**
 * 路由保护：未登录（authKey 为空）时重定向到 /login，并记住目的地。
 *
 * 注意：
 *   - 只看本地 store 中的 authKey 是否存在；不会主动 ping 服务端。
 *   - 真正的"key 失效"由 http.ts 的 401 拦截器在请求时清掉 key 并跳登录页。
 *   - 同时清理后由本组件兜底重定向，避免页面短暂渲染半成品。
 */
const RequireAuth: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const authKey = useUiStore((s) => s.authKey)
  const location = useLocation()
  if (!authKey) {
    return (
      <Navigate
        to="/login"
        replace
        state={{ from: location.pathname + location.search }}
      />
    )
  }
  return <>{children}</>
}

export default RequireAuth
