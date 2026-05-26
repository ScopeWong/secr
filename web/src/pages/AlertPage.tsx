import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Button,
  Card,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Radio,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import { alertApi } from '../api/alert'
import type { AlertChannel, AlertChannelType, AlertConfig, AlertEvent } from '../api/types'

const { Paragraph } = Typography

const EVENT_TYPES = [
  'node.offline',
  'node.env_missing',
  'task.failed',
  'task.timeout'
]

/**
 * SECRET_MASK —— M8.5：与 server 端 `service.SecretMask` 字面值保持一致。
 *
 * 后端在 `ListChannels` 返回时，把 smtp.password / wecombot.hook_url 等敏感
 * 字段替换为该占位符；前端在"编辑提交"时若用户没修改这些字段（仍为该占位符
 * 原文），不应把占位符当作真实值下发——后端 `MergeChannelConfigSecret` 会
 * 在写库前用 DB 原值回填，前端这里仅作 UX 提示与可视化。
 */
const SECRET_MASK = '••••••'

const STATUS_COLOR: Record<string, string> = {
  sent: 'success',
  failed: 'error',
  suppressed: 'default'
}

const AlertPage: React.FC = () => {
  const { t } = useTranslation()
  return (
    <Tabs
      items={[
        {
          key: 'channels',
          label: t('alert.channels'),
          children: <ChannelsPanel />
        },
        {
          key: 'events',
          label: t('alert.events'),
          children: <EventsPanel />
        }
      ]}
    />
  )
}

// ===================== Channels =====================

interface SmtpFormValues {
  host: string
  port: number
  username: string
  password: string
  from: string
  to: string // comma separated
  use_tls: boolean
}
interface WeComFormValues {
  hook_url: string
}

interface ChannelFormValues {
  name: string
  type: AlertChannelType
  enabled: boolean
  edit_mode: 'form' | 'json'
  config_text: string
  smtp: SmtpFormValues
  wecom: WeComFormValues
}

const defaultSmtp: SmtpFormValues = {
  host: '',
  port: 465,
  username: '',
  password: '',
  from: '',
  to: '',
  use_tls: true
}
const defaultWecom: WeComFormValues = { hook_url: '' }

