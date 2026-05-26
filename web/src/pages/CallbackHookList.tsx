/**
 * CallbackHookList.tsx —— 任务回调方式管理页（M11）。
 *
 * 列表（按 type 过滤 + 按 name 关键字搜索）、新建、编辑、删除（二次确认，删除会
 * 同步级联清理任务关联）、试连（mysql Ping / http 探活）。
 *
 * 所有接口走 proto 路由 `/api/v1/callbacks/hooks/*`（见 api/callbackHook.ts）。
 */

import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Radio,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useTranslation } from 'react-i18next'
import { callbackHookApi } from '../api/callbackHook'
import type {
  CallbackHook,
  CallbackHttpPostConfig,
  CallbackMySQLConfig
} from '../api/types'
import {
  CallbackHttpPayloadPanel,
  CallbackMySQLFieldsPanel
} from '../components/CallbackPayloadHelp'

// 编辑表单的内部状态（mysql / http 字段并列存在，按 type 取用对应那一组）。
interface HookFormValues {
  name: string
  type: 'mysql' | 'http'
  /** per-hook 重试策略；0/留空表示走全局默认（GlobalConfig.default_callback_*） */
  max_retry_num?: number
  retry_interval_millisecond?: number
  // MySQL
  mysql_host?: string
  mysql_port?: number
  mysql_username?: string
  mysql_password?: string
  mysql_database?: string
  mysql_sql_template?: string
  // HTTP
  http_callback_url?: string
  http_callback_auth?: '' | 'bearer' | 'basic'
  http_callback_cred?: string
}

/** 把 antd Form 值聚合为 proto Create/Update 请求结构。 */
const formToReq = (
  v: HookFormValues
): {
  name: string
  type: 'mysql' | 'http'
  mysql?: CallbackMySQLConfig
  http?: CallbackHttpPostConfig
  max_retry_num?: number
  retry_interval_millisecond?: number
} => {
  const base = {
    name: v.name.trim(),
    type: v.type,
    max_retry_num: v.max_retry_num ?? 0,
    retry_interval_millisecond: v.retry_interval_millisecond ?? 0
  }
  if (v.type === 'mysql') {
    return {
      ...base,
      mysql: {
        host: v.mysql_host || '',
        port: v.mysql_port || 0,
        username: v.mysql_username || '',
        password: v.mysql_password || '',
        database: v.mysql_database || '',
        sql_template: v.mysql_sql_template || ''
      }
    }
  }
  return {
    ...base,
    http: {
      callback_url: v.http_callback_url || '',
      callback_auth: v.http_callback_auth || '',
      callback_cred: v.http_callback_cred || ''
    }
  }
}

/** 把后端 CallbackHook 还原为 Form 初值。 */
const hookToForm = (h: CallbackHook): HookFormValues => {
  const m = h.mysql || {}
  const p = h.http || {}
  return {
    name: h.name,
    type: h.type,
    max_retry_num: h.max_retry_num ?? 0,
    retry_interval_millisecond: h.retry_interval_millisecond ?? 0,
    mysql_host: m.host,
    mysql_port: m.port,
    mysql_username: m.username,
    mysql_password: m.password,
    mysql_database: m.database,
    mysql_sql_template: m.sql_template,
    http_callback_url: p.callback_url,
    http_callback_auth: p.callback_auth || '',
    http_callback_cred: p.callback_cred
  }
}

