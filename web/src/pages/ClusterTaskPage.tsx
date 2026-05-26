import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Card,
  Button,
  Table,
  Tag,
  Modal,
  Form,
  Input,
  InputNumber,
  Radio,
  Space,
  Progress,
  Tooltip,
  Typography,
  message,
  Drawer
} from 'antd'
import { CloudUploadOutlined, ReloadOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { useTranslation } from 'react-i18next'
import {
  clusterTaskApi,
  type ClusterTask,
  type ClusterTaskStatus,
  type InstallAgentReq
} from '../api/cluster_task'

/** SSH 认证方式：密码 or 私钥（二选一） */
type AuthMethod = 'password' | 'privateKey'

interface InstallAgentForm {
  /** 多 host 用换行/逗号/空白分隔，提交时拆成多次单机请求 */
  hosts: string
  port: number
  user: string
  auth_method: AuthMethod
  password?: string
  private_key?: string
  install_dir?: string
}

/** 解析 hosts textarea 文本：按换行/逗号/空白拆分 → trim → 去空 → 去重，保留输入顺序 */
function parseHosts(raw: string): string[] {
  if (!raw) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of raw.split(/[\s,;]+/)) {
    const h = part.trim()
    if (!h) continue
    if (seen.has(h)) continue
    seen.add(h)
    out.push(h)
  }
  return out
}

/**
 * ClusterTaskPage 集群任务管理
 *
 * 功能：
 *   - 列表展示集群任务（kind / status / progress / operator / 更新时间）
 *   - 表头"安装 Agent"按钮：弹出表单收集 SSH 凭据，调用 install_agent API
 *   - 行内查看详情：抽屉展示完整 log 与 target；运行中每 2s 自动轮询刷新
 */
