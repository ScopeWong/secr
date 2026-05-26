import React, { useCallback, useEffect, useState } from 'react'
import {
  Button,
  Card,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { CloudServerOutlined } from '@ant-design/icons'
import { nodeApi } from '../api/node'
import type { NodeItem, NodeStatus } from '../api/types'

const formatGB = (gb?: number) => (!gb ? '-' : `${gb.toFixed(1)}G`)
const formatTime = (s?: string) => (s ? new Date(s).toLocaleString() : '-')

const NodeListPage: React.FC = () => {
  const { t } = useTranslation()
  const [rows, setRows] = useState<NodeItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [status, setStatus] = useState<number | undefined>(undefined)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await nodeApi.list({
        page,
        size,
        keyword: keyword || undefined,
        status
      })
      setRows(data.list || [])
      setTotal(data.total || 0)
    } finally {
      setLoading(false)
    }
  }, [page, size, keyword, status])

  useEffect(() => {
    void load()
  }, [load])

  const statusText = (s: NodeStatus) =>
    ({
      0: t('node.statusPending'),
      1: t('node.statusEnabled'),
      2: t('node.statusDisabled'),
      3: t('node.statusOffline')
    }[s])

  const statusColor = (s: NodeStatus) =>
    ({ 0: 'default', 1: 'success', 2: 'warning', 3: 'error' }[s] as string)

  const onEnable = async (row: NodeItem) => {
    await nodeApi.enable(row.id)
    void message.success(t('common.success'))
    void load()
  }

  const onDisable = (row: NodeItem) => {
    let reason = ''
    Modal.confirm({
      title: t('node.disable'),
      content: (
        <Input.TextArea
          rows={3}
          placeholder={t('node.inputDisableReason')}
          onChange={(e) => {
            reason = e.target.value
          }}
        />
      ),
      okText: t('common.confirm'),
      cancelText: t('common.cancel'),
      onOk: async () => {
        if (!reason.trim()) {
          void message.error(t('node.inputDisableReason'))
          return Promise.reject()
        }
        await nodeApi.disable(row.id, reason.trim())
        void message.success(t('common.success'))
        void load()
      }
    })
  }

  const onDelete = (row: NodeItem) => {
    Modal.confirm({
      title: t('node.delete'),
      content: t('node.confirmDelete'),
      okText: t('common.confirm'),
      cancelText: t('common.cancel'),
      onOk: async () => {
        await nodeApi.remove(row.id)
        void message.success(t('common.success'))
        void load()
      }
    })
  }

  const columns: ColumnsType<NodeItem> = [
    {
      title: t('node.nodeId'),
      dataIndex: 'node_id',
      width: 220,
      ellipsis: true,
      render: (v: string, row) => <Link to={`/nodes/${row.id}`}>{v}</Link>
    },
    { title: t('node.ip'), dataIndex: 'ip', width: 130 },
    { title: t('node.hostname'), dataIndex: 'hostname', width: 140 },
    {
      title: t('node.status'),
      dataIndex: 'status',
      width: 110,
      render: (s: NodeStatus, row) => {
        const tag = <Tag color={statusColor(s)}>{statusText(s)}</Tag>
        if (s === 2 && row.disable_reason) {
          return <Tooltip title={row.disable_reason}>{tag}</Tooltip>
        }
        return tag
      }
    },
    {
      title: t('node.online'),
      dataIndex: 'online',
      width: 100,
      render: (online: boolean | undefined) => {
        // online 派生于 last_heartbeat_at 与全局 disable_after 阈值；
        // 与 status (enabled/disabled) 是两个独立维度，便于运维同时观察"主动禁用"与"心跳掉线"。
        if (online) {
          return <Tag color="green">{t('node.onlineYes')}</Tag>
        }
        return <Tag color="default">{t('node.onlineNo')}</Tag>
      }
    },
    {
      title: t('node.cpu'),
      width: 130,
      render: (_, row) => {
        // 与 HeartbeatReq.cpu 对齐：used_pct(double) / total(int)
        const usedPct = row.cpu?.used_pct ?? 0
        const total = row.cpu?.total ?? 0
        return `${usedPct.toFixed(1)}% / ${total}c`
      }
    },
    {
      title: t('node.mem'),
      width: 160,
      render: (_, row) => `${formatGB(row.mem?.used)} / ${formatGB(row.mem?.total)}`
    },
    {
      title: t('node.disk'),
      width: 160,
      render: (_, row) => `${formatGB(row.disk?.used)} / ${formatGB(row.disk?.total)}`
    },
    { title: t('node.runningTasks'), dataIndex: 'running_tasks', width: 100 },
    {
      title: t('node.lastHeartbeat'),
      dataIndex: 'last_heartbeat_at',
      width: 170,
      render: formatTime
    },
    {
      title: t('node.actions'),
      width: 280,
      fixed: 'right',
      render: (_, row) => (
        <Space size="small">
          <Link to={`/nodes/${row.id}`}>{t('common.detail')}</Link>
          {row.status !== 1 && (
            <Button size="small" type="primary" onClick={() => void onEnable(row)}>
              {t('node.enable')}
            </Button>
          )}
          {row.status === 1 && (
            <Button size="small" onClick={() => onDisable(row)}>
              {t('node.disable')}
            </Button>
          )}
          <Button size="small" danger onClick={() => onDelete(row)}>
            {t('node.delete')}
          </Button>
        </Space>
      )
    }
  ]

  return (
    <Card
      title={t('node.list')}
      extra={
        <Space>
          <Input.Search
            allowClear
            placeholder={t('node.keyword')}
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            onSearch={() => {
              setPage(1)
              void load()
            }}
            style={{ width: 260 }}
          />
          <Select<number | undefined>
            allowClear
            placeholder={t('node.statusAll')}
            style={{ width: 140 }}
            value={status}
            onChange={(v) => {
              setStatus(v)
              setPage(1)
            }}
            options={[
              { value: 0, label: t('node.statusPending') },
              { value: 1, label: t('node.statusEnabled') },
              { value: 2, label: t('node.statusDisabled') },
              { value: 3, label: t('node.statusOffline') }
            ]}
          />
          <Button onClick={() => void load()}>{t('common.refresh')}</Button>
          <Link to="/cluster-tasks">
            <Button type="primary" icon={<CloudServerOutlined />}>
              {t('menu.clusterTasks')}
            </Button>
          </Link>
        </Space>
      }
    >
      <Table<NodeItem>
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
          pageSizeOptions: [10, 20, 50],
          onChange: (p, s) => {
            setPage(p)
            setSize(s)
          }
        }}
      />
    </Card>
  )
}

export default NodeListPage
