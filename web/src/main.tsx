import React from 'react'
import ReactDOM from 'react-dom/client'
import { ConfigProvider, theme as antdTheme } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import enUS from 'antd/locale/en_US'
import { BrowserRouter } from 'react-router-dom'
import App from './App'
import './i18n'
import { useUiStore } from './store/ui'
import 'antd/dist/reset.css'
import './styles.css'

/**
 * 全站主题：偏年轻、现代化的紫粉调，呼应登录页背景渐变。
 *   - colorPrimary 选用偏紫的蓝（#6c8aff），与登录页 #a9caff~#ffbaec 渐变同色域；
 *   - 加大 borderRadius 让控件更柔和；
 *   - 略微提升控件高度，减少传统后台密集表格带来的"商业感"。
 *
 * 注意：仅做 token 微调，不切到 darkAlgorithm，以免影响已写好的浅色页面。
 */
const secrTheme = {
  algorithm: antdTheme.defaultAlgorithm,
  token: {
    colorPrimary: '#6c8aff',
    colorInfo: '#6c8aff',
    colorSuccess: '#22c55e',
    colorWarning: '#f59e0b',
    colorError: '#ef4444',
    colorLink: '#6c8aff',
    borderRadius: 10,
    borderRadiusLG: 14,
    borderRadiusSM: 8,
    fontSize: 14,
    controlHeight: 34,
    controlHeightLG: 42,
    wireframe: false
  },
  components: {
    Layout: {
      headerBg: '#ffffff',
      headerHeight: 56,
      headerPadding: '0 24px',
      siderBg: '#ffffff',
      bodyBg: '#f5f6fb'
    },
    Menu: {
      itemBorderRadius: 8,
      itemSelectedBg: 'rgba(108,138,255,0.12)',
      itemSelectedColor: '#4a63d4',
      itemHoverBg: 'rgba(108,138,255,0.06)'
    },
    Button: {
      controlHeight: 34,
      controlHeightLG: 44,
      borderRadius: 10
    },
    Card: {
      borderRadiusLG: 16,
      paddingLG: 20
    }
  }
}

const Root: React.FC = () => {
  const lang = useUiStore((s) => s.lang)
  return (
    <ConfigProvider locale={lang === 'en-US' ? enUS : zhCN} theme={secrTheme}>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </ConfigProvider>
  )
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <Root />
  </React.StrictMode>
)
