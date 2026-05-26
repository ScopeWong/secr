/**
 * TaskList.tsx —— 任务列表 + 创建任务表单。
 *
 * M11 改造：任务"回调"统一走 callbacks: CallbackConfigInput[]（新版 proto
 * CreateTaskReq.callbacks），支持引用已有 hook 或临时新建（按 hash 去重）。
 * 旧 callback_url / callback_mode / callback_mysql_* 字段已下线。
 *
 * 复杂的"SQL 模板编辑 + 预览 + 试连"放在专门的「回调方式」管理页（CallbackHookList）
 * 完成；任务表单只负责"关联回调"。
 */
import React, { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Form,
  Input,
  InputNumber,
  Modal,
  Radio,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router-dom'
import { taskApi } from '../api/task'
import { namespaceApi, type NamespaceItem } from '../api/namespace'
import TaskCallbacksField from '../components/TaskCallbacksField'
import { confirmAction } from '../components/ConfirmAction'
import type {
  CallbackConfigInput,
  CreateTaskReq,
  NodeItem,
  TaskItem,
  TaskState
} from '../api/types'

const stateColor: Record<TaskState, string> = {
  draft: 'default',
  pending: 'default',
  scheduled: 'processing',
  running: 'blue',
  succeeded: 'success',
  failed: 'error',
  canceled: 'warning',
  timeout: 'volcano'
}

/**
 * 校验单条 callback 项：reuse 模式必须有 id；new 模式必须有 type + name + 对应 config 字段。
 * 返回非空字符串视为错误（已 i18n 后的 key）。
 */
const validateCallback = (
  c: CallbackConfigInput,
  t: (k: string) => string
): string | null => {
  if (c.id) return null // reuse 模式仅校验 id
  // new 模式
  if (!c.name || !c.name.trim()) return t('taskCallback.newName')
  if (!c.callback_type) return t('callbackHook.type')
  if (c.callback_type === 'mysql') {
    const m = c.mysql || {}
    if (!m.host || !m.username || !m.database || !m.sql_template) {
      return t('callbackHook.mysqlSQLTemplate')
    }
  }
  if (c.callback_type === 'http') {
    const h = c.http || {}
    if (!h.callback_url) return t('callbackHook.httpCallbackUrl')
  }
  return null
}

const TaskListPage: React.FC = () => {
  const { t } = useTranslation()
  // URL 查询参数：支持从节点详情页跳转过来时预置筛选条件（node_id / state / keyword）
  const [searchParams, setSearchParams] = useSearchParams()
  const initialNodeId = searchParams.get('node_id') || ''
  const initialState = (searchParams.get('state') as TaskState | null) || undefined
  const initialKeyword = searchParams.get('keyword') || ''

  const [rows, setRows] = useState<TaskItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [keyword, setKeyword] = useState(initialKeyword)
  const [state, setState] = useState<TaskState | undefined>(initialState)
  const [namespaceId, setNamespaceId] = useState<number | undefined>()
  const [nodeIdFilter, setNodeIdFilter] = useState<string>(initialNodeId)
  const [namespaces, setNamespaces] = useState<NamespaceItem[]>([])
  const [createOpen, setCreateOpen] = useState(false)
  const [enabledNodes, setEnabledNodes] = useState<NodeItem[]>([])
  const [nsNodesLoading, setNsNodesLoading] = useState(false)
  const [form] = Form.useForm<CreateTaskReq>()

  // ============ M8.3 一键清理 ============
  const [bulkOpen, setBulkOpen] = useState(false)
  const [bulkStates, setBulkStates] = useState<TaskState[]>([
    'succeeded',
    'failed',
    'canceled',
    'timeout'
  ])
  const [bulkIncludeRuns, setBulkIncludeRuns] = useState(true)
  const [bulkLoading, setBulkLoading] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await taskApi.list({
        page,
        size,
        keyword: keyword || undefined,
        state,
        namespace_id: namespaceId,
        node_id: nodeIdFilter || undefined
      })
      setRows(data.list || [])
      setTotal(data.total || 0)
    } finally {
      setLoading(false)
    }
  }, [page, size, keyword, state, namespaceId, nodeIdFilter])

  useEffect(() => {
    void load()
  }, [load])

  // 加载命名空间列表（用于筛选与创建任务时选择）
  useEffect(() => {
    void (async () => {
      try {
        const r = await namespaceApi.list({ page: 1, size: 200 })
        setNamespaces(r.list || [])
      } catch {
        setNamespaces([])
      }
    })()
  }, [])

  const stateText = (s: TaskState) =>
    ({
      draft: t('task.stateDraft'),
      pending: t('task.statePending'),
      scheduled: t('task.stateScheduled'),
      running: t('task.stateRunning'),
      succeeded: t('task.stateSucceeded'),
      failed: t('task.stateFailed'),
      canceled: t('task.stateCanceled'),
      timeout: t('task.stateTimeout')
    }[s])

  const openCreate = async () => {
    setEnabledNodes([])
    form.resetFields()
    form.setFieldsValue({
      target_mode: 'auto',
      cpu_limit: 50,
      mem_limit_mb: 512,
      timeout_sec: 600,
      callbacks: []
    })
    setCreateOpen(true)
  }

  // 选定命名空间后加载其绑定且启用的节点
  const loadNodesByNamespace = async (nsId?: number) => {
    if (!nsId) {
      setEnabledNodes([])
      return
    }
    setNsNodesLoading(true)
    try {
      const detail = await namespaceApi.get(nsId)
      const enabled = (detail.nodes || []).filter((n) => n.status === 1)
      setEnabledNodes(enabled)
    } catch {
      setEnabledNodes([])
    } finally {
      setNsNodesLoading(false)
    }
  }

  const submit = async (asDraft = false) => {
    const v = await form.validateFields()
    if (!v.namespace_id) {
      void message.error(t('task.namespaceRequired'))
      return
    }
    if (v.target_mode === 'manual' && !v.target_node_id) {
      void message.error(t('task.targetNode'))
      return
    }
    if (v.target_mode === 'manual' && v.target_node_id) {
      // 二次校验：手动选择的节点必须在该命名空间绑定的启用节点列表中
      const ok = enabledNodes.some((n) => n.node_id === v.target_node_id)
      if (!ok) {
        void message.error(t('task.targetNodeNotInNamespace'))
        return
      }
    }
    // M11：校验 callbacks（每条必须满足 reuse / new 模式之一的字段要求）
    const callbacks = v.callbacks || []
    for (let i = 0; i < callbacks.length; i++) {
      const err = validateCallback(callbacks[i], t)
      if (err) {
        void message.error(`#${i + 1} ${err}`)
        return
      }
    }
    await taskApi.create({ ...v, callbacks, draft: asDraft })
    void message.success(t('common.success'))
    setCreateOpen(false)
    void load()
  }

  const onSubmitDraft = async (row: TaskItem) => {
    await taskApi.submit(row.id)
    void message.success(t('common.success'))
    void load()
  }

  const onDeleteDraft = (row: TaskItem) => {
    confirmAction({
      title: t('task.confirmDeleteDraft'),
      content: row.name,
      okText: t('common.confirm'),
      cancelText: t('common.cancel'),
      danger: true,
      onOk: async () => {
        await taskApi.removeDraft(row.id)
        void message.success(t('common.success'))
        void load()
      }
    })
  }

  const onCancel = (row: TaskItem) => {
    confirmAction({
      title: t('task.cancel'),
      content: row.name,
      okText: t('common.confirm'),
      cancelText: t('common.cancel'),
      danger: true,
      onOk: async () => {
        await taskApi.cancel(row.id)
        void message.success(t('common.success'))
        void load()
      }
    })
  }

  const onRerun = async (row: TaskItem) => {
    await taskApi.rerun(row.id)
    void message.success(t('common.success'))
    void load()
  }

  // ============ M8.3 一键清理 ============
  /**
   * 触发批量清理：仅作用于"独立任务"（group_id=0），按选中状态白名单删除，
   * include_runs=true 时级联删除 task_runs。
   * 走二次确认弹窗：用户复选状态 + 是否级联 runs，提交前再 confirmAction 一次。
   */
  const submitBulkClean = () => {
    if (bulkStates.length === 0) {
      void message.warning(t('task.bulkCleanStatesRequired'))
      return
    }
    confirmAction({
      title: t('task.bulkCleanConfirmTitle'),
      content: (
        <>
          <Typography.Paragraph>
            {t('task.bulkCleanConfirmContent')}
          </Typography.Paragraph>
          <Typography.Paragraph>
            <strong>{t('task.state')}:</strong>{' '}
            {bulkStates.map((s) => stateText(s)).join('、')}
          </Typography.Paragraph>
          <Typography.Paragraph>
            <strong>{t('task.bulkIncludeInstances')}:</strong>{' '}
            {bulkIncludeRuns ? t('common.yes') : t('common.no')}
          </Typography.Paragraph>
        </>
      ),
      okText: t('common.confirm'),
      cancelText: t('common.cancel'),
      danger: true,
      onOk: async () => {
        setBulkLoading(true)
        try {
          const r = await taskApi.bulkClean({
            states: bulkStates,
            include_instances: bulkIncludeRuns
          })
          void message.success(
            t('task.bulkCleanDone', {
              tasks: r.deleted_tasks ?? 0,
              runs: r.deleted_runs ?? 0
            })
          )
          setBulkOpen(false)
          void load()
        } finally {
          setBulkLoading(false)
        }
      }
    })
  }

  const columns: ColumnsType<TaskItem> = [
    {
      title: t('task.name'),
      dataIndex: 'name',
      render: (_, row) => <Link to={`/tasks/${row.id}`}>{row.name}</Link>
    },
    { title: t('task.cmd'), dataIndex: 'cmd', ellipsis: true },
    {
      title: t('task.state'),
      dataIndex: 'state',
      width: 110,
      render: (s: TaskState) => <Tag color={stateColor[s]}>{stateText(s)}</Tag>
    },
    {
      title: t('task.targetNode'),
      dataIndex: 'scheduled_node_id',
      width: 180,
      ellipsis: true
    },
    {
      title: t('task.groupBound'),
      dataIndex: 'group_id',
      width: 200,
      render: (_, row) =>
        row.group_id && row.group_id > 0 ? (
          <Space size={4}>
            <Tag color="blue">{t('common.yes')}</Tag>
            <span>{row.group_name || `#${row.group_id}`}</span>
          </Space>
        ) : (
          <Tag>{t('common.no')}</Tag>
        )
    },
    {
      title: t('task.createdAt'),
      dataIndex: 'created_at',
      width: 170,
      render: (v?: string) => (v ? new Date(v).toLocaleString() : '-')
    },
    {
      title: t('task.actions' as never, t('node.actions')),
      width: 220,
      fixed: 'right',
      render: (_, row) => (
        <Space size="small">
          <Link to={`/tasks/${row.id}`}>{t('task.detail')}</Link>
          {row.state === 'draft' && (
            <>
              <Button size="small" type="primary" onClick={() => void onSubmitDraft(row)}>
                {t('task.submitDraft')}
              </Button>
              <Button size="small" danger onClick={() => onDeleteDraft(row)}>
                {t('task.deleteDraft')}
              </Button>
            </>
          )}
          {(row.state === 'pending' ||
            row.state === 'scheduled' ||
            row.state === 'running') && (
            <Button size="small" onClick={() => onCancel(row)}>
              {t('task.cancel')}
            </Button>
          )}
          {(row.state === 'failed' ||
            row.state === 'timeout' ||
            row.state === 'canceled') && (
            <Button size="small" type="primary" onClick={() => void onRerun(row)}>
              {t('task.rerun')}
            </Button>
          )}
        </Space>
      )
    }
  ]

  return (
    <>
      <Card
        title={
          <Space>
            <span>{t('task.list')}</span>
            {nodeIdFilter && (
              <Tag
                color="geekblue"
                closable
                onClose={() => {
                  setNodeIdFilter('')
                  setPage(1)
                  // 同步移除 URL 中的 node_id 参数
                  const next = new URLSearchParams(searchParams)
                  next.delete('node_id')
                  setSearchParams(next, { replace: true })
                }}
              >
                {t('task.targetNode')}: {nodeIdFilter}
              </Tag>
            )}
          </Space>
        }
        extra={
          <Space>
            <Input.Search
              allowClear
              placeholder={t('task.name')}
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              onSearch={() => {
                setPage(1)
                void load()
              }}
              style={{ width: 220 }}
            />
            <Select<TaskState | undefined>
              allowClear
              placeholder={t('task.state')}
              style={{ width: 140 }}
              value={state}
              onChange={(v) => {
                setState(v)
                setPage(1)
              }}
              options={(
                [
                  'draft',
                  'pending',
                  'scheduled',
                  'running',
                  'succeeded',
                  'failed',
                  'canceled',
                  'timeout'
                ] as TaskState[]
              ).map((s) => ({ value: s, label: stateText(s) }))}
            />
            <Select<number | undefined>
              allowClear
              placeholder={t('namespace.placeholder')}
              style={{ width: 180 }}
              value={namespaceId}
              onChange={(v) => {
                setNamespaceId(v)
                setPage(1)
              }}
              options={namespaces.map((n) => ({ value: n.id, label: n.name }))}
            />
            <Button onClick={() => void load()}>{t('common.refresh')}</Button>
            <Button danger onClick={() => setBulkOpen(true)}>
              {t('task.bulkClean')}
            </Button>
            <Button type="primary" onClick={() => void openCreate()}>
              {t('task.create')}
            </Button>
          </Space>
        }
      >
        <Table<TaskItem>
          rowKey="id"
          size="middle"
          loading={loading}
          dataSource={rows}
          columns={columns}
          scroll={{ x: 1300 }}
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
        open={createOpen}
        title={t('task.create')}
        onCancel={() => setCreateOpen(false)}
        destroyOnClose
        width={720}
        footer={
          <Space>
            <Button onClick={() => setCreateOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={() => void submit(true)}>
              {t('task.saveDraft')}
            </Button>
            <Button type="primary" onClick={() => void submit(false)}>
              {t('task.submitNow')}
            </Button>
          </Space>
        }
      >
        <Form<CreateTaskReq> form={form} layout="vertical">
          <Form.Item
            label={t('task.name')}
            name="name"
            rules={[{ required: true, max: 64 }]}
          >
            <Input maxLength={64} />
          </Form.Item>
          <Form.Item
            label={t('task.cmd')}
            name="cmd"
            rules={[{ required: true, max: 4096 }]}
          >
            <Input.TextArea rows={3} />
          </Form.Item>
          <Space size={16} style={{ display: 'flex' }}>
            <Form.Item label={t('task.cpuLimit')} name="cpu_limit">
              <InputNumber min={1} max={100} addonAfter="%" />
            </Form.Item>
            <Form.Item label={t('task.memLimit')} name="mem_limit_mb">
              <InputNumber min={16} max={65536} />
            </Form.Item>
            <Form.Item label={t('task.timeout')} name="timeout_sec">
              <InputNumber min={1} max={86400} />
            </Form.Item>
          </Space>
          <Form.Item
            label={t('namespace.list')}
            name="namespace_id"
            rules={[{ required: true, message: t('task.namespaceRequired') }]}
            extra={t('task.namespaceCreateHint')}
          >
            <Select<number | undefined>
              allowClear
              placeholder={t('namespace.placeholder')}
              options={namespaces.map((n) => ({ value: n.id, label: n.name }))}
              onChange={(v) => {
                // 切换命名空间时清空已选目标节点，避免跨命名空间误选
                form.setFieldsValue({ target_node_id: undefined })
                void loadNodesByNamespace(v)
              }}
            />
          </Form.Item>
          <Form.Item
            label={t('task.targetMode')}
            name="target_mode"
            rules={[{ required: true }]}
          >
            <Radio.Group>
              <Radio value="auto">{t('task.targetAuto')}</Radio>
              <Radio value="manual">{t('task.targetManual')}</Radio>
            </Radio.Group>
          </Form.Item>
          <Form.Item
            noStyle
            shouldUpdate={(p, c) => p.target_mode !== c.target_mode}
          >
            {({ getFieldValue }) =>
              getFieldValue('target_mode') === 'manual' ? (
                <Form.Item
                  label={t('task.targetNode')}
                  name="target_node_id"
                  rules={[{ required: true }]}
                  extra={
                    enabledNodes.length === 0
                      ? t('task.noBoundEnabledNodes')
                      : undefined
                  }
                >
                  <Select
                    showSearch
                    loading={nsNodesLoading}
                    optionFilterProp="label"
                    placeholder={t('task.targetNodePlaceholder')}
                    notFoundContent={t('task.noBoundEnabledNodes')}
                    options={enabledNodes.map((n) => ({
                      value: n.node_id,
                      label: `${n.node_id} (${n.ip})`
                    }))}
                  />
                </Form.Item>
              ) : null
            }
          </Form.Item>

          {/* M11：回调方式列表（多条；支持引用已有 hook 或临时新建） */}
          <Form.Item label={t('taskCallback.title')} name="callbacks">
            <TaskCallbacksField />
          </Form.Item>

          <Form.Item
            label={t('task.metadata')}
            name="metadata"
            extra={t('task.metadataHint')}
            rules={[
              {
                validator: (_, v?: string) => {
                  if (!v) return Promise.resolve()
                  try {
                    const obj = JSON.parse(v)
                    if (
                      typeof obj !== 'object' ||
                      Array.isArray(obj) ||
                      obj === null
                    ) {
                      return Promise.reject(
                        new Error(t('task.metadataInvalid'))
                      )
                    }
                  } catch {
                    return Promise.reject(new Error(t('task.metadataInvalid')))
                  }
                  // 长度软提示，硬校验在后端
                  if (new Blob([v]).size > 2048) {
                    return Promise.reject(new Error(t('task.metadataTooLong')))
                  }
                  return Promise.resolve()
                }
              }
            ]}
          >
            <Input.TextArea
              rows={4}
              placeholder={'{\n  "name": "demo",\n  "owner": "u1"\n}'}
            />
          </Form.Item>
        </Form>
      </Modal>

      {/* M8.3：批量清理弹窗 */}
      <Modal
        open={bulkOpen}
        title={t('task.bulkClean')}
        onCancel={() => setBulkOpen(false)}
        onOk={submitBulkClean}
        okText={t('common.confirm')}
        cancelText={t('common.cancel')}
        okButtonProps={{ danger: true, loading: bulkLoading }}
        destroyOnClose
        width={560}
      >
        <Alert
          type="warning"
          showIcon
          message={t('task.bulkCleanHint')}
          style={{ marginBottom: 16 }}
        />
        <Form layout="vertical">
          <Form.Item
            label={t('task.bulkCleanStates')}
            extra={t('task.bulkCleanStatesExtra')}
          >
            <Checkbox.Group
              value={bulkStates}
              onChange={(vals) => setBulkStates(vals as TaskState[])}
              options={(
                ['draft', 'succeeded', 'failed', 'canceled', 'timeout'] as TaskState[]
              ).map((s) => ({ value: s, label: stateText(s) }))}
            />
          </Form.Item>
          <Form.Item
            label={t('task.bulkIncludeInstances')}
            extra={t('task.bulkIncludeInstancesHint')}
          >
            <Switch
              checked={bulkIncludeRuns}
              onChange={(c) => setBulkIncludeRuns(c)}
            />
          </Form.Item>
        </Form>
      </Modal>
    </>
  )
}

export default TaskListPage