const CallbackHookListPage: React.FC = () => {
  const { t } = useTranslation()

  const [list, setList] = useState<CallbackHook[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [typeFilter, setTypeFilter] = useState<'mysql' | 'http' | ''>('')

  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<CallbackHook | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [testing, setTesting] = useState(false)
  const [form] = Form.useForm<HookFormValues>()

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const resp = await callbackHookApi.list({
        type: typeFilter || undefined,
        keyword: keyword || undefined,
        page,
        size
      })
      setList(resp.list || [])
      setTotal(resp.total || 0)
    } finally {
      setLoading(false)
    }
  }, [typeFilter, keyword, page, size])

  useEffect(() => {
    void load()
  }, [load])

  const openCreate = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({
      type: 'mysql',
      mysql_host: '127.0.0.1',
      mysql_port: 3306,
      http_callback_auth: ''
    })
    setModalOpen(true)
  }

  const openEdit = (row: CallbackHook) => {
    setEditing(row)
    form.resetFields()
    form.setFieldsValue(hookToForm(row))
    setModalOpen(true)
  }

  const onSubmit = async () => {
    const v = await form.validateFields()
    setSubmitting(true)
    try {
      const req = formToReq(v)
      if (editing) {
        await callbackHookApi.update(editing.id, req)
        void message.success(t('common.success'))
      } else {
        const created = await callbackHookApi.create(req)
        // 命中 hash 复用时，server 仍返回既有 hook（id 已存在），给个友好提示
        const reused = list.some((h) => h.id === created.id)
        if (reused) {
          void message.success(t('callbackHook.createdReused'))
        } else {
          void message.success(t('common.success'))
        }
      }
      setModalOpen(false)
      void load()
    } finally {
      setSubmitting(false)
    }
  }

  const onDelete = async (row: CallbackHook) => {
    await callbackHookApi.remove(row.id)
    void message.success(t('common.success'))
    void load()
  }

  const onTest = async () => {
    const v = await form.validateFields()
    const req = formToReq(v)
    setTesting(true)
    try {
      await callbackHookApi.test({
        type: req.type,
        mysql: req.mysql,
        http: req.http
      })
      void message.success(t('callbackHook.testOK'))
    } catch (e) {
      const err = e as { message?: string }
      void message.error(
        `${t('callbackHook.testFailed')}: ${err.message || ''}`
      )
    } finally {
      setTesting(false)
    }
  }

  const columns: ColumnsType<CallbackHook> = useMemo(
    () => [
      { title: 'ID', dataIndex: 'id', width: 80 },
      { title: t('callbackHook.name'), dataIndex: 'name' },
      {
        title: t('callbackHook.type'),
        dataIndex: 'type',
        width: 100,
        render: (v: 'mysql' | 'http') => (
          <Tag color={v === 'mysql' ? 'geekblue' : 'green'}>{v.toUpperCase()}</Tag>
        )
      },
      {
        title: t('callbackHook.summary'),
        ellipsis: true,
        render: (_: unknown, row: CallbackHook) => {
          if (row.type === 'mysql' && row.mysql) {
            return `${row.mysql.username || ''}@${row.mysql.host || ''}:${
              row.mysql.port || ''
            }/${row.mysql.database || ''}`
          }
          if (row.type === 'http' && row.http) {
            return row.http.callback_url || ''
          }
          return ''
        }
      },
      {
        title: t('callbackHook.hash'),
        dataIndex: 'hash',
        width: 120,
        render: (v: string) => (
          <Tooltip title={v}>
            <code style={{ fontSize: 12 }}>{v ? v.slice(0, 10) : ''}…</code>
          </Tooltip>
        )
      },
      {
        title: t('callbackHook.updatedAt'),
        dataIndex: 'updated_at',
        width: 170,
        render: (v?: string) => (v ? new Date(v).toLocaleString() : '-')
      },
      {
        title: t('common.action'),
        width: 200,
        fixed: 'right',
        render: (_: unknown, row: CallbackHook) => (
          <Space size="small">
            <Button size="small" onClick={() => openEdit(row)}>
              {t('common.edit')}
            </Button>
            <Popconfirm
              title={t('callbackHook.deleteConfirmTitle')}
              description={t('callbackHook.deleteConfirmDesc')}
              okText={t('common.confirm')}
              cancelText={t('common.cancel')}
              okButtonProps={{ danger: true }}
              onConfirm={() => void onDelete(row)}
            >
              <Button size="small" danger>
                {t('common.delete')}
              </Button>
            </Popconfirm>
          </Space>
        )
      }
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t]
  )

  return (
    <>
      <Card
        title={t('callbackHook.list')}
        extra={
          <Space>
            <Select<'mysql' | 'http' | ''>
              allowClear
              placeholder={t('callbackHook.type')}
              style={{ width: 140 }}
              value={typeFilter || undefined}
              onChange={(v) => {
                setTypeFilter((v as 'mysql' | 'http' | '') || '')
                setPage(1)
              }}
              options={[
                { value: 'mysql', label: 'MySQL' },
                { value: 'http', label: 'HTTP' }
              ]}
            />
            <Input.Search
              allowClear
              placeholder={t('callbackHook.searchPlaceholder')}
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              onSearch={() => {
                setPage(1)
                void load()
              }}
              style={{ width: 240 }}
            />
            <Button onClick={() => void load()}>{t('common.refresh')}</Button>
            <Button type="primary" onClick={openCreate}>
              {t('common.create')}
            </Button>
          </Space>
        }
      >
        <Table<CallbackHook>
          rowKey="id"
          size="middle"
          loading={loading}
          dataSource={list}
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
      </Card>

      <Modal
        open={modalOpen}
        title={
          editing
            ? `${t('common.edit')} #${editing.id} ${editing.name}`
            : t('callbackHook.create')
        }
        width={680}
        destroyOnClose
        onCancel={() => setModalOpen(false)}
        footer={
          <Space>
            <Button onClick={() => setModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={() => void onTest()} loading={testing}>
              {t('callbackHook.test')}
            </Button>
            <Button
              type="primary"
              onClick={() => void onSubmit()}
              loading={submitting}
            >
              {t('common.save')}
            </Button>
          </Space>
        }
      >
        {!editing && (
          <Alert
            type="info"
            showIcon
            style={{ marginBottom: 12 }}
            message={t('callbackHook.hashReuseHint')}
          />
        )}
        <Form<HookFormValues> form={form} layout="vertical">
          <Form.Item
            label={t('callbackHook.name')}
            name="name"
            rules={[{ required: true, max: 128 }]}
          >
            <Input maxLength={128} />
          </Form.Item>
          <Form.Item
            label={t('callbackHook.type')}
            name="type"
            rules={[{ required: true }]}
          >
            <Radio.Group>
              <Radio value="mysql">MySQL</Radio>
              <Radio value="http">HTTP POST</Radio>
            </Radio.Group>
          </Form.Item>

          <Form.Item noStyle shouldUpdate={(p, c) => p.type !== c.type}>
            {({ getFieldValue }) =>
              getFieldValue('type') === 'mysql' ? (
                <MySQLFields />
              ) : (
                <HTTPFields />
              )
            }
          </Form.Item>

          {/* —— 重试策略 —— */}
          <Space size={12} style={{ display: 'flex' }}>
            <Form.Item
              label={t('callbackHook.maxRetryNum')}
              name="max_retry_num"
              extra={t('callbackHook.maxRetryNumHint')}
              style={{ flex: 1 }}
              rules={[{ type: 'number', min: 0, max: 10 }]}
            >
              <InputNumber
                min={0}
                max={10}
                placeholder="0"
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              label={t('callbackHook.retryIntervalMs')}
              name="retry_interval_millisecond"
              extra={t('callbackHook.retryIntervalMsHint')}
              style={{ flex: 1 }}
              rules={[{ type: 'number', min: 0, max: 60000 }]}
            >
              <InputNumber
                min={0}
                max={60000}
                step={500}
                placeholder="0"
                addonAfter="ms"
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Space>
        </Form>
      </Modal>
    </>
  )
}

