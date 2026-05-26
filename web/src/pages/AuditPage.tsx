import React, { useCallback, useEffect, useState } from 'react'
import {
  Button,
  Card,
  DatePicker,
  Drawer,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Typography
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useTranslation } from 'react-i18next'
import dayjs, { type Dayjs } from 'dayjs'
import { auditApi } from '../api/audit'
import type { AuditLog } from '../api/types'

const { RangePicker } = DatePicker
const { Paragraph } = Typography

// ACTIONS / TARGETS：与 server/internal/audit/audit.go + biz/* 中实际写入的值保持一致。
// 历史上前端这里曾写过 node_register / node_enable / ... 这种"前端约定"的值，
// 但后端实际写入的是 register / enable / ws_toggle / namespace_create / task_group_*，
// 导致下拉筛选完全筛不出数据 + 标签退化为原始字符串（中英文混杂）。
// 这里统一以"后端真实写入值"为准；i18n key 与之一一对应。
const ACTIONS = [
  // 节点
  'register',
  'enable',
  'disable',
  'delete',
  'ws_toggle',
  // 任务
  'task_create',
  'task_cancel',
  'task_rerun',
  'task_finish',
  'task_callback',
  // 配置
  'config_update',
  // 命名空间
  'namespace_create',
  'namespace_update',
  'namespace_delete',
  'namespace_bind_nodes',
  // 任务组
  'task_group_create',
  'task_group_update',
  'task_group_delete',
  'task_group_submit',
  'task_group_attach',
  'task_group_detach',
  // 告警
  'alert_channel_create',
  'alert_channel_update',
  'alert_channel_delete',
  'alert_trigger'
]

const TARGETS = [
  'node',
  'task',
  'task_group',
  'namespace',
  'config',
  'alert_channel',
  'alert_event'
]

// 标签颜色：未列出的 action 走 'default'，不会报错
const ACTION_COLOR: Record<string, string> = {
  register: 'processing',
  enable: 'success',
  disable: 'warning',
  delete: 'error',
  ws_toggle: 'geekblue',
  task_create: 'blue',
  task_cancel: 'default',
  task_rerun: 'cyan',
  task_finish: 'success',
  task_callback: 'geekblue',
  config_update: 'gold',
  namespace_create: 'blue',
  namespace_update: 'gold',
  namespace_delete: 'error',
  namespace_bind_nodes: 'cyan',
  task_group_create: 'blue',
  task_group_update: 'gold',
  task_group_delete: 'error',
  task_group_submit: 'processing',
  task_group_attach: 'cyan',
  task_group_detach: 'default',
  alert_channel_create: 'blue',
  alert_channel_update: 'gold',
  alert_channel_delete: 'error',
  alert_trigger: 'magenta'
}

const tryPretty = (s?: string): string => {
  if (!s) return '-'
  try {
    return JSON.stringify(JSON.parse(s), null, 2)
  } catch {
    return s
  }
}