const ClusterTaskPage: React.FC = () => {
  const { t } = useTranslation()
  const [rows, setRows] = useState<ClusterTask[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [loading, setLoading] = useState(false)
  const [installOpen, setInstallOpen] = useState(false)
  const [detail, setDetail] = useState<ClusterTask | null>(null)
  const detailTimer = useRef<number | null>(null)
  const [form] = Form.useForm<InstallAgentForm>()

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await clusterTaskApi.list({ page, size })
      setRows(data.list || [])
      setTotal(data.total || 0)
    } finally {
      setLoading(false)
    }
  }, [page, size])

  useEffect(() => {
    void load()
  }, [load])

  // 详情抽屉每 2s 刷新一次（运行中才轮询）
  useEffect(() => {
    if (!detail) {
      if (detailTimer.current) {
        window.clearInterval(detailTimer.current)
        detailTimer.current = null
      }
      return
    }
    if (detail.status === 'success' || detail.status === 'failed') {
      return
    }
    detailTimer.current = window.setInterval(async () => {
      try {
        const fresh = await clusterTaskApi.get(detail.id)
        setDetail(fresh)
        // 顺便同步列表里的进度
        setRows((prev) =>
          prev.map((x) => (x.id === fresh.id ? { ...x, ...fresh } : x))
        )
      } catch (e) {
        // 单次失败不打断，仍然继续轮询
        console.warn('refresh cluster task failed', e)
      }
    }, 2000)
    return () => {
      if (detailTimer.current) {
        window.clearInterval(detailTimer.current)
        detailTimer.current = null
      }
    }
  }, [detail])

  const onSubmitInstall = async () => {
    const v = await form.validateFields()
    const hosts = parseHosts(v.hosts)
    if (hosts.length === 0) {
      void message.error(t('clusterTask.hostRequired'))
      return
    }
    // 按选中的认证方式只下发对应字段，避免后端拿到两份凭据
    const isPwd = v.auth_method === 'password'
    if (isPwd && !v.password) {
      void message.error(t('clusterTask.passwordRequired'))
      return
    }
    if (!isPwd && !v.private_key) {
      void message.error(t('clusterTask.privateKeyRequired'))
      return
    }
    const shared: Omit<InstallAgentReq, 'host'> = {
      port: v.port,
      user: v.user,
      install_dir: v.install_dir,
      ...(isPwd
        ? { password: v.password }
        : { private_key: v.private_key })
    }
    // 一份凭据 fan-out 多台主机：每台一次 install_agent，并发提交，互不阻塞
    const tasks = await Promise.allSettled(
      hosts.map((host) => clusterTaskApi.installAgent({ ...shared, host }))
    )
    const okIds: number[] = []
    const failHosts: string[] = []
    tasks.forEach((r, i) => {
      if (r.status === 'fulfilled') {
        okIds.push(r.value.task_id)
      } else {
        failHosts.push(hosts[i])
      }
    })
    if (okIds.length > 0) {
      void message.success(
        t('clusterTask.submitBatchOk', { count: okIds.length })
      )
    }
    if (failHosts.length > 0) {
      void message.error(
        t('clusterTask.submitBatchFail', {
          count: failHosts.length,
          hosts: failHosts.join(', ')
        })
      )
    }
    if (okIds.length > 0) {
      setInstallOpen(false)
      form.resetFields()
      void load()
    }
  }

  const statusTag = (s: ClusterTaskStatus) => {
    const color =
      s === 'success'
        ? 'success'
        : s === 'failed'
        ? 'error'
        : s === 'running'
        ? 'processing'
        : 'default'
    return <Tag color={color}>{t(`clusterTask.status.${s}`)}</Tag>
  }

  const targetSummary = (t0: string) => {
    try {
      const o = JSON.parse(t0) as { host?: string; port?: number; user?: string }
      return `${o.user || ''}@${o.host || ''}:${o.port || 22}`
    } catch {
      return t0
    }
  }

  const columns: ColumnsType<ClusterTask> = useMemo(
    () => [
      { title: t('common.id'), dataIndex: 'id', width: 70 },
      {
        title: t('clusterTask.kind'),
        dataIndex: 'kind',
        width: 140,
        render: (k: string) => <Tag>{t(`clusterTask.kindLabel.${k}`, k)}</Tag>
      },
      {
        title: t('clusterTask.status.title'),
        dataIndex: 'status',
        width: 110,
        render: statusTag
      },
      {
        title: t('clusterTask.progress'),
        dataIndex: 'progress',
        width: 180,
        render: (p: number, row) => (
          <Progress
            percent={p}
            size="small"
            status={
              row.status === 'failed'
                ? 'exception'
                : row.status === 'success'
                ? 'success'
                : 'active'
            }
          />
        )
      },
      {
        title: t('clusterTask.target'),
        dataIndex: 'target',
        width: 220,
        render: (v: string) => (
          <Tooltip title={v}>
            <span>{targetSummary(v)}</span>
          </Tooltip>
        )
      },
      { title: t('clusterTask.operator'), dataIndex: 'operator', width: 110 },
      {
        title: t('clusterTask.updatedAt'),
        dataIndex: 'updated_at',
        width: 170,
        render: (v: string) => (v ? new Date(v).toLocaleString() : '-')
      },
      {
        title: t('common.actions'),
        width: 100,
        fixed: 'right',
        render: (_, row) => (
          <Button size="small" onClick={() => setDetail(row)}>
            {t('common.detail')}
          </Button>
        )
      }
    ],
    [t]
  )

  return (
    <Card
      title={t('clusterTask.title')}
      extra={
        <Space>
          <Button icon={<ReloadOutlined />} onClick={() => void load()}>
            {t('common.refresh')}
          </Button>
          <Button
            type="primary"
            icon={<CloudUploadOutlined />}
            onClick={() => setInstallOpen(true)}
          >
            {t('clusterTask.installAgent')}
          </Button>
        </Space>
      }
    >
      <Table<ClusterTask>
        rowKey="id"
        size="middle"
        dataSource={rows}
        columns={columns}
        loading={loading}
        pagination={{
          current: page,
          pageSize: size,
          total,
          showSizeChanger: true,
          onChange: (p, s) => {
            setPage(p)
            setSize(s)
          }
        }}
        scroll={{ x: 1200 }}
      />

      <Modal
        title={t('clusterTask.installAgent')}
        open={installOpen}
        onCancel={() => setInstallOpen(false)}
        onOk={() => void onSubmitInstall()}
        okText={t('clusterTask.submit')}
        cancelText={t('common.cancel')}
        width={680}
        destroyOnClose
      >
        <Form<InstallAgentForm>
          form={form}
          layout="vertical"
          initialValues={{
            port: 22,
            install_dir: '/opt/secr-agent',
            auth_method: 'password'
          }}
        >
          <Form.Item
            label={t('clusterTask.hosts')}
            name="hosts"
            rules={[{ required: true, message: t('clusterTask.hostRequired') }]}
            extra={t('clusterTask.hostsHint')}
          >
            <Input.TextArea
              rows={4}
              placeholder={'10.0.0.1\n10.0.0.2\n10.0.0.3'}
            />
          </Form.Item>
          <Space.Compact style={{ width: '100%' }}>
            <Form.Item
              label={t('clusterTask.port')}
              name="port"
              style={{ width: 140 }}
              rules={[{ required: true }]}
            >
              <InputNumber min={1} max={65535} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item
              label={t('clusterTask.user')}
              name="user"
              style={{ flex: 1, marginLeft: 12 }}
              rules={[{ required: true }]}
            >
              <Input placeholder="root" />
            </Form.Item>
          </Space.Compact>
          <Form.Item
            label={t('clusterTask.authMethod')}
            name="auth_method"
            rules={[{ required: true }]}
          >
            <Radio.Group
              optionType="button"
              buttonStyle="solid"
              onChange={(e) => {
                // 切换时清空另一侧凭据，避免下发到后端
                if (e.target.value === 'password') {
                  form.setFieldsValue({ private_key: undefined })
                } else {
                  form.setFieldsValue({ password: undefined })
                }
              }}
              options={[
                { label: t('clusterTask.authPassword'), value: 'password' },
                { label: t('clusterTask.authPrivateKey'), value: 'privateKey' }
              ]}
            />
          </Form.Item>
          <Form.Item
            noStyle
            shouldUpdate={(prev, next) => prev.auth_method !== next.auth_method}
          >
            {({ getFieldValue }) => {
              const m: AuthMethod = getFieldValue('auth_method') || 'password'
              return m === 'password' ? (
                <Form.Item
                  label={t('clusterTask.password')}
                  name="password"
                  rules={[
                    { required: true, message: t('clusterTask.passwordRequired') }
                  ]}
                >
                  <Input.Password placeholder={t('clusterTask.passwordPh')} />
                </Form.Item>
              ) : (
                <Form.Item
                  label={t('clusterTask.privateKey')}
                  name="private_key"
                  rules={[
                    {
                      required: true,
                      message: t('clusterTask.privateKeyRequired')
                    }
                  ]}
                  extra={t('clusterTask.privateKeyHint')}
                >
                  <Input.TextArea rows={6} placeholder={'-----BEGIN OPENSSH PRIVATE KEY-----\n...'} />
                </Form.Item>
              )
            }}
          </Form.Item>
          <Form.Item label={t('clusterTask.installDir')} name="install_dir">
            <Input placeholder="/opt/secr-agent" />
          </Form.Item>
          {/* agent.yaml 由 server 从"全局配置 → Agent 配置"实时组装，UI 不再提供覆盖入口 */}
        </Form>
      </Modal>

      <Drawer
        title={
          detail
            ? `${t('clusterTask.title')} #${detail.id}`
            : t('clusterTask.title')
        }
        open={!!detail}
        onClose={() => setDetail(null)}
        width={720}
      >
        {detail && (
          <div>
            <Space style={{ marginBottom: 12 }}>
              {statusTag(detail.status)}
              <Tag>{detail.kind}</Tag>
              <Typography.Text type="secondary">
                {targetSummary(detail.target)}
              </Typography.Text>
            </Space>
            <Progress
              percent={detail.progress}
              status={
                detail.status === 'failed'
                  ? 'exception'
                  : detail.status === 'success'
                  ? 'success'
                  : 'active'
              }
            />
            <Typography.Title level={5} style={{ marginTop: 16 }}>
              {t('clusterTask.log')}
            </Typography.Title>
            <pre
              style={{
                background: '#0f172a',
                color: '#e2e8f0',
                padding: 12,
                borderRadius: 4,
                maxHeight: 360,
                overflow: 'auto',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-all',
                fontSize: 12,
                lineHeight: 1.5
              }}
            >
              {detail.log || '(no logs yet)'}
            </pre>
            {detail.result && (
              <>
                <Typography.Title level={5}>
                  {t('clusterTask.result')}
                </Typography.Title>
                <Typography.Paragraph copyable>
                  {detail.result}
                </Typography.Paragraph>
              </>
            )}
          </div>
        )}
      </Drawer>
    </Card>
  )
}

export default ClusterTaskPage