const ChannelsPanel: React.FC = () => {
  const { t } = useTranslation()
  const [rows, setRows] = useState<AlertChannel[]>([])
  const [loading, setLoading] = useState(false)
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState<AlertChannel | null>(null)
  const [form] = Form.useForm<ChannelFormValues>()

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await alertApi.listChannels()
      setRows(data.list || [])
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const exampleForType = (typ: AlertChannelType): string =>
    typ === 'smtp' ? t('alert.smtpExample') : t('alert.wecomExample')

  // 切换 type / 切到 JSON 模式时，若 config_text 还是另一类型的示例或为空，
  // 则同步成当前 type 的示例，避免出现“选 SMTP 但 JSON 显示企微示例”的情况。
  const onValuesChange = (
    changed: Partial<ChannelFormValues>,
    all: ChannelFormValues
  ) => {
    const typeChanged = Object.prototype.hasOwnProperty.call(changed, 'type')
    const modeChanged = Object.prototype.hasOwnProperty.call(
      changed,
      'edit_mode'
    )
    if (!typeChanged && !modeChanged) return
    const typ = all.type
    if (!typ) return
    const cur = (all.config_text || '').trim()
    const smtpEx = t('alert.smtpExample').trim()
    const wecomEx = t('alert.wecomExample').trim()
    // 仅当当前内容为空，或仍是任一“示例”原文时，才自动覆盖；用户已自行编辑则保留。
    if (cur === '' || cur === smtpEx || cur === wecomEx) {
      form.setFieldsValue({ config_text: exampleForType(typ) })
    }
  }

  // 构造请求体里的 `config` oneof：按 type 选 smtp / wecombot；返回 null 表示 JSON 解析失败。
  const buildConfigFromForm = (v: ChannelFormValues): AlertConfig | null => {
    if (v.edit_mode === 'json') {
      // JSON 模式：用户直接编辑当前 type 的 inner config（不含 type 包裹），
      // 比如 SMTP 模式下文本就是 `{host,port,...}`，WeCom 模式下就是 `{hook_url}`。
      let parsed: Record<string, unknown> = {}
      try {
        parsed = JSON.parse(v.config_text) as Record<string, unknown>
      } catch {
        void message.error(t('common.invalidJson'))
        return null
      }
      if (v.type === 'smtp') {
        const to = parsed.to
        return {
          smtp: {
            host: String(parsed.host ?? ''),
            port: Number(parsed.port ?? 0),
            username: String(parsed.username ?? ''),
            password: String(parsed.password ?? ''),
            from: String(parsed.from ?? ''),
            to: Array.isArray(to)
              ? (to as string[])
              : typeof to === 'string'
              ? (to as string)
                  .split(',')
                  .map((s) => s.trim())
                  .filter(Boolean)
              : [],
            use_tls: !!parsed.use_tls,
            use_ssl: !!parsed.use_ssl
          }
        }
      }
      // WeCom：兼容用户在 JSON 中误写 webhook_url 老字段名 → 自动迁移到 hook_url。
      const hookUrl =
        (parsed.hook_url as string | undefined) ??
        (parsed.webhook_url as string | undefined) ??
        ''
      return { wecombot: { hook_url: String(hookUrl) } }
    }
    if (v.type === 'smtp') {
      return {
        smtp: {
          host: v.smtp.host,
          port: Number(v.smtp.port),
          username: v.smtp.username,
          password: v.smtp.password,
          from: v.smtp.from,
          to: v.smtp.to
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          use_tls: v.smtp.use_tls
        }
      }
    }
    return { wecombot: { hook_url: v.wecom.hook_url } }
  }

  const openCreate = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({
      type: 'wecom',
      enabled: true,
      edit_mode: 'form',
      config_text: exampleForType('wecom'),
      smtp: { ...defaultSmtp },
      wecom: { ...defaultWecom }
    })
    setOpen(true)
  }

  // parseChannelToForm —— 后端使用 oneof config，按 type 从 row.config 中挑对应分支。
  const parseChannelToForm = (
    row: AlertChannel
  ): { smtp: SmtpFormValues; wecom: WeComFormValues } => {
    if (row.type === 'smtp') {
      const s = row.config?.smtp ?? {}
      return {
        smtp: {
          host: s.host ?? '',
          port: Number(s.port ?? 465),
          username: s.username ?? '',
          password: s.password ?? '',
          from: s.from ?? '',
          to: Array.isArray(s.to) ? s.to.join(',') : '',
          use_tls: s.use_tls ?? true
        },
        wecom: { ...defaultWecom }
      }
    }
    const w = row.config?.wecombot ?? {}
    return {
      smtp: { ...defaultSmtp },
      wecom: { hook_url: w.hook_url ?? '' }
    }
  }

  // channelToJsonText —— 编辑态切到 JSON 模式时展示当前 type 的 inner config JSON。
  // 与 i18n 中的 *Example 结构一致（不含 type/包裹键）。
  const channelToJsonText = (row: AlertChannel): string => {
    if (row.type === 'smtp') {
      const s = row.config?.smtp ?? {}
      return JSON.stringify(
        {
          host: s.host ?? '',
          port: Number(s.port ?? 0),
          username: s.username ?? '',
          password: s.password ?? '',
          from: s.from ?? '',
          to: s.to ?? [],
          use_tls: s.use_tls ?? false,
          use_ssl: s.use_ssl ?? false
        },
        null,
        0
      )
    }
    const w = row.config?.wecombot ?? {}
    return JSON.stringify({ hook_url: w.hook_url ?? '' })
  }

  const openEdit = (row: AlertChannel) => {
    setEditing(row)
    const parsed = parseChannelToForm(row)
    form.setFieldsValue({
      name: row.name,
      type: row.type,
      enabled: row.enabled,
      edit_mode: 'form',
      config_text: channelToJsonText(row),
      smtp: parsed.smtp,
      wecom: parsed.wecom
    })
    setOpen(true)
  }

  const submit = async () => {
    const v = await form.validateFields()
    const cfg = buildConfigFromForm(v)
    if (!cfg) return
    // server 端 AlertChannel.config 为 oneof，请求体直接嵌套传递。
    if (editing) {
      await alertApi.updateChannel(editing.id, {
        type: v.type, // 必传：server 按 type 重新拼 config 落库
        name: v.name,
        enabled: v.enabled,
        config: cfg
      })
    } else {
      await alertApi.createChannel({
        name: v.name,
        type: v.type,
        enabled: v.enabled,
        config: cfg
      })
    }
    void message.success(t('common.success'))
    setOpen(false)
    void load()
  }

  const onTest = async (row: AlertChannel) => {
    await alertApi.testChannel(row.id)
    void message.success(t('common.success'))
  }
  const onToggle = async (row: AlertChannel, enabled: boolean) => {
    await alertApi.updateChannel(row.id, { enabled })
    void load()
  }
  const onDelete = async (row: AlertChannel) => {
    await alertApi.deleteChannel(row.id)
    void message.success(t('common.success'))
    void load()
  }

  const typeText = (typ: AlertChannelType) =>
    typ === 'smtp' ? t('alert.typeSmtp') : t('alert.typeWecom')

  const columns: ColumnsType<AlertChannel> = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    { title: t('alert.name'), dataIndex: 'name' },
    {
      title: t('alert.type'),
      dataIndex: 'type',
      width: 200,
      render: (typ: AlertChannelType) => typeText(typ)
    },
    {
      title: t('alert.enabled'),
      dataIndex: 'enabled',
      width: 100,
      render: (v: boolean, row) => (
        <Switch checked={v} onChange={(c) => void onToggle(row, c)} />
      )
    },
    {
      title: t('node.actions'),
      width: 240,
      render: (_, row) => (
        <Space>
          <Button size="small" onClick={() => openEdit(row)}>
            {t('common.edit')}
          </Button>
          <Button size="small" onClick={() => void onTest(row)}>
            {t('alert.test')}
          </Button>
          <Popconfirm
            title={t('alert.confirmDelete')}
            okText={t('common.confirm')}
            cancelText={t('common.cancel')}
            onConfirm={() => void onDelete(row)}
          >
            <Button size="small" danger>
              {t('common.delete')}
            </Button>
          </Popconfirm>
        </Space>
      )
    }
  ]

  return (
    <Card
      title={t('alert.channels')}
      extra={
        <Space>
          <Button onClick={() => void load()}>{t('common.refresh')}</Button>
          <Button type="primary" onClick={openCreate}>
            {t('alert.create')}
          </Button>
        </Space>
      }
    >
      <Table<AlertChannel>
        rowKey="id"
        loading={loading}
        dataSource={rows}
        columns={columns}
      />
      <Modal
        open={open}
        title={editing ? t('common.edit') : t('alert.create')}
        onCancel={() => setOpen(false)}
        onOk={() => void submit()}
        okText={t('common.save')}
        cancelText={t('common.cancel')}
        destroyOnClose
        width={680}
      >
        <Form<ChannelFormValues>
          form={form}
          layout="vertical"
          onValuesChange={onValuesChange}
        >
          <Form.Item
            label={t('alert.name')}
            name="name"
            rules={[{ required: true, max: 64 }]}
          >
            <Input maxLength={64} />
          </Form.Item>
          <Form.Item
            label={t('alert.type')}
            name="type"
            rules={[{ required: true }]}
          >
            <Select<AlertChannelType>
              disabled={!!editing}
              options={[
                { value: 'smtp', label: t('alert.typeSmtp') },
                { value: 'wecom', label: t('alert.typeWecom') }
              ]}
            />
          </Form.Item>
          <Form.Item
            label={t('alert.enabled')}
            name="enabled"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>

          <Form.Item label={t('alert.formMode')} name="edit_mode">
            <Radio.Group optionType="button" buttonStyle="solid">
              <Radio.Button value="form">{t('alert.formForm')}</Radio.Button>
              <Radio.Button value="json">{t('alert.formJson')}</Radio.Button>
            </Radio.Group>
          </Form.Item>

          <Form.Item
            noStyle
            shouldUpdate={(p, c) =>
              p.edit_mode !== c.edit_mode || p.type !== c.type
            }
          >
            {({ getFieldValue }) => {
              const mode = getFieldValue('edit_mode') as 'form' | 'json'
              const typ = getFieldValue('type') as AlertChannelType
              if (mode === 'json') {
                return (
                  <Form.Item
                    label={t('alert.config')}
                    name="config_text"
                    rules={[{ required: true }]}
                  >
                    <Input.TextArea rows={6} />
                  </Form.Item>
                )
              }
              if (typ === 'smtp') {
                return (
                  <>
                    <Space style={{ display: 'flex' }} size={12}>
                      <Form.Item
                        label={t('alert.smtpFields.host')}
                        name={['smtp', 'host']}
                        rules={[{ required: true }]}
                        style={{ flex: 1 }}
                      >
                        <Input placeholder="smtp.example.com" />
                      </Form.Item>
                      <Form.Item
                        label={t('alert.smtpFields.port')}
                        name={['smtp', 'port']}
                        rules={[{ required: true }]}
                        style={{ width: 120 }}
                      >
                        <InputNumber min={1} max={65535} style={{ width: '100%' }} />
                      </Form.Item>
                      <Form.Item
                        label={t('alert.smtpFields.useTls')}
                        name={['smtp', 'use_tls']}
                        valuePropName="checked"
                      >
                        <Switch />
                      </Form.Item>
                    </Space>
                    <Space style={{ display: 'flex' }} size={12}>
                      <Form.Item
                        label={t('alert.smtpFields.username')}
                        name={['smtp', 'username']}
                        style={{ flex: 1 }}
                      >
                        <Input />
                      </Form.Item>
                      <Form.Item
                        label={t('alert.smtpFields.password')}
                        name={['smtp', 'password']}
                        style={{ flex: 1 }}
                        extra={
                          editing ? t('alert.secretKeepHint') : undefined
                        }
                      >
                        <Input.Password
                          placeholder={editing ? SECRET_MASK : undefined}
                          autoComplete="new-password"
                        />
                      </Form.Item>
                    </Space>
                    <Form.Item
                      label={t('alert.smtpFields.from')}
                      name={['smtp', 'from']}
                      rules={[{ required: true, type: 'email' }]}
                    >
                      <Input placeholder="alert@your.com" />
                    </Form.Item>
                    <Form.Item
                      label={t('alert.smtpFields.to')}
                      name={['smtp', 'to']}
                      rules={[{ required: true }]}
                    >
                      <Input placeholder="ops@your.com,oncall@your.com" />
                    </Form.Item>
                  </>
                )
              }
              return (
                <Form.Item
                  label={t('alert.wecomFields.webhookUrl')}
                  name={['wecom', 'hook_url']}
                  extra={
                    editing ? t('alert.secretKeepHint') : undefined
                  }
                  rules={[
                    { required: true },
                    {
                      validator: (_, v?: string) => {
                        if (!v) return Promise.resolve()
                        // 编辑态保留占位符直接放行；提交时后端会回填真值。
                        if (v === SECRET_MASK) return Promise.resolve()
                        return /^https?:\/\//.test(v)
                          ? Promise.resolve()
                          : Promise.reject(new Error(t('common.invalidUrl')))
                      }
                    }
                  ]}
                >
                  <Input placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..." />
                </Form.Item>
              )
            }}
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  )
}