const AuditPage: React.FC = () => {
  const { t } = useTranslation()
  const [rows, setRows] = useState<AuditLog[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [operator, setOperator] = useState('')
  const [action, setAction] = useState<string | undefined>()
  const [targetType, setTargetType] = useState<string | undefined>()
  const [targetId, setTargetId] = useState('')
  const [range, setRange] = useState<[Dayjs | null, Dayjs | null] | null>(null)
  const [detailRow, setDetailRow] = useState<AuditLog | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await auditApi.list({
        page,
        size,
        operator: operator || undefined,
        action,
        target_type: targetType,
        target_id: targetId || undefined,
        start_at: range?.[0] ? range[0].toISOString() : undefined,
        end_at: range?.[1] ? range[1].toISOString() : undefined
      })
      setRows(data.list || [])
      setTotal(data.total || 0)
    } finally {
      setLoading(false)
    }
  }, [page, size, operator, action, targetType, targetId, range])

  useEffect(() => {
    void load()
  }, [load])

  const actionLabel = (a: string) => {
    const k = `audit.actions.${a}` as const
    const tr = t(k)
    return tr === k ? a : tr
  }
  const targetLabel = (a: string) => {
    const k = `audit.targets.${a}` as const
    const tr = t(k)
    return tr === k ? a : tr
  }

  const columns: ColumnsType<AuditLog> = [
    {
      title: t('audit.createdAt'),
      dataIndex: 'created_at',
      width: 170,
      render: (v: string) => (v ? dayjs(v).format('YYYY-MM-DD HH:mm:ss') : '-')
    },
    { title: t('audit.operator'), dataIndex: 'operator', width: 130 },
    {
      title: t('audit.action'),
      dataIndex: 'action',
      width: 160,
      render: (a: string) => (
        <Tag color={ACTION_COLOR[a] || 'default'}>{actionLabel(a)}</Tag>
      )
    },
    {
      title: t('audit.targetType'),
      dataIndex: 'target_type',
      width: 120,
      render: (a: string) => targetLabel(a)
    },
    {
      title: t('audit.targetId'),
      dataIndex: 'target_id',
      width: 200,
      ellipsis: true
    },
    {
      title: t('audit.detail'),
      dataIndex: 'detail',
      ellipsis: true,
      render: (v: string, row) =>
        v ? (
          <a onClick={() => setDetailRow(row)}>{v}</a>
        ) : (
          '-'
        )
    }
  ]

  return (
    <Card
      title={t('audit.title')}
      extra={
        <Space wrap>
          <Input
            placeholder={t('audit.operator')}
            value={operator}
            onChange={(e) => setOperator(e.target.value)}
            style={{ width: 130 }}
            allowClear
          />
          <Select<string>
            placeholder={t('audit.action')}
            value={action}
            allowClear
            onChange={(v) => setAction(v)}
            options={ACTIONS.map((a) => ({ value: a, label: actionLabel(a) }))}
            style={{ width: 200 }}
          />
          <Select<string>
            placeholder={t('audit.targetType')}
            value={targetType}
            allowClear
            onChange={(v) => setTargetType(v)}
            options={TARGETS.map((a) => ({ value: a, label: targetLabel(a) }))}
            style={{ width: 160 }}
          />
          <Input
            placeholder={t('audit.targetId')}
            value={targetId}
            onChange={(e) => setTargetId(e.target.value)}
            style={{ width: 180 }}
            allowClear
          />
          <RangePicker
            showTime
            value={range}
            onChange={(v) => setRange(v as [Dayjs | null, Dayjs | null])}
          />
          <Button
            type="primary"
            onClick={() => {
              setPage(1)
              void load()
            }}
          >
            {t('common.search')}
          </Button>
        </Space>
      }
    >
      <Table<AuditLog>
        rowKey="id"
        size="middle"
        loading={loading}
        dataSource={rows}
        columns={columns}
        scroll={{ x: 1100 }}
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
        title={t('audit.detail')}
        open={!!detailRow}
        width={520}
        onClose={() => setDetailRow(null)}
      >
        {detailRow && (
          <>
            <Paragraph>
              <strong>{t('audit.createdAt')}: </strong>
              {detailRow.created_at}
            </Paragraph>
            <Paragraph>
              <strong>{t('audit.operator')}: </strong>
              {detailRow.operator}
            </Paragraph>
            <Paragraph>
              <strong>{t('audit.action')}: </strong>
              <Tag color={ACTION_COLOR[detailRow.action] || 'default'}>
                {actionLabel(detailRow.action)}
              </Tag>
            </Paragraph>
            <Paragraph>
              <strong>{t('audit.targetType')}: </strong>
              {targetLabel(detailRow.target_type)}
            </Paragraph>
            <Paragraph>
              <strong>{t('audit.targetId')}: </strong>
              {detailRow.target_id || '-'}
            </Paragraph>
            <Paragraph>
              <strong>{t('audit.detail')}: </strong>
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
              {tryPretty(detailRow.detail)}
            </pre>
          </>
        )}
      </Drawer>
    </Card>
  )
}

export default AuditPage
