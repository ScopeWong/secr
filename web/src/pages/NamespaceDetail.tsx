import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  Modal,
  Space,
  Table,
  Tabs,
  Tag,
  Transfer,
  Typography,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import { namespaceApi, type NamespaceDetail } from '../api/namespace'
import { nodeApi } from '../api/node'
import { taskApi } from '../api/task'
import type { NodeItem, NodeStatus, TaskItem, TaskState } from '../api/types'

const { Text } = Typography

const formatTime = (s?: string) =>
  s ? dayjs(s).format('YYYY-MM-DD HH:mm:ss') : '-'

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

const statusColor = (s: NodeStatus) =>
  ({ 0: 'default', 1: 'success', 2: 'warning', 3: 'error' }[s] as string)

const NamespaceDetailPage: React.FC = () => {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { id } = useParams()
  const nsId = Number(id)

  const [detail, setDetail] = useState<NamespaceDetail | null>(null)
  const [loading, setLoading] = useState(false)

  const [tasks, setTasks] = useState<TaskItem[]>([])
  const [taskTotal, setTaskTotal] = useState(0)
  const [taskPage, setTaskPage] = useState(1)
  const [taskSize, setTaskSize] = useState(20)
  const [taskLoading, setTaskLoading] = useState(false)

  const [editOpen, setEditOpen] = useState(false)
  const [editForm] = Form.useForm<{ description?: string }>()

  const [bindOpen, setBindOpen] = useState(false)
  const [allEnabledNodes, setAllEnabledNodes] = useState<NodeItem[]>([])
  const [bindTargets, setBindTargets] = useState<string[]>([])
  const [bindLoading, setBindLoading] = useState(false)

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

  const statusText = (s: NodeStatus) =>
    ({
      0: t('node.statusPending'),
      1: t('node.statusEnabled'),
      2: t('node.statusDisabled'),
      3: t('node.statusOffline')
    }[s])

  const loadDetail = useCallback(async () => {
    if (!nsId) return
    setLoading(true)
    try {
      const d = await namespaceApi.get(nsId)
      setDetail(d)
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setLoading(false)
    }
  }, [nsId])

  const loadTasks = useCallback(async () => {
    if (!nsId) return
    setTaskLoading(true)
    try {
      const r = await taskApi.list({
        page: taskPage,
        size: taskSize,
        namespace_id: nsId
      })
      setTasks(r.list || [])
      setTaskTotal(r.total || 0)
    } finally {
      setTaskLoading(false)
    }
  }, [nsId, taskPage, taskSize])

  useEffect(() => {
    void loadDetail()
  }, [loadDetail])

  useEffect(() => {
    void loadTasks()
  }, [loadTasks])

  const onEdit = async () => {
    if (!detail) return
    editForm.setFieldsValue({ description: detail.description })
    setEditOpen(true)
  }

  const submitEdit = async () => {
    const v = await editForm.validateFields()
    try {
      await namespaceApi.update(nsId, { description: v.description })
      message.success(t('common.success'))
      setEditOpen(false)
      void loadDetail()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const onDelete = () => {
    Modal.confirm({
      title: t('namespace.confirmDelete'),
      okType: 'danger',
      onOk: async () => {
        try {
          await namespaceApi.remove(nsId)
          message.success(t('common.success'))
          navigate('/namespaces')
        } catch (e) {
          message.error((e as Error).message)
        }
      }
    })
  }

  const openBind = async () => {
    try {
      const r = await nodeApi.list({ page: 1, size: 500, status: 1 })
      const enabled = r.list || []
      // 已绑定但当前不在启用列表的节点（如禁用/离线）也要保留为已选项，避免被无意识"取消绑定"
      const merged = [...enabled]
      const enabledIds = new Set(enabled.map((n) => String(n.id)))
      ;(detail?.nodes || []).forEach((n) => {
        if (!enabledIds.has(String(n.id))) merged.push(n)
      })
      setAllEnabledNodes(merged)
      setBindTargets((detail?.nodes || []).map((n) => String(n.id)))
      setBindOpen(true)
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const submitBind = async () => {
    setBindLoading(true)
    try {
      await namespaceApi.bindNodes(nsId, {
        node_ids: bindTargets.map((s) => Number(s))
      })
      message.success(t('common.success'))
      setBindOpen(false)
      void loadDetail()
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setBindLoading(false)
    }
  }

  const transferData = useMemo(
    () =>
      allEnabledNodes.map((n) => ({
        key: String(n.id),
        title: `${n.node_id} (${n.ip})`,
        description: n.hostname,
        disabled: n.status !== 1 && !bindTargets.includes(String(n.id))
      })),
    [allEnabledNodes, bindTargets]
  )

  const nodeCols: ColumnsType<NodeItem> = [
    {
      title: t('node.nodeId'),
      dataIndex: 'node_id',
      render: (v: string, row) => <Link to={`/nodes/${row.id}`}>{v}</Link>
    },
    { title: t('node.ip'), dataIndex: 'ip', width: 140 },
    { title: t('node.hostname'), dataIndex: 'hostname', width: 160 },
    {
      title: t('node.status'),
      dataIndex: 'status',
      width: 110,
      render: (s: NodeStatus) => <Tag color={statusColor(s)}>{statusText(s)}</Tag>
    },
    {
      title: t('node.runningTasks'),
      dataIndex: 'running_tasks',
      width: 110
    },
    {
      title: t('node.lastHeartbeat'),
      dataIndex: 'last_heartbeat_at',
      width: 180,
      render: formatTime
    }
  ]

  const taskCols: ColumnsType<TaskItem> = [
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
      ellipsis: true,
      render: (v?: string) => v || '-'
    },
    {
      title: t('task.createdAt'),
      dataIndex: 'created_at',
      width: 170,
      render: formatTime
    }
  ]

  return (
    <Space direction="vertical" style={{ width: '100%' }} size={16}>
      <Card
        title={`${t('namespace.detail')} · ${detail?.name || '...'}`}
        loading={loading && !detail}
        extra={
          <Space>
            <Button onClick={() => void onEdit()} disabled={!detail}>
              {t('namespace.edit')}
            </Button>
            <Button danger onClick={onDelete} disabled={!detail}>
              {t('common.delete')}
            </Button>
            <Button onClick={() => navigate(-1)}>{t('common.back')}</Button>
          </Space>
        }
      >
        {detail && (
          <Descriptions bordered size="small" column={2}>
            <Descriptions.Item label={t('namespace.name')} span={2}>
              <Text copyable>{detail.name}</Text>
            </Descriptions.Item>
            <Descriptions.Item label={t('namespace.description')} span={2}>
              {detail.description || '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('namespace.createdBy')}>
              {detail.created_by || '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('namespace.nodeCount')}>
              {detail.nodes?.length || 0}
            </Descriptions.Item>
            <Descriptions.Item label={t('namespace.createdAt')}>
              {formatTime(detail.created_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('namespace.updatedAt')}>
              {formatTime(detail.updated_at)}
            </Descriptions.Item>
          </Descriptions>
        )}
      </Card>

      <Card>
        <Tabs
          defaultActiveKey="nodes"
          items={[
            {
              key: 'nodes',
              label: `${t('namespace.tabNodes')} (${detail?.nodes?.length || 0})`,
              children: (
                <>
                  <Space style={{ marginBottom: 12 }}>
                    <Button type="primary" onClick={() => void openBind()}>
                      {t('namespace.bindNodes')}
                    </Button>
                    <Text type="secondary">{t('namespace.bindHint')}</Text>
                  </Space>
                  <Table<NodeItem>
                    rowKey="id"
                    size="small"
                    dataSource={detail?.nodes || []}
                    columns={nodeCols}
                    pagination={false}
                  />
                </>
              )
            },
            {
              key: 'tasks',
              label: `${t('namespace.tabTasks')} (${taskTotal})`,
              children: (
                <Table<TaskItem>
                  rowKey="id"
                  size="small"
                  loading={taskLoading}
                  dataSource={tasks}
                  columns={taskCols}
                  scroll={{ x: 1000 }}
                  pagination={{
                    current: taskPage,
                    pageSize: taskSize,
                    total: taskTotal,
                    showSizeChanger: true,
                    onChange: (p, s) => {
                      setTaskPage(p)
                      setTaskSize(s)
                    }
                  }}
                />
              )
            }
          ]}
        />
      </Card>

      <Modal
        title={t('namespace.edit')}
        open={editOpen}
        onCancel={() => setEditOpen(false)}
        onOk={() => void submitEdit()}
        destroyOnClose
      >
        <Form layout="vertical" form={editForm} preserve={false}>
          <Form.Item name="description" label={t('namespace.description')}>
            <Input.TextArea
              rows={3}
              placeholder={t('namespace.descriptionPlaceholder')}
            />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={t('namespace.bindNodes')}
        open={bindOpen}
        onCancel={() => setBindOpen(false)}
        onOk={() => void submitBind()}
        confirmLoading={bindLoading}
        width={760}
        destroyOnClose
      >
        <Text type="secondary" style={{ display: 'block', marginBottom: 12 }}>
          {t('namespace.selectEnabledNodes')}
        </Text>
        <Transfer
          dataSource={transferData}
          targetKeys={bindTargets}
          onChange={(keys) => setBindTargets(keys as string[])}
          render={(item) => `${item.title} - ${item.description || ''}`}
          listStyle={{ width: 320, height: 380 }}
          showSearch
          filterOption={(input, item) =>
            (item.title || '').toLowerCase().includes(input.toLowerCase()) ||
            (item.description || '').toLowerCase().includes(input.toLowerCase())
          }
        />
      </Modal>
    </Space>
  )
}

export default NamespaceDetailPage