// =============== MySQL 字段块 ===============

const MySQLFields: React.FC = () => {
  const { t } = useTranslation()
  return (
    <>
      <Space size={12} style={{ display: 'flex' }}>
        <Form.Item
          label={t('callbackHook.mysqlHost')}
          name="mysql_host"
          rules={[{ required: true }]}
          style={{ flex: 1 }}
        >
          <Input placeholder="127.0.0.1" />
        </Form.Item>
        <Form.Item
          label={t('callbackHook.mysqlPort')}
          name="mysql_port"
          rules={[{ required: true }]}
          style={{ width: 140 }}
        >
          <InputNumber min={1} max={65535} style={{ width: '100%' }} />
        </Form.Item>
      </Space>
      <Space size={12} style={{ display: 'flex' }}>
        <Form.Item
          label={t('callbackHook.mysqlUsername')}
          name="mysql_username"
          rules={[{ required: true }]}
          style={{ flex: 1 }}
        >
          <Input />
        </Form.Item>
        <Form.Item
          label={t('callbackHook.mysqlPassword')}
          name="mysql_password"
          style={{ flex: 1 }}
        >
          <Input.Password />
        </Form.Item>
        <Form.Item
          label={t('callbackHook.mysqlDatabase')}
          name="mysql_database"
          rules={[{ required: true }]}
          style={{ flex: 1 }}
        >
          <Input />
        </Form.Item>
      </Space>
      <Form.Item
        label={t('callbackHook.mysqlSQLTemplate')}
        name="mysql_sql_template"
        rules={[{ required: true }]}
        extra={t('callbackHook.mysqlSQLTemplateHint')}
      >
        <Input.TextArea
          rows={5}
          placeholder={
            'INSERT INTO task_cb (task_id, state, code, raw)\nVALUES (${task_id}, ${state}, ${metadata.res.status.code}, ${*})'
          }
        />
      </Form.Item>
      <CallbackMySQLFieldsPanel />
    </>
  )
}

// =============== HTTP 字段块 ===============

const HTTPFields: React.FC = () => {
  const { t } = useTranslation()
  return (
    <>
      <Form.Item
        label={t('callbackHook.httpCallbackUrl')}
        name="http_callback_url"
        rules={[
          { required: true },
          {
            validator: (_, v?: string) => {
              if (!v) return Promise.resolve()
              if (/^https?:\/\//i.test(v)) return Promise.resolve()
              return Promise.reject(new Error(t('common.invalidUrl')))
            }
          }
        ]}
      >
        <Input placeholder="https://example.com/secr/callback" />
      </Form.Item>
      <Space size={12} style={{ display: 'flex' }}>
        <Form.Item
          label={t('callbackHook.httpAuth')}
          name="http_callback_auth"
          style={{ width: 200 }}
        >
          <Select
            options={[
              { value: '', label: 'none' },
              { value: 'bearer', label: 'Bearer' },
              { value: 'basic', label: 'Basic' }
            ]}
          />
        </Form.Item>
        <Form.Item
          noStyle
          shouldUpdate={(p, c) =>
            p.http_callback_auth !== c.http_callback_auth
          }
        >
          {({ getFieldValue }) =>
            getFieldValue('http_callback_auth') ? (
              <Form.Item
                label={t('callbackHook.httpCred')}
                name="http_callback_cred"
                style={{ flex: 1 }}
              >
                <Input.Password />
              </Form.Item>
            ) : null
          }
        </Form.Item>
      </Space>
      <CallbackHttpPayloadPanel />
    </>
  )
}

export default CallbackHookListPage