// ===================== Events =====================

const EventsPanel: React.FC = () => {
  const { t } = useTranslation()
  const [rows, setRows] = useState<AlertEvent[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [eventType, setEventType] = useState<string | undefined>()
  const [targetId, setTargetId] = useState('')
  const [channels, setChannels] = useState<AlertChannel[]>([])
  const [detailRow, setDetailRow] = useState<AlertEvent | null>(null)

  const channelMap = useMemo(() => {
    const m: Record<string, string> = {}
    for (const c of channels) m[String(c.id)] = c.name
    return m
  }, [channels])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await alertApi.listEvents({
        page,
        size,
        event_type: eventType,
        target_id: targetId || undefined
      })
      setRows(data.list || [])
      setTotal(data.total || 0)
    } finally {
      setLoading(false)
    }
  }, [page, size, eventType, targetId])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    void alertApi.listChannels().then((d) => setChannels(d.list || []))
  }, [])

  const eventTypeLabel = (e: string) => {
    const k = `alert.eventTypes.${e}` as const
    const tr = t(k)
    return tr === k ? e : tr
  }

  const statusText = (s: string) =>
    s === 'sent'
      ? t('alert.statusSent')
      : s === 'failed'
      ? t('alert.statusFailed')
      : t('alert.statusSuppressed')

  const formatChannels = (ids: string) => {
    if (!ids) return '-'
    return ids
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
      .map((id) => channelMap[id] || id)
      .join(', ')
  }

  const columns: ColumnsType<AlertEvent> = [
    {
      title: t('alert.createdAt'),
      dataIndex: 'created_at',
      width: 170,
      render: (v: string) => (v ? dayjs(v).format('YYYY-MM-DD HH:mm:ss') : '-')
    },
    {
      title: t('alert.eventType'),
      dataIndex: 'event_type',
      width: 160,
      render: (v: string) => <Tag color="geekblue">{eventTypeLabel(v)}</Tag>
    },
    {
      title: t('alert.targetId'),
      dataIndex: 'target_id',
      width: 200,
      ellipsis: true
    },
    {
      title: t('alert.severity'),
      dataIndex: 'severity',
      width: 100,
      render: (s: string) => (
        <Tag
          color={
            s === 'critical'
              ? 'red'
              : s === 'warning'
              ? 'orange'
              : s === 'info'
              ? 'blue'
              : 'default'
          }
        >
          {s}
        </Tag>
      )
    },
    {
      title: t('alert.titleField'),
      dataIndex: 'title',
      ellipsis: true,
      render: (v: string, row) => <a onClick={() => setDetailRow(row)}>{v}</a>
    },
    {
      title: t('alert.channels_label'),
      dataIndex: 'channel_ids',
      width: 180,
      render: (v: string) => formatChannels(v)
    },
    {
      title: t('alert.status'),
      dataIndex: 'status',
      width: 110,
      render: (s: string) => (
        <Tag color={STATUS_COLOR[s] || 'default'}>{statusText(s)}</Tag>
      )
    }
  ]

  return (
    <Card
      title={t('alert.events')}
      extra={
        <Space>
          <Select<string>
            allowClear
            placeholder={t('alert.eventType')}
            value={eventType}
            onChange={(v) => {
              setEventType(v)
              setPage(1)
            }}
            options={EVENT_TYPES.map((e) => ({
              value: e,
              label: eventTypeLabel(e)
            }))}
            style={{ width: 200 }}
          />
          <Input
            allowClear
            placeholder={t('alert.targetId')}
            value={targetId}
            onChange={(e) => setTargetId(e.target.value)}
            style={{ width: 180 }}
          />
          <Button onClick={() => void load()}>{t('common.refresh')}</Button>
        </Space>
      }
    >
      <Table<AlertEvent>
        rowKey="id"
        size="middle"
        loading={loading}
        dataSource={rows}
        columns={columns}
        scroll={{ x: 1200 }}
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
      />
      <Drawer
        title={t('alert.titleField')}
        open={!!detailRow}
        width={520}
        onClose={() => setDetailRow(null)}
      >
        {detailRow && (
          <>
            <Paragraph>
              <strong>{t('alert.createdAt')}: </strong>
              {detailRow.created_at}
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.eventType')}: </strong>
              <Tag color="geekblue">{eventTypeLabel(detailRow.event_type)}</Tag>
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.targetId')}: </strong>
              {detailRow.target_id || '-'}
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.severity')}: </strong>
              {detailRow.severity}
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.status')}: </strong>
              <Tag color={STATUS_COLOR[detailRow.status] || 'default'}>
                {statusText(detailRow.status)}
              </Tag>
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.channels_label')}: </strong>
              {formatChannels(detailRow.channel_ids)}
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.titleField')}: </strong>
              {detailRow.title}
            </Paragraph>
            <Paragraph>
              <strong>{t('alert.message')}: </strong>
            </Paragraph>
            <pre
              style={{
                background: '#f5f5f5',
                padding: 12,
                borderRadius: 4,
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-all'
              }}
            >
              {detailRow.message}
            </pre>
          </>
        )}
      </Drawer>
    </Card>
  )
}

export default AlertPage
