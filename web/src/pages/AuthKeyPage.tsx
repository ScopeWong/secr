import React, { useEffect, useState } from 'react'
import {
  Card,
  Button,
  Table,
  Space,
  Tag,
  Modal,
  Form,
  Input,
  Select,
  Popconfirm,
  Typography,
  message,
  Alert
} from 'antd'
import { PlusOutlined, ReloadOutlined, CopyOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { authKeyApi, type AuthKey, type CreatedAuthKey, type AuthKeyScope, type AuthKeyStatus } from '../api/auth_key'
import { useUiStore } from '../store/ui'

/**
 * Auth Key 管理页：
 *   - 列表 / 新建 / 启用 / 禁用 / 删除（全部走 authKeyApi，proto AuthKeyService）
 *   - 新建后弹一次性明文展示框（带复制按钮）；用户也可以"采用此 Key"把它写入当前会话
 *   - 顶部展示是否已配置当前会话 Auth Key（仅给提示，不强制）
 */

const AuthKeyPage: React.FC = () => {
  const { t } = useTranslation()
  const authKey = useUiStore((s) => s.authKey)
  const setAuthKey = useUiStore((s) => s.setAuthKey)

  const [list, setList] = useState<AuthKey[]>([])
  const [loading, setLoading] = useState(false)
  const [modalOpen, setModalOpen] = useState(false)
  const [created, setCreated] = useState<CreatedAuthKey | null>(null)
  const [form] = Form.useForm<{ name: string; scope: AuthKeyScope }>()

  const load = async () => {
    setLoading(true)
    try {
      const resp = await authKeyApi.list()
      setList(resp.list || [])
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => {
    void load()
  }, [])

  const onCreate = async () => {
    const v = await form.validateFields()
    const dto = await authKeyApi.create(v)
    setCreated(dto)
    setModalOpen(false)
    form.resetFields()
    await load()
  }

  const onSetStatus = async (id: number, status: AuthKeyStatus) => {
    if (status === 'active') {
      await authKeyApi.enable(id)
    } else {
      await authKeyApi.disable(id)
    }
    await load()
  }

  const onDelete = async (id: number) => {
    await authKeyApi.remove(id)
    await load()
  }

  const copy = (text: string) => {
    void navigator.clipboard.writeText(text).then(() => {
      void message.success(t('authKey.copied'))
    })
  }

  /**
   * 构造一条 GET /api/v1/nodes 的 cURL 示例（M8.1）。
   *
   * @param key 用于 Authorization 头的 Auth Key 明文；
   *            若上层未拿到明文（例如历史行只有 prefix），传入占位字符串即可。
   * Host 取浏览器 window.location.origin，便于复制后即时验证。
   */
  const buildCurlForNodes = (key: string): string => {
    const origin = window.location.origin || 'http://localhost:8080'
    // 单引号包裹 URL 与 Header，避免 shell 解析 ? & 等字符
    return `curl -X GET '${origin}/api/v1/nodes' \\\n  -H 'Authorization: Bearer ${key}'`
  }

  /** 顶部"复制 cURL"：使用当前会话已写入的 authKey（缺失时占位 <YOUR_AUTH_KEY>） */
  const copyCurl = () => {
    copy(buildCurlForNodes(authKey || '<YOUR_AUTH_KEY>'))
  }

  return (
    <div>
      <Card
        title={t('authKey.title')}
        extra={
          <Space>
            <Button icon={<CopyOutlined />} onClick={copyCurl}>
              {t('authKey.copyCurl')}
            </Button>
            <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
              {t('apiDocs.refresh')}
            </Button>
            <Button type="primary" icon={<PlusOutlined />} onClick={() => setModalOpen(true)}>
              {t('authKey.create')}
            </Button>
          </Space>
        }
      >
        <Typography.Paragraph type="secondary">{t('authKey.description')}</Typography.Paragraph>

        {authKey ? (
          <Alert
            type="success"
            showIcon
            style={{ marginBottom: 16 }}
            message={`Authorization: Bearer ${authKey.slice(0, 8)}…`}
            action={
              <Button size="small" onClick={() => setAuthKey('')}>
                清除
              </Button>
            }
          />
        ) : (
          <Alert
            type="info"
            showIcon
            style={{ marginBottom: 16 }}
            message="当前会话未携带 Auth Key（依赖服务端默认放行策略）"
          />
        )}

        <Table<AuthKey>
          rowKey="id"
          loading={loading}
          dataSource={list}
          pagination={false}
          columns={[
            { title: t('authKey.name'), dataIndex: 'name', key: 'name' },
            {
              title: t('authKey.scope'),
              dataIndex: 'scope',
              key: 'scope',
              width: 110,
              render: (v: string) => (
                <Tag color={v === 'both' ? 'blue' : v === 'api' ? 'cyan' : 'gold'}>
                  {v === 'both'
                    ? t('authKey.scopeBoth')
                    : v === 'api'
                    ? t('authKey.scopeApi')
                    : t('authKey.scopeLogin')}
                </Tag>
              )
            },
            {
              title: t('authKey.status'),
              dataIndex: 'status',
              key: 'status',
              width: 90,
              render: (v: string) =>
                v === 'active' ? (
                  <Tag color="success">{t('authKey.statusActive')}</Tag>
                ) : (
                  <Tag color="default">{t('authKey.statusDisabled')}</Tag>
                )
            },
            {
              title: t('authKey.keyPrefix'),
              dataIndex: 'key_prefix',
              key: 'key_prefix',
              width: 120,
              render: (v: string) => <code>{v}…</code>
            },
            { title: t('authKey.createdAt'), dataIndex: 'created_at', key: 'created_at' },
            { title: t('authKey.lastUsedAt'), dataIndex: 'last_used_at', key: 'last_used_at' },
            {
              title: t('authKey.actions'),
              key: 'actions',
              width: 220,
              render: (_v, r) => (
                <Space>
                  {r.status === 'active' ? (
                    <Button size="small" onClick={() => void onSetStatus(r.id, 'disabled')}>
                      {t('authKey.disable')}
                    </Button>
                  ) : (
                    <Button size="small" type="primary" onClick={() => void onSetStatus(r.id, 'active')}>
                      {t('authKey.enable')}
                    </Button>
                  )}
                  <Popconfirm
                    title={t('authKey.confirmDelete')}
                    onConfirm={() => void onDelete(r.id)}
                  >
                    <Button size="small" danger>
                      {t('authKey.delete')}
                    </Button>
                  </Popconfirm>
                </Space>
              )
            }
          ]}
        />
      </Card>

      {/* 新建表单 */}
      <Modal
        open={modalOpen}
        title={t('authKey.create')}
        onCancel={() => {
          setModalOpen(false)
          form.resetFields()
        }}
        onOk={() => void onCreate()}
        destroyOnClose
      >
        <Form layout="vertical" form={form} initialValues={{ scope: 'both' }}>
          <Form.Item
            name="name"
            label={t('authKey.name')}
            rules={[{ required: true, max: 64 }]}
          >
            <Input placeholder={t('authKey.namePlaceholder') as string} />
          </Form.Item>
          <Form.Item name="scope" label={t('authKey.scope')}>
            <Select
              options={[
                { value: 'both', label: t('authKey.scopeBoth') },
                { value: 'api', label: t('authKey.scopeApi') },
                { value: 'login', label: t('authKey.scopeLogin') }
              ]}
            />
          </Form.Item>
        </Form>
      </Modal>

      {/* 一次性明文展示 */}
      <Modal
        open={!!created}
        title={t('authKey.plaintextOnceTitle')}
        onCancel={() => setCreated(null)}
        footer={[
          <Button
            key="adopt"
            type="primary"
            onClick={() => {
              if (created) {
                setAuthKey(created.key)
                void message.success(t('authKey.copied'))
                setCreated(null)
              }
            }}
          >
            采用此 Key 进行后续请求
          </Button>,
          <Button key="close" onClick={() => setCreated(null)}>
            关闭
          </Button>
        ]}
        maskClosable={false}
      >
        <Alert type="warning" showIcon message={t('authKey.plaintextOnceContent')} />
        <div style={{ marginTop: 16, padding: 12, background: '#fafafa', borderRadius: 4 }}>
          <Typography.Text code copyable={false} style={{ wordBreak: 'break-all' }}>
            {created?.key}
          </Typography.Text>
        </div>
        <div style={{ marginTop: 12 }}>
          <Space>
            <Button
              icon={<CopyOutlined />}
              onClick={() => created && copy(created.key)}
            >
              {t('authKey.copy')}
            </Button>
            <Button
              icon={<CopyOutlined />}
              onClick={() => created && copy(buildCurlForNodes(created.key))}
            >
              {t('authKey.copyCurlWithKey')}
            </Button>
          </Space>
        </div>
      </Modal>
    </div>
  )
}

export default AuthKeyPage
