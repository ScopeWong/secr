import React, { useState } from 'react'
import { Card, Form, Input, Button, Typography, Space, message, Segmented } from 'antd'
import { UserOutlined, LockOutlined, LoginOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { useNavigate, useLocation } from 'react-router-dom'
import { useUiStore } from '../store/ui'
import BrandLogo from '../components/BrandLogo'
import { loginRaw, isAxiosErrorWithStatus } from '../api/auth'

/**
 * 登录页（账号密码体系）。
 *
 * 设计说明：
 *   - 后端默认内置 admin 用户，密码由 server.yaml 中的 auth.console.password 配置；
 *   - 登录走 proto AuthService.Login；
 *   - 登录成功后端颁发 HMAC 签名的 session token（由 auth.console.session_secret 签名），
 *     前端把 token 作为 Bearer 持久化到本地，由 http.ts 拦截器附加到所有请求；
 *   - 不在前端做任何凭据明文持久化；密码字段不会被存储到 localStorage。
 *   - 退出登录：清掉本地 token + username 即可；服务端无状态，无需配合。
 *
 * 错误处理：登录接口使用 loginRaw（裸 axios），不触发全局 401 拦截器；
 * 用户输错密码时由本组件的 catch 直接出 message，避免全局 UX 抖动。
 */

const { Title, Paragraph } = Typography

interface LoginErrPayload {
  message?: string
}

const LoginPage: React.FC = () => {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const location = useLocation()
  const setAuthKey = useUiStore((s) => s.setAuthKey)
  const setUsername = useUiStore((s) => s.setUsername)
  const setOperator = useUiStore((s) => s.setOperator)
  const lang = useUiStore((s) => s.lang)
  const setLang = useUiStore((s) => s.setLang)

  const [form] = Form.useForm<{ username: string; password: string }>()
  const [submitting, setSubmitting] = useState(false)

  // 登录后跳回原目的地：
  //   - state.from（来自 RequireAuth 的 Navigate state）
  //   - 或 ?from=（来自 http.ts 401 拦截器）
  const fromState = (location.state as { from?: string } | null)?.from
  const fromQuery = new URLSearchParams(location.search).get('from') || ''
  const redirectTo = fromState || fromQuery || '/nodes'

  const doLogin = async (values: { username: string; password: string }) => {
    const username = (values.username || '').trim()
    const password = values.password || ''
    if (!username || !password) {
      void message.error(t('login.credentialRequired'))
      return
    }
    setSubmitting(true)
    try {
      const data = await loginRaw({ username, password })
      if (!data?.token) {
        void message.error(t('login.failed'))
        return
      }
      setAuthKey(data.token)
      setUsername(data.username || username)
      // 把 username 同步成默认 operator，便于审计日志展示真实操作人
      setOperator(data.username || username)
      void message.success(t('login.success'))
      navigate(redirectTo, { replace: true })
    } catch (err: unknown) {
      if (isAxiosErrorWithStatus(err)) {
        const status = err.response?.status
        const serverMsg = (err.response?.data as LoginErrPayload | undefined)?.message
        if (status === 401) {
          void message.error(serverMsg || t('login.invalidCredential'))
        } else if (status === 503) {
          void message.error(serverMsg || t('login.notConfigured'))
        } else {
          void message.error(`${t('login.failed')}: ${serverMsg || err.message}`)
        }
      } else {
        void message.error(`${t('login.failed')}: ${String(err)}`)
      }
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="login-bg">
      {/* 右上角语言切换：登录前也允许中英切换，与主布局保持一致 */}
      <div className="login-lang-switch">
        <Segmented
          size="small"
          value={lang}
          onChange={(v) => setLang(v as 'zh-CN' | 'en-US')}
          options={[
            { label: '中文', value: 'zh-CN' },
            { label: 'EN', value: 'en-US' }
          ]}
        />
      </div>

      <Card
        bordered={false}
        className="login-card"
        styles={{ body: { padding: '36px 36px 28px' } }}
      >
        <Space direction="vertical" size={4} style={{ width: '100%' }}>
          <div className="login-brand">
            <BrandLogo size={44} idSeed="login" className="login-brand-icon" />
            <span className="login-brand-text">中书省 Secr</span>
          </div>
          <Title level={3} style={{ margin: 0 }}>
            {t('login.title')}
          </Title>
          <Paragraph type="secondary" style={{ marginBottom: 8 }}>
            {t('login.subtitle')}
          </Paragraph>
        </Space>

        <Form
          form={form}
          layout="vertical"
          initialValues={{ username: 'admin' }}
          onFinish={doLogin}
          autoComplete="off"
          requiredMark={false}
          style={{ marginTop: 16 }}
        >
          <Form.Item
            label={t('login.username')}
            name="username"
            rules={[{ required: true, message: t('login.usernameRequired') }]}
          >
            <Input
              size="large"
              prefix={<UserOutlined />}
              placeholder={t('login.usernamePlaceholder')}
              autoFocus
              allowClear
            />
          </Form.Item>

          <Form.Item
            label={t('login.password')}
            name="password"
            rules={[{ required: true, message: t('login.passwordRequired') }]}
          >
            <Input.Password
              size="large"
              prefix={<LockOutlined />}
              placeholder={t('login.passwordPlaceholder')}
              allowClear
            />
          </Form.Item>

          <Form.Item style={{ marginBottom: 0, marginTop: 8 }}>
            <Button
              type="primary"
              htmlType="submit"
              icon={<LoginOutlined />}
              loading={submitting}
              size="large"
              block
            >
              {t('login.signIn')}
            </Button>
          </Form.Item>
        </Form>

        <div className="login-foot-tip">{t('login.tipDesc')}</div>
      </Card>
    </div>
  )
}

export default LoginPage
