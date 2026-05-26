import React from 'react'
import { Layout, Menu, Segmented, Dropdown, Avatar, Space } from 'antd'
import {
  ClusterOutlined,
  ScheduleOutlined,
  SettingOutlined,
  AuditOutlined,
  AlertOutlined,
  AppstoreOutlined,
  PartitionOutlined,
  DeploymentUnitOutlined,
  ApiOutlined,
  KeyOutlined,
  LogoutOutlined,
  UserOutlined,
  DownOutlined,
  LinkOutlined
} from '@ant-design/icons'
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useUiStore, type Lang } from './store/ui'
import { authApi } from './api/auth'
import NodeListPage from './pages/NodeList'
import NodeDetailPage from './pages/NodeDetail'
import TaskListPage from './pages/TaskList'
import TaskDetailPage from './pages/TaskDetail'
import ConfigPage from './pages/ConfigPage'
import AuditPage from './pages/AuditPage'
import AlertPage from './pages/AlertPage'
import NamespaceListPage from './pages/NamespaceList'
import NamespaceDetailPage from './pages/NamespaceDetail'
import TaskGroupListPage from './pages/TaskGroupList'
import TaskGroupDetailPage from './pages/TaskGroupDetail'
import InstanceListPage from './pages/InstanceList'
import ApiDocsPage from './pages/ApiDocsPage'
import AuthKeyPage from './pages/AuthKeyPage'
import ClusterTaskPage from './pages/ClusterTaskPage'
import CallbackHookListPage from './pages/CallbackHookList'
import LoginPage from './pages/LoginPage'
import RequireAuth from './components/RequireAuth'
import BrandLogo from './components/BrandLogo'

const { Header, Sider, Content } = Layout

/**
 * MainLayout：登录态下的整体布局（侧边菜单 + 顶栏 + 内容路由）。
 * 抽出来是为了让 /login 走"无侧边栏"的独立布局。
 */
