import React, { useCallback, useEffect, useMemo, useState } from 'react'
import { Button, Card, Dropdown, Input, MenuProps, Select, Space, Table, Tag } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import { instanceApi, type InstanceItem } from '../api/instance'
import { namespaceApi, type NamespaceItem } from '../api/namespace'
import { nodeApi } from '../api/node'
import { runLogApi } from '../api/run_log'
import type { NodeItem, TaskState } from '../api/types'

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

type InstanceState = Exclude<TaskState, 'draft'>

const InstanceListPage: React.FC = () => {
  const { t } = useTranslation()
  const [rows, setRows] = useState<InstanceItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [stateFilter, setStateFilter] = useState<InstanceState | undefined>()
  const [sourceFilter, setSourceFilter] = useState<'task' | 'group' | undefined>()
  const [nsFilter, setNsFilter] = useState<number | undefined>()
  const [nodeFilter, setNodeFilter] = useState<string | undefined>()
  const [namespaces, setNamespaces] = useState<NamespaceItem[]>([])
  const [nodes, setNodes] = useState<NodeItem[]>([])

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

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const r = await instanceApi.list({
        page,
        size,
        keyword: keyword || undefined,
        state: stateFilter,
        source: sourceFilter,
        namespace_id: nsFilter,
        node_id: nodeFilter
      })
      setRows(r.list || [])
      setTotal(r.total || 0)
    } finally {
      setLoading(false)
    }
  }, [page, size, keyword, stateFilter, sourceFilter, nsFilter, nodeFilter])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    void (async () => {
      try {
        const [ns, nd] = await Promise.all([
          namespaceApi.list({ page: 1, size: 200 }),
          nodeApi.list({ page: 1, size: 200 })
        ])
        setNamespaces(ns.list || [])
        setNodes(nd.list || [])
      } catch {
        /* noop */
      }
    })()
  }, [])

  const stateOptions: InstanceState[] = useMemo(
    () => [
      'pending',
      'scheduled',
      'running',
      'succeeded',
      'failed',
      'canceled',
      'timeout'
    ],
    []
  )

  const columns: ColumnsType<InstanceItem> = [
    {
      title: t('instance.runId'),
      dataIndex: 'id',
      width: 90
    },
    {
      title: t('instance.taskName'),
      dataIndex: 'task_name',
      render: (v: string | undefined, row: InstanceItem) =>
        v || <span style={{ color: '#999' }}>{row.task_id}</span>
    },
    {
      title: t('instance.taskId'),
      dataIndex: 'task_id',
      width: 200,
      ellipsis: true,
      render: (v: string) => <span style={{ color: '#999' }}>{v}</span>
    },
    {
      title: t('instance.source'),
      dataIndex: 'source',
      width: 180,
      render: (v: 'task' | 'group' | undefined, row) => {
        if (v === 'group') {
          return (
            <Space size={4}>
              <Tag color="purple">{t('instance.sourceGroup')}</Tag>
              {row.group_name && row.group_id ? (
                <Link to={`/task-groups/${row.group_id}`}>{row.group_name}</Link>
              ) : (
                <span style={{ color: '#999' }}>-</span>
              )}
            </Space>
          )
        }
        return <Tag color="blue">{t('instance.sourceTask')}</Tag>
      }
    },
    {
      title: t('instance.namespace'),
      dataIndex: 'namespace_name',
      width: 140,
      render: (v?: string) => v || <span style={{ color: '#999' }}>-</span>
    },
    {
      title: t('instance.nodeId'),
      dataIndex: 'node_id',
      width: 180,
      ellipsis: true
    },
    {
      title: t('instance.state'),
      dataIndex: 'state',
      width: 110,
      render: (s: TaskState) => <Tag color={stateColor[s]}>{stateText(s)}</Tag>
    },
    {
      title: t('instance.exitCode'),
      dataIndex: 'exit_code',
      width: 90,
      render: (v?: number) => (v === undefined || v === null ? '-' : v)
    },
    {
      title: t('instance.startedAt'),
      dataIndex: 'started_at',
      width: 170,
      render: formatTime
    },
    {
      title: t('instance.finishedAt'),
      dataIndex: 'finished_at',
      width: 170,
      render: formatTime
    },
    {
      title: t('common.action'),
      key: 'action',
      width: 240,
      fixed: 'right',
      render: (_v, row) => {
        // 日志下载：直链到 stdlib handler，避开 axios JSON 拦截器
        // 注意：当前 server 端实现尚未完成 ws→http 流转，会返回 503 + hint。
        // OSS 归档已重构为由 Agent 经 WebSocket log_upload 指令直传，前端从
        // LogTailModal 内触发，列表页不再放"上传 OSS"菜单项。
        const downloadHref = (stream: 'stdout' | 'stderr') =>
          runLogApi.downloadUrl(row.id, stream)
        const items: MenuProps['items'] = [
          {
            key: 'download_stdout',
            label: (
              <a href={downloadHref('stdout')} target="_blank" rel="noreferrer">
                {t('instance.downloadStdout')}
              </a>
            )
          },
          {
            key: 'download_stderr',
            label: (
              <a href={downloadHref('stderr')} target="_blank" rel="noreferrer">
                {t('instance.downloadStderr')}
              </a>
            )
          }
        ]
        return (
          <Dropdown menu={{ items }} placement="bottomRight">
            <Button size="small">{t('instance.logActions')}</Button>
          </Dropdown>
        )
      }
    }
  ]

  return (
    <Card
      title={t('instance.list')}
      extra={
        <Space wrap>
          <Input.Search
            allowClear
            placeholder={t('instance.keyword')}
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            onSearch={() => {
              setPage(1)
              void load()
            }}
            style={{ width: 200 }}
          />
          <Select<InstanceState | undefined>
            allowClear
            placeholder={t('instance.stateAll')}
            style={{ width: 130 }}
            value={stateFilter}
            onChange={(v) => {
              setStateFilter(v)
              setPage(1)
            }}
            options={stateOptions.map((s) => ({
              value: s,
              label: stateText(s)
            }))}
          />
          <Select<'task' | 'group' | undefined>
            allowClear
            placeholder={t('instance.sourceAll')}
            style={{ width: 130 }}
            value={sourceFilter}
            onChange={(v) => {
              setSourceFilter(v)
              setPage(1)
            }}
            options={[
              { value: 'task', label: t('instance.sourceTask') },
              { value: 'group', label: t('instance.sourceGroup') }
            ]}
          />
          <Select<number | undefined>
            allowClear
            placeholder={t('namespace.placeholder')}
            style={{ width: 170 }}
            value={nsFilter}
            onChange={(v) => {
              setNsFilter(v)
              setPage(1)
            }}
            options={namespaces.map((n) => ({ value: n.id, label: n.name }))}
          />
          <Select<string | undefined>
            allowClear
            showSearch
            optionFilterProp="label"
            placeholder={t('instance.nodeId')}
            style={{ width: 200 }}
            value={nodeFilter}
            onChange={(v) => {
              setNodeFilter(v)
              setPage(1)
            }}
            options={nodes.map((n) => ({
              value: n.node_id,
              label: `${n.node_id} (${n.ip})`
            }))}
          />
          <Button onClick={() => void load()}>{t('common.refresh')}</Button>
        </Space>
      }
    >
      <Table<InstanceItem>
        rowKey="id"
        size="middle"
        loading={loading}
        dataSource={rows}
        columns={columns}
        scroll={{ x: 1500 }}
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
  )
}

export default InstanceListPage
