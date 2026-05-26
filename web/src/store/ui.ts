import { create } from 'zustand'

export type Lang = 'zh-CN' | 'en-US'

interface UiState {
  lang: Lang
  operator: string
  /**
   * authKey：当前会话使用的 Bearer Token。
   *   - 控制台账号密码登录后，这里存的是后端 /auth/login 颁发的 session token；
   *   - OpenAPI 场景也可以直接塞 yaml token / DB AuthKey；
   *   - 仅持久化在 localStorage（不上传服务器、不写日志）；
   *   - 拦截器会把它放到 Authorization: Bearer <token>。
   */
  authKey: string
  /** 当前登录用户名（账号密码登录时由 /auth/login 返回） */
  username: string
  setLang: (lang: Lang) => void
  setOperator: (op: string) => void
  setAuthKey: (key: string) => void
  setUsername: (name: string) => void
}

const LANG_KEY = 'secr-lang'
const OP_KEY = 'secr-operator'
const AUTH_KEY = 'secr-auth-key'
const USER_KEY = 'secr-username'

export const useUiStore = create<UiState>((set) => ({
  lang: ((localStorage.getItem(LANG_KEY) as Lang) || 'zh-CN'),
  operator: localStorage.getItem(OP_KEY) || 'web-user',
  authKey: localStorage.getItem(AUTH_KEY) || '',
  username: localStorage.getItem(USER_KEY) || '',
  setLang: (lang) => {
    localStorage.setItem(LANG_KEY, lang)
    set({ lang })
  },
  setOperator: (op) => {
    localStorage.setItem(OP_KEY, op)
    set({ operator: op })
  },
  setAuthKey: (key) => {
    if (key) {
      localStorage.setItem(AUTH_KEY, key)
    } else {
      localStorage.removeItem(AUTH_KEY)
    }
    set({ authKey: key })
  },
  setUsername: (name) => {
    if (name) {
      localStorage.setItem(USER_KEY, name)
    } else {
      localStorage.removeItem(USER_KEY)
    }
    set({ username: name })
  }
}))
