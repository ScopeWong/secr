import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import zhCN from './zh-CN'
import enUS from './en-US'
import { useUiStore } from '../store/ui'

void i18n.use(initReactI18next).init({
  resources: {
    'zh-CN': { translation: zhCN },
    'en-US': { translation: enUS }
  },
  lng: useUiStore.getState().lang,
  fallbackLng: 'zh-CN',
  interpolation: { escapeValue: false }
})

useUiStore.subscribe((state, prev) => {
  if (state.lang !== prev.lang) {
    void i18n.changeLanguage(state.lang)
  }
})

export default i18n
