import React, { useEffect, useState } from 'react'
import {
  Button,
  Card,
  Descriptions,
  Modal,
  Popover,
  Progress,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import { nodeApi } from '../api/node'
import { taskApi } from '../api/task'
import type { NodeItem, NodeStatus, RunningTaskInfo, TaskItem, TaskState } from '../api/types'
import TerminalModal from '../components/TerminalModal'
import LogTailModal from '../components/LogTailModal'

const { Text } = Typography

/**
 * formatGB —— 服务端 `NodeMemInfo/NodeDiskInfo` 字段单位已经是 GB（与 HeartbeatReq 对齐），
 * 这里只做"保留 1 位小数 + GB 后缀 + 空保护"。
 */
const formatGB = (gb?: number) =>
  gb == null || gb <= 0 ? '-' : `${gb.toFixed(1)} GB`
const formatTime = (s?: string) =>
  s ? dayjs(s).format('YYYY-MM-DD HH:mm:ss') : '-'

// formatKB 自适应单位：< 1024k 显示 KB，< 1024^2 KB 显示 MB，否则 GB（保留 1 位小数）
// 用于 top 进程表格 VIRT / RES / SHR 列；undefined / 0 显示 '-'
const formatKB = (kb?: number): string => {
  if (kb == null || kb === 0) return '-'
  if (kb < 1024) return `${kb} KB`
  const mb = kb / 1024
  if (mb < 1024) return `${mb.toFixed(1)} MB`
  return `${(mb / 1024).toFixed(2)} GB`
}

// formatHMS 把"秒"格式化为 hh:mm:ss（top 命令的 TIME+ 列使用 1/100 秒精度，这里只展示秒级足够直观）
const formatHMS = (sec?: number): string => {
  if (sec == null || sec <= 0) return '-'
  const total = Math.floor(sec)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const pad = (n: number) => (n < 10 ? `0${n}` : `${n}`)
  return `${pad(h)}:${pad(m)}:${pad(s)}`
}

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

const NodeDetailPage: React.FC = () => {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { id } = useParams()
  const nodeIdNum = Number(id)
  const [node, setNode] = useState<NodeItem | null>(null)
  const [recent, setRecent] = useState<TaskItem[]>([])
  const [running, setRunning] = useState<RunningTaskInfo[]>([])
  const [loading, setLoading] = useState(false)
  const [termOpen, setTermOpen] = useState(false)
  const [logTailOpen, setLogTailOpen] = useState(false)

  const load = async () => {
    if (!nodeIdNum) return
    setLoading(true)
    try {
      const n = await nodeApi.get(nodeIdNum)
      setNode(n)
      try {
        const r = await taskApi.list({ page: 1, size: 20, node_id: n.node_id })
        setRecent(r.list || [])
      } catch {
        setRecent([])
      }
      try {
        const rt = await nodeApi.runningTasks(nodeIdNum)
        setRunning(rt.list || [])
      } catch {
        setRunning([])
      }
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load()
    const tm = setInterval(() => void load(), 5000)
    return () => clearInterval(tm)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nodeIdNum])

  const statusText = (s: NodeStatus) =>
    ({
      0: t('node.statusPending'),
      1: t('node.statusEnabled'),
      2: t('node.statusDisabled'),
      3: t('node.statusOffline')
    }[s])

  const statusColor = (s: NodeStatus) =>
    ({ 0: 'default', 1: 'success', 2: 'warning', 3: 'error' }[s] as string)

  const onEnable = async () => {
    if (!node) return
    await nodeApi.enable(node.id)
    void message.success(t('common.success'))
    void load()
  }

  const onDisable = () => {
    if (!node) return
    let reason = ''
    Modal.confirm({
      title: t('node.disable'),
      content: (
        <textarea
          rows={3}
          placeholder={t('node.inputDisableReason')}
          style={{ width: '100%', padding: 6 }}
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
        await nodeApi.disable(node.id, reason.trim())
        void message.success(t('common.success'))
        void load()
      }
    })
  }

  const labelsObj: Record<string, string> = (() => {
    if (!node?.labels) return {}
    try {
      return JSON.parse(node.labels) as Record<string, string>
    } catch {
      return {}
    }
  })()

  const onWSToggle = async (wsEnabled: boolean) => {
    if (!node) return
    await nodeApi.wsToggle(node.id, wsEnabled, wsEnabled ? node.ws_allow_exec : false)
    void message.success(t('common.success'))
    void load()
  }

  const onWSAllowExecToggle = async (wsAllowExec: boolean) => {
    if (!node) return
    await nodeApi.wsToggle(node.id, node.ws_enabled, wsAllowExec)
    void message.success(t('common.success'))
    void load()
  }

  // ============= HeartbeatReq 同构数据：cpu / mem / disk / top_processes =============
  // server 返回的 NodeItem 已严格按 HeartbeatReq 嵌套结构组织，
  // 任何旧的扁平字段（cpu_used_pct / mem_total / disk_total ...）均已下线。
  const cpu = node?.cpu
  const mem = node?.mem
  const disk = node?.disk

  // CPU 总占用率（已是百分比 0~100，两位小数）；零值时显示 0%
  const cpuUsedPct = cpu?.used_pct ?? 0
  const cpuPct = Math.min(100, Math.round(cpuUsedPct))

  // 高占用进程列表：直接从 cpu.top_processes 拿（嵌套结构，无需 JSON.parse）
  type TopProc = NonNullable<NonNullable<NodeItem['cpu']>['top_processes']>['process_list'][number]
  const topProcs: TopProc[] = cpu?.top_processes?.process_list ?? []
  const topMinPct = cpu?.top_processes?.top_used_min_pct ?? 10

  // 内存 / 磁盘的 used_pct 服务端已经算好；这里再做四舍五入兜底
  const memPct = Math.min(100, Math.round(mem?.used_pct ?? 0))
  const diskPct = Math.min(100, Math.round(disk?.used_pct ?? 0))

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
      render: (s: TaskState) => (
        <Tag color={stateColor[s]}>{t(`task.state${s.charAt(0).toUpperCase()}${s.slice(1)}`)}</Tag>
      )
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
        title={`${t('node.detail')} · ${node?.hostname || node?.node_id || '...'}`}
        loading={loading && !node}
        extra={
          <Space>
            {node?.ws_enabled && (
              <>
                <Button size="small" onClick={() => setLogTailOpen(true)}>
                  {t('node.logTail')}
                </Button>
                {node?.ws_allow_exec && (
                  <Button size="small" type="primary" onClick={() => setTermOpen(true)}>
                    {t('node.terminal')}
                  </Button>
                )}
              </>
            )}
            {node?.status !== 1 && (
              <Button type="primary" onClick={() => void onEnable()}>
                {t('node.enable')}
              </Button>
            )}
            {node?.status === 1 && (
              <Button onClick={onDisable}>{t('node.disable')}</Button>
            )}
            <Button onClick={() => navigate(-1)}>{t('common.back')}</Button>
          </Space>
        }
      >
        {node && (
          <Descriptions bordered size="small" column={2}>
            <Descriptions.Item label={t('node.nodeId')} span={2}>
              <Text copyable>{node.node_id}</Text>
            </Descriptions.Item>
            <Descriptions.Item label={t('node.ip')}>{node.ip}</Descriptions.Item>
            <Descriptions.Item label={t('node.hostname')}>
              {node.hostname}
            </Descriptions.Item>
            <Descriptions.Item label={t('node.status')}>
              <Tag color={statusColor(node.status)}>{statusText(node.status)}</Tag>
            </Descriptions.Item>
            <Descriptions.Item label={t('node.runningTasks')}>
              {node.running_tasks}
            </Descriptions.Item>
            <Descriptions.Item label={t('node.lastHeartbeat')}>
              {formatTime(node.last_heartbeat_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('node.createdAt')}>
              {formatTime(node.created_at)}
            </Descriptions.Item>
            {node.disable_reason && (
              <Descriptions.Item label={t('node.disableReason')} span={2}>
                <Text type="warning">{node.disable_reason}</Text>
              </Descriptions.Item>
            )}
            <Descriptions.Item label={t('node.labels')} span={2}>
              {Object.keys(labelsObj).length > 0 ? (
                <Space wrap>
                  {Object.entries(labelsObj).map(([k, v]) => (
                    <Tag key={k} color="geekblue">
                      {k}={v}
                    </Tag>
                  ))}
                </Space>
              ) : (
                '-'
              )}
            </Descriptions.Item>
            <Descriptions.Item label={t('node.wsEnabled')}>
              <Switch
                size="small"
                checked={node.ws_enabled}
                onChange={(v) => void onWSToggle(v)}
              />
            </Descriptions.Item>
            <Descriptions.Item label={t('node.wsAllowExec')}>
              <Switch
                size="small"
                checked={node.ws_allow_exec}
                disabled={!node.ws_enabled}
                onChange={(v) => void onWSAllowExecToggle(v)}
              />
            </Descriptions.Item>
            {node.ws_addr && (
              <Descriptions.Item label={t('node.wsAddr')} span={2}>
                <Text copyable>{node.ws_addr}</Text>
              </Descriptions.Item>
            )}
          </Descriptions>
        )}
      </Card>

      {node && (
        <Card title={t('node.resource')}>
          <Space size="large" wrap align="start">
            {/* CPU 块：圆形进度条；细分指标默认隐藏，鼠标悬停在进度条上时通过 Popover 浮窗展示 */}
            <div style={{ width: 200 }}>
              <div style={{ marginBottom: 8 }}>{t('node.cpu')}</div>
              <Popover
                trigger="hover"
                placement="right"
                title={t('node.cpu')}
                content={
                  <Descriptions
                    size="small"
                    column={1}
                    styles={{ label: { width: 110 } }}
                  >
                    <Descriptions.Item label={t('node.cpuCores')}>
                      {cpu?.total ?? 0}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.cpuUsedPct')}>
                      {cpuUsedPct.toFixed(2)}%
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.cpuIdlePct')}>
                      {(cpu?.idle_pct ?? Math.max(0, 100 - cpuUsedPct)).toFixed(2)}%
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.cpuSystemPct')}>
                      {(cpu?.system_pct ?? 0).toFixed(2)}%
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.cpuIoWaitPct')}>
                      {(cpu?.io_wait_pct ?? 0).toFixed(2)}%
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.cpuAgentPct')}>
                      {(cpu?.agent_pct ?? 0).toFixed(2)}%
                    </Descriptions.Item>
                  </Descriptions>
                }
                overlayStyle={{ maxWidth: 360 }}
              >
                {/* 用 span 包一层使 Popover 能稳定接收 hover 事件（Progress 自身不接管事件转发） */}
                <span style={{ display: 'inline-block', cursor: 'pointer' }}>
                  <Progress
                    type="circle"
                    size={120}
                    percent={cpuPct}
                    format={() => `${cpuUsedPct.toFixed(2)}%`}
                  />
                </span>
              </Popover>
            </div>
            {/* 内存块：圆环默认仅显示百分比；hover 时通过 Popover 展示详细资源用量 */}
            <div style={{ width: 200 }}>
              <div style={{ marginBottom: 8 }}>{t('node.mem')}</div>
              <Popover
                trigger="hover"
                placement="right"
                title={t('node.mem')}
                content={
                  <Descriptions
                    size="small"
                    column={1}
                    styles={{ label: { width: 110 } }}
                  >
                    <Descriptions.Item label={t('node.memTotal')}>
                      {formatGB(mem?.total)}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.memUsed')}>
                      {formatGB(mem?.used)}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.memAvail')}>
                      {formatGB(Math.max(0, (mem?.total || 0) - (mem?.used || 0)))}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.memUsedPct')}>
                      {memPct}%
                    </Descriptions.Item>
                  </Descriptions>
                }
                overlayStyle={{ maxWidth: 360 }}
              >
                <span style={{ display: 'inline-block', cursor: 'pointer' }}>
                  <Progress
                    type="circle"
                    size={120}
                    percent={memPct}
                    format={() => `${memPct}%`}
                  />
                </span>
              </Popover>
            </div>
            {/* 磁盘块：同上，根分区总量/已用/剩余/使用率 */}
            <div style={{ width: 200 }}>
              <div style={{ marginBottom: 8 }}>{t('node.disk')}</div>
              <Popover
                trigger="hover"
                placement="right"
                title={t('node.disk')}
                content={
                  <Descriptions
                    size="small"
                    column={1}
                    styles={{ label: { width: 110 } }}
                  >
                    <Descriptions.Item label={t('node.diskTotal')}>
                      {formatGB(disk?.total)}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.diskUsed')}>
                      {formatGB(disk?.used)}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.diskAvail')}>
                      {formatGB(disk?.avail)}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('node.diskUsedPct')}>
                      {diskPct}%
                    </Descriptions.Item>
                  </Descriptions>
                }
                overlayStyle={{ maxWidth: 360 }}
              >
                <span style={{ display: 'inline-block', cursor: 'pointer' }}>
                  <Progress
                    type="circle"
                    size={120}
                    percent={diskPct}
                    format={() => `${diskPct}%`}
                  />
                </span>
              </Popover>
            </div>
          </Space>

          {/* 高占用进程：单核占用 ≥ 阈值（默认 10%）的进程列表（agent 端阈值，server 透传） */}
          <div style={{ marginTop: 16 }}>
            <div style={{ marginBottom: 8, fontWeight: 500 }}>
              {t('node.topProcessesTitleDynamic', { pct: topMinPct })}
            </div>
            <Table<TopProc>
              size="small"
              rowKey="pid"
              dataSource={topProcs}
              pagination={false}
              scroll={{ x: 'max-content' }}
              locale={{
                emptyText: t('node.topProcessesEmptyDynamic', { pct: topMinPct })
              }}
              columns={[
                { title: 'PID', dataIndex: 'pid', width: 80 },
                {
                  title: t('node.topProcessUser'),
                  dataIndex: 'user',
                  width: 100,
                  render: (v?: string) => v || '-'
                },
                {
                  // 进程状态 S：D/R/S/T/Z（鼠标 hover 出全称）
                  title: t('node.topProcessState'),
                  dataIndex: 'state',
                  width: 60,
                  render: (v?: string) => {
                    const code = (v || '').toUpperCase()
                    if (!code) return '-'
                    const tip = t(`node.topProcessStateDesc.${code}`, {
                      defaultValue: code
                    })
                    return <span title={tip}>{code}</span>
                  }
                },
                {
                  title: t('node.topProcessCpu'),
                  dataIndex: 'cpu',
                  width: 110,
                  render: (v: number) => `${(v ?? 0).toFixed(2)}%`,
                  sorter: (a, b) => (a.cpu ?? 0) - (b.cpu ?? 0),
                  defaultSortOrder: 'descend'
                },
                {
                  // %MEM
                  title: t('node.topProcessMemPct'),
                  dataIndex: 'mem_pct',
                  width: 100,
                  render: (v?: number) =>
                    v == null ? '-' : `${v.toFixed(2)}%`,
                  sorter: (a, b) => (a.mem_pct ?? 0) - (b.mem_pct ?? 0)
                },
                {
                  // TIME+ 秒 → hh:mm:ss
                  title: t('node.topProcessTime'),
                  dataIndex: 'time_sec',
                  width: 110,
                  render: (v?: number) => formatHMS(v),
                  sorter: (a, b) => (a.time_sec ?? 0) - (b.time_sec ?? 0)
                },
                {
                  // VIRT (kb) → 自适应单位
                  title: t('node.topProcessVirt'),
                  dataIndex: 'virt_kb',
                  width: 110,
                  render: (v?: number) => formatKB(v),
                  sorter: (a, b) => (a.virt_kb ?? 0) - (b.virt_kb ?? 0)
                },
                {
                  // RES (kb)
                  title: t('node.topProcessRes'),
                  dataIndex: 'res_kb',
                  width: 110,
                  render: (v?: number) => formatKB(v),
                  sorter: (a, b) => (a.res_kb ?? 0) - (b.res_kb ?? 0)
                },
                {
                  // SHR (kb)
                  title: t('node.topProcessShr'),
                  dataIndex: 'shr_kb',
                  width: 100,
                  render: (v?: number) => formatKB(v),
                  sorter: (a, b) => (a.shr_kb ?? 0) - (b.shr_kb ?? 0)
                },
                {
                  // COMMAND：短命令名（process.Name），与完整 cmdline 区分
                  title: t('node.topProcessCommand'),
                  dataIndex: 'command',
                  width: 140,
                  ellipsis: true,
                  render: (v?: string) => v || '-'
                },
                {
                  title: t('node.topProcessCmd'),
                  dataIndex: 'cmd',
                  ellipsis: true,
                  render: (v: string) => (
                    <Text copyable style={{ fontFamily: 'monospace' }}>
                      {v}
                    </Text>
                  )
                }
              ]}
            />
          </div>
        </Card>
      )}

      <Card title={t('node.recentTasks')}>
        <Table<TaskItem>
          rowKey="id"
          size="small"
          dataSource={recent}
          columns={taskCols}
          pagination={false}
        />
      </Card>

      {node && (
        <Card
          title={t('node.runningTasksTitle')}
          extra={
            <Link
              to={`/tasks?node_id=${encodeURIComponent(node.node_id)}&state=running`}
            >
              {t('node.viewInTaskList')}
            </Link>
          }
        >
          <Table<RunningTaskInfo>
            rowKey="task_id"
            size="small"
            dataSource={running}
            pagination={false}
            locale={{ emptyText: t('node.runningEmpty') }}
            columns={[
              {
                title: t('task.name'),
                dataIndex: 'name',
                render: (v?: string) => v || '-'
              },
              {
                title: 'Task ID',
                dataIndex: 'task_id',
                ellipsis: true,
                render: (v: string) => (
                  <Link to={`/tasks?keyword=${encodeURIComponent(v)}`}>{v}</Link>
                )
              },
              { title: t('node.pid'), dataIndex: 'pid', width: 100 },
              {
                title: t('task.startedAt' as never, t('task.createdAt')),
                dataIndex: 'started_at',
                width: 180,
                render: (v?: number) =>
                  v ? dayjs(v * 1000).format('YYYY-MM-DD HH:mm:ss') : '-'
              }
            ]}
          />
        </Card>
      )}

      {node && (
        <TerminalModal
          open={termOpen}
          nodeId={node.id}
          hostLabel={node.hostname || node.node_id}
          onClose={() => setTermOpen(false)}
        />
      )}
      {node && (
        <LogTailModal
          open={logTailOpen}
          nodeId={node.id}
          onClose={() => setLogTailOpen(false)}
        />
      )}
    </Space>
  )
}

export default NodeDetailPage
