import React, { useEffect, useState } from 'react'
import { Card, Descriptions, Table, Tag, Button, Space } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import { taskApi } from '../api/task'
import { callbackApi } from '../api/callback'
import { namespaceApi, type NamespaceItem } from '../api/namespace'
import type { CallbackLog, TaskItem, TaskRunItem, TaskState } from '../api/types'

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

const fmt = (s?: string) =>
  s ? dayjs(s).format('YYYY-MM-DD HH:mm:ss') : '-'

const duration = (a?: string, b?: string) => {
  if (!a) return '-'
  const start = dayjs(a)
  const end = b ? dayjs(b) : dayjs()
  const ms = end.diff(start)
  if (ms < 0) return '-'
  const sec = Math.floor(ms / 1000)
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const s2 = sec % 60
  if (m < 60) return `${m}m${s2}s`
  const h = Math.floor(m / 60)
  return `${h}h${m % 60}m`
}

const TaskDetailPage: React.FC = () => {
  const { t } = useTranslation()
  const { id } = useParams()
  const taskId = Number(id)
  const navigate = useNavigate()
  const [task, setTask] = useState<TaskItem | null>(null)
  const [runs, setRuns] = useState<TaskRunItem[]>([])
  const [callbacks, setCallbacks] = useState<CallbackLog[]>([])
  const [namespaces, setNamespaces] = useState<NamespaceItem[]>([])
  const [loading, setLoading] = useState(false)

  const load = async () => {
    if (!taskId) return
    setLoading(true)
    try {
      const [t1, r1, c1] = await Promise.all([
        taskApi.get(taskId),
        taskApi.runs(taskId),
        callbackApi.listByTask(taskId).catch(() => ({ list: [], total: 0 }))
      ])
      setTask(t1)
      setRuns(r1.list || [])
      setCallbacks(c1.list || [])
    } finally {
      setLoading(false)
    }
  }

  // 命名空间列表只在挂载时拉一次（用于 id → name 映射展示）
  useEffect(() => {
    namespaceApi
      .list({ page: 1, size: 200 })
      .then((d) => setNamespaces(d.list || []))
      .catch(() => setNamespaces([]))
  }, [])

  const namespaceLabel = (nsId?: number) => {
    if (!nsId) return '-'
    const ns = namespaces.find((n) => n.id === nsId)
    return ns ? `${ns.name} (#${nsId})` : `#${nsId}`
  }

  useEffect(() => {
    void load()
    const tm = setInterval(() => void load(), 5000)
    return () => clearInterval(tm)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [taskId])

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

  const cols: ColumnsType<TaskRunItem> = [
    { title: '#', dataIndex: 'id', width: 70 },
    { title: t('node.nodeId'), dataIndex: 'node_id' },
    {
      title: t('task.state'),
      dataIndex: 'state',
      width: 110,
      render: (s: TaskState) => <Tag color={stateColor[s]}>{stateText(s)}</Tag>
    },
    { title: 'exit', dataIndex: 'exit_code', width: 70 },
    {
      title: t('task.stdout'),
      dataIndex: 'stdout_url',
      render: (v?: string) =>
        v ? (
          <a href={v} target="_blank" rel="noreferrer">
            stdout
          </a>
        ) : (
          '-'
        )
    },
    {
      title: t('task.stderr'),
      dataIndex: 'stderr_url',
      render: (v?: string) =>
        v ? (
          <a href={v} target="_blank" rel="noreferrer">
            stderr
          </a>
        ) : (
          '-'
        )
    }
  ]

  return (
    <Space direction="vertical" style={{ width: '100%' }} size={16}>
      <Card
        title={task?.name ?? '...'}
        loading={loading && !task}
        extra={<Button onClick={() => navigate(-1)}>Back</Button>}
      >
        {task && (
          <Descriptions bordered size="small" column={2}>
            <Descriptions.Item label="ID">{task.task_id}</Descriptions.Item>
            <Descriptions.Item label={t('task.state')}>
              <Tag color={stateColor[task.state]}>{stateText(task.state)}</Tag>
            </Descriptions.Item>
            <Descriptions.Item label={t('namespace.list')} span={2}>
              {namespaceLabel(task.namespace_id)}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.cmd')} span={2}>
              <code>{task.cmd}</code>
            </Descriptions.Item>
            <Descriptions.Item label={t('task.targetMode')}>
              {task.target_mode}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.targetNode')}>
              {task.scheduled_node_id || task.target_node_id || '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.cpuLimit')}>
              {task.cpu_limit ?? '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.memLimit')}>
              {task.mem_limit_mb ?? '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.timeout')}>
              {task.timeout_sec ?? '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.exitCode')}>
              {task.exit_code ?? '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.createdAt')}>
              {fmt(task.created_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.startedAt')}>
              {fmt(task.started_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.finishedAt')}>
              {fmt(task.finished_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.duration')}>
              {duration(task.started_at, task.finished_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('task.callbackUrl')} span={2}>
              {task.callback_url || '-'}
            </Descriptions.Item>
          </Descriptions>
        )}
      </Card>

      <Card title={t('task.runs')}>
        <Table<TaskRunItem>
          rowKey="id"
          size="small"
          dataSource={runs}
          columns={cols}
          pagination={false}
        />
      </Card>

      <Card title={t('task.callbackLogs')}>
        <Table<CallbackLog>
          rowKey="id"
          size="small"
          dataSource={callbacks}
          pagination={false}
          columns={[
            {
              title: t('alert.createdAt'),
              dataIndex: 'created_at',
              width: 170,
              render: (v: string) =>
                v ? dayjs(v).format('YYYY-MM-DD HH:mm:ss') : '-'
            },
            { title: t('task.callbackUrl'), dataIndex: 'url', ellipsis: true },
            {
              title: t('alert.status'),
              dataIndex: 'status',
              width: 110,
              render: (s: string) => (
                <Tag
                  color={
                    s === 'succeeded'
                      ? 'success'
                      : s === 'failed'
                      ? 'error'
                      : 'default'
                  }
                >
                  {s}
                </Tag>
              )
            },
            { title: 'attempts', dataIndex: 'attempts', width: 80 },
            { title: 'http', dataIndex: 'http_status', width: 80 },
            { title: 'error', dataIndex: 'error', ellipsis: true }
          ]}
        />
      </Card>
    </Space>
  )
}

export default TaskDetailPage