const MainLayout: React.FC = () => {
  const { t } = useTranslation()
  const location = useLocation()
  const navigate = useNavigate()
  const lang = useUiStore((s) => s.lang)
  const setLang = useUiStore((s) => s.setLang)
  const authKey = useUiStore((s) => s.authKey)
  const setAuthKey = useUiStore((s) => s.setAuthKey)
  const username = useUiStore((s) => s.username)
  const setUsername = useUiStore((s) => s.setUsername)

  const path = location.pathname
  const selectedKey = path.startsWith('/tasks')
    ? '/tasks'
    : path.startsWith('/task-groups')
    ? '/task-groups'
    : path.startsWith('/instances')
    ? '/instances'
    : path.startsWith('/namespaces')
    ? '/namespaces'
    : path.startsWith('/config')
    ? '/config'
    : path.startsWith('/audits')
    ? '/audits'
    : path.startsWith('/alerts')
    ? '/alerts'
    : path.startsWith('/callbacks')
    ? '/callbacks'
    : path.startsWith('/api-docs')
    ? '/api-docs'
    : path.startsWith('/auth-keys')
    ? '/auth-keys'
    : path.startsWith('/cluster-tasks')
    ? '/nodes' // 集群任务作为节点模块的子页面，左侧菜单沿用集群管理高亮
    : '/nodes'

  // 当前会话使用的 Auth Key/Token 前缀（仅作 fallback 展示，已登录时优先展示用户名）
  const keyPrefix = authKey ? authKey.slice(0, 8) : ''
  // 顶栏右侧的"用户身份"展示文案：优先用户名；无用户名（兼容历史 OpenAPI Token 直填场景）退化为 token 前缀
  const userLabel = username || (keyPrefix ? `${keyPrefix}…` : 'guest')

  const doLogout = () => {
    // 通知服务端（无状态实现，仅做审计/未来扩展用），失败也不影响本地登出
    if (authKey) {
      void authApi.logout()
    }
    setAuthKey('')
    setUsername('')
    navigate('/login', { replace: true })
  }

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Header className="app-header">
        {/* 左侧品牌：Q 版"中书省"图标 + 服务名 */}
        <div className="app-brand">
          <BrandLogo size={30} className="app-brand-icon" idSeed="header" />
          <div className="app-logo">{t('app.title')}</div>
        </div>
        <div className="app-toolbar">
          <Space size={12}>
            {/* 语言切换：[中文 / EN] 双段开关，与登录页样式保持一致 */}
            <Segmented
              size="small"
              value={lang}
              onChange={(v) => setLang(v as Lang)}
              options={[
                { label: '中文', value: 'zh-CN' },
                { label: 'EN', value: 'en-US' }
              ]}
            />
            {/* 用户名 Dropdown：点击展开"退出登录" */}
            <Dropdown
              trigger={['click']}
              placement="bottomRight"
              menu={{
                items: [
                  {
                    key: 'logout',
                    icon: <LogoutOutlined />,
                    label: t('login.logout'),
                    onClick: doLogout
                  }
                ]
              }}
            >
              <a className="app-user" onClick={(e) => e.preventDefault()}>
                <Avatar size={26} icon={<UserOutlined />} className="app-user-avatar" />
                <span className="app-user-name">{userLabel}</span>
                <DownOutlined className="app-user-caret" />
              </a>
            </Dropdown>
          </Space>
        </div>
      </Header>
      <Layout>
        <Sider width={200} theme="light">
          <Menu
            mode="inline"
            selectedKeys={[selectedKey]}
            style={{ height: '100%', borderRight: 0 }}
            items={[
              {
                key: '/nodes',
                icon: <ClusterOutlined />,
                label: <Link to="/nodes">{t('menu.nodes')}</Link>
              },
              {
                key: '/namespaces',
                icon: <AppstoreOutlined />,
                label: <Link to="/namespaces">{t('menu.namespaces')}</Link>
              },
              {
                key: '/tasks',
                icon: <ScheduleOutlined />,
                label: <Link to="/tasks">{t('menu.tasks')}</Link>
              },
              {
                key: '/task-groups',
                icon: <PartitionOutlined />,
                label: <Link to="/task-groups">{t('menu.taskGroups')}</Link>
              },
              {
                key: '/instances',
                icon: <DeploymentUnitOutlined />,
                label: <Link to="/instances">{t('menu.instances')}</Link>
              },
              {
                key: '/alerts',
                icon: <AlertOutlined />,
                label: <Link to="/alerts">{t('menu.alerts')}</Link>
              },
              {
                key: '/callbacks',
                icon: <LinkOutlined />,
                label: <Link to="/callbacks">{t('menu.callbackHooks')}</Link>
              },
              {
                key: '/audits',
                icon: <AuditOutlined />,
                label: <Link to="/audits">{t('menu.audits')}</Link>
              },
              {
                key: '/config',
                icon: <SettingOutlined />,
                label: <Link to="/config">{t('menu.config')}</Link>
              },
              {
                key: '/auth-keys',
                icon: <KeyOutlined />,
                label: <Link to="/auth-keys">{t('menu.authKeys')}</Link>
              },
              {
                key: '/api-docs',
                icon: <ApiOutlined />,
                label: <Link to="/api-docs">{t('menu.apiDocs')}</Link>
              }
            ]}
          />
        </Sider>
        <Layout style={{ padding: 16 }}>
          <Content>
            <Routes>
              <Route path="/" element={<Navigate to="/nodes" replace />} />
              <Route path="/nodes" element={<NodeListPage />} />
              <Route path="/nodes/:id" element={<NodeDetailPage />} />
              <Route path="/namespaces" element={<NamespaceListPage />} />
              <Route path="/namespaces/:id" element={<NamespaceDetailPage />} />
              <Route path="/tasks" element={<TaskListPage />} />
              <Route path="/tasks/:id" element={<TaskDetailPage />} />
              <Route path="/task-groups" element={<TaskGroupListPage />} />
              <Route path="/task-groups/:id" element={<TaskGroupDetailPage />} />
              <Route path="/instances" element={<InstanceListPage />} />
              <Route path="/config" element={<ConfigPage />} />
              <Route path="/audits" element={<AuditPage />} />
              <Route path="/alerts" element={<AlertPage />} />
              <Route path="/callbacks" element={<CallbackHookListPage />} />
              <Route path="/api-docs" element={<ApiDocsPage />} />
              <Route path="/auth-keys" element={<AuthKeyPage />} />
              <Route path="/cluster-tasks" element={<ClusterTaskPage />} />
              <Route path="*" element={<Navigate to="/nodes" replace />} />
            </Routes>
          </Content>
        </Layout>
      </Layout>
    </Layout>
  )
}

/**
 * 顶层路由：
 *   - /login 公开
 *   - 其它一切走 RequireAuth + MainLayout
 */
const App: React.FC = () => {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route
        path="/*"
        element={
          <RequireAuth>
            <MainLayout />
          </RequireAuth>
        }
      />
    </Routes>
  )
}

export default App
