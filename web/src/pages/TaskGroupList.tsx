import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  taskGroupApi,
  type TaskGroupItem,
  type TaskGroupState,
  type CreateTaskGroupReq
} from '../api/task_group'
import { namespaceApi, type NamespaceItem } from '../api/namespace'

const formatTime = (s?: string) => (s ? new Date(s).toLocaleString() : '-')

const TaskGroupListPage: React.FC = () => {
  const { t } = useTranslation()
  const [list, setList] = useState<TaskGroupItem[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [stateFilter, setStateFilter] = useState<TaskGroupState | undefined>()
  const [nsFilter, setNsFilter] = useState<number | undefined>()
  const [loading, setLoading] = useState(false)
  const [namespaces, setNamespaces] = useState<NamespaceItem[]>([])

  const [createOpen, setCreateOpen] = useState(false)
  const [createForm] = Form.useForm<CreateTaskGroupReq>()

  const nsMap = useMemo(() => {
    const m = new Map<number, string>()
    namespaces.forEach((n) => m.set(n.id, n.name))
    return m
  }, [namespaces])

  const fetchList = useCallback(async () => {
    setLoading(true)
    try {
      const r = await taskGroupApi.list({
        page,
        size,
        keyword: keyword || undefined,
        state: stateFilter,
        namespace_id: nsFilter
      })
      setList(r.list || [])
      setTotal(r.total || 0)
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setLoading(false)
    }
  }, [page, size, keyword, stateFilter, nsFilter])

  useEffect(() => {
    void fetchList()
  }, [fetchList])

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

  const onCreate = async () => {
    const v = await createForm.validateFields()
    try {
      await taskGroupApi.create(v)
      message.success(t('common.success'))
      setCreateOpen(false)
      createForm.resetFields()
      void fetchList()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const onDelete = (row: TaskGroupItem) => {
    // 先拉详情看子任务数；据此决定是否需要二级选择
    void (async () => {
      let taskCount = 0
      try {
        const d = await taskGroupApi.get(row.id)
        taskCount = (d.tasks || []).length
      } catch {
        // 拉不到详情就退化到原有的简单确认
      }

      // 无子任务：和过去一样的简单确认
      if (taskCount === 0) {
        Modal.confirm({
          title: t('taskGroup.confirmDelete'),
          okType: 'danger',
          onOk: async () => {
            try {
              await taskGroupApi.remove(row.id)
              message.success(t('common.success'))
              void fetchList()
            } catch (e) {
              message.error((e as Error).message)
            }
          }
        })
        return
      }

      // 有子任务：弹"删除子任务 / 解关联再删 / 取消"三选一
      let modalRef: ReturnType<typeof Modal.confirm> | null = null
      const close = () => {
        modalRef?.destroy()
      }
      const doCascadeDelete = async () => {
        try {
          await taskGroupApi.remove(row.id)
          message.success(t('common.success'))
          close()
          void fetchList()
        } catch (e) {
          message.error((e as Error).message)
        }
      }
      const doDetachThenDelete = async () => {
        try {
          // 先尝试逐个 detach 草稿子任务（detach 仅对 draft 有效；非 draft 由后端 Delete 自动解关联）
          const detail = await taskGroupApi.get(row.id)
          const drafts = (detail.tasks || []).filter((tk) => tk.state === 'draft')
          let okCnt = 0
          for (const tk of drafts) {
            try {
              await taskGroupApi.detach(row.id, tk.id)
              okCnt++
            } catch {
              // 单条失败不阻塞整体；继续
            }
          }
          if (drafts.length > 0) {
            message.info(
              t('taskGroup.detachAllPartial', { ok: okCnt, total: drafts.length })
            )
          }
          await taskGroupApi.remove(row.id)
          message.success(t('common.success'))
          close()
          void fetchList()
        } catch (e) {
          message.error((e as Error).message)
        }
      }
      modalRef = Modal.confirm({
        title: t('taskGroup.deleteWithTasksTitle', { count: taskCount }),
        content: (
          <Space direction="vertical" style={{ marginTop: 8 }}>
            <span>{t('taskGroup.deleteWithTasksContent')}</span>
          </Space>
        ),
        icon: null,
        okButtonProps: { style: { display: 'none' } },
        cancelButtonProps: { style: { display: 'none' } },
        footer: (
          <Space style={{ marginTop: 12 }}>
            <Button onClick={() => close()}>{t('common.cancel')}</Button>
            <Button onClick={() => void doDetachThenDelete()}>
              {t('taskGroup.deleteDetach')}
            </Button>
            <Button danger type="primary" onClick={() => void doCascadeDelete()}>
              {t('taskGroup.deleteCascade')}
            </Button>
          </Space>
        )
      })
    })()
  }

  const stateText = (s: TaskGroupState) => {
    switch (s) {
      case 'submitted':
        return t('taskGroup.stateSubmitted')
      case 'succeeded':
        return t('taskGroup.stateSucceeded')
      case 'failed':
        return t('taskGroup.stateFailed')
      case 'partial_succeeded':
        return t('taskGroup.statePartialSucceeded')
      default:
        return t('taskGroup.stateDraft')
    }
  }
  const stateColor = (s: TaskGroupState) => {
    switch (s) {
      case 'submitted':
        return 'processing'
      case 'succeeded':
        return 'success'
      case 'failed':
        return 'error'
      case 'partial_succeeded':
        return 'warning'
      default:
        return 'default'
    }
  }

  const columns: ColumnsType<TaskGroupItem> = [
    {
      title: t('taskGroup.name'),
      dataIndex: 'name',
      render: (v: string, row) => <Link to={`/task-groups/${row.id}`}>{v}</Link>
    },
    {
      title: t('taskGroup.description'),
      dataIndex: 'description',
      ellipsis: true,
      render: (v?: string) => v || '-'
    },
    {
      title: t('taskGroup.namespace'),
      dataIndex: 'namespace_id',
      width: 160,
      render: (v?: number) =>
        v && v > 0 ? nsMap.get(v) || `#${v}` : t('namespace.none')
    },
    {
      title: t('taskGroup.state'),
      dataIndex: 'state',
      width: 110,
      render: (s: TaskGroupState) => <Tag color={stateColor(s)}>{stateText(s)}</Tag>
    },
    {
      title: t('taskGroup.operator'),
      dataIndex: 'operator',
      width: 120,
      render: (v?: string) => v || '-'
    },
    {
      title: t('taskGroup.createdAt'),
      dataIndex: 'created_at',
      width: 170,
      render: formatTime
    },
    {
      title: t('node.actions'),
      width: 160,
      fixed: 'right',
      render: (_, row) => (
        <Space size="small">
          <Link to={`/task-groups/${row.id}`}>{t('common.detail')}</Link>
          {row.state === 'draft' && (
            <Button size="small" danger onClick={() => onDelete(row)}>
              {t('common.delete')}
            </Button>
          )}
        </Space>
      )
    }
  ]

  return (
    <Card
      title={t('taskGroup.list')}
      extra={
        <Space>
          <Input.Search
            placeholder={t('common.search')}
            allowClear
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            onSearch={() => {
              setPage(1)
              void fetchList()
            }}
            style={{ width: 220 }}
          />
          <Select<TaskGroupState | undefined>
            allowClear
            placeholder={t('taskGroup.state')}
            style={{ width: 140 }}
            value={stateFilter}
            onChange={(v) => {
              setStateFilter(v)
              setPage(1)
            }}
            options={[
              { value: 'draft', label: t('taskGroup.stateDraft') },
              { value: 'submitted', label: t('taskGroup.stateSubmitted') },
              { value: 'succeeded', label: t('taskGroup.stateSucceeded') },
              { value: 'failed', label: t('taskGroup.stateFailed') },
              {
                value: 'partial_succeeded',
                label: t('taskGroup.statePartialSucceeded')
              }
            ]}
          />
          <Select<number | undefined>
            allowClear
            placeholder={t('namespace.placeholder')}
            style={{ width: 180 }}
            value={nsFilter}
            onChange={(v) => {
              setNsFilter(v)
              setPage(1)
            }}
            options={namespaces.map((n) => ({ value: n.id, label: n.name }))}
          />
          <Button onClick={() => void fetchList()}>{t('common.refresh')}</Button>
          <Button type="primary" onClick={() => setCreateOpen(true)}>
            {t('taskGroup.create')}
          </Button>
        </Space>
      }
    >
      <Table
        rowKey="id"
        loading={loading}
        columns={columns}
        dataSource={list}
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

      <Modal
        title={t('taskGroup.create')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void onCreate()}
        destroyOnClose
      >
        <Form layout="vertical" form={createForm} preserve={false}>
          <Form.Item
            name="name"
            label={t('taskGroup.name')}
            rules={[{ required: true, max: 128 }]}
          >
            <Input maxLength={128} />
          </Form.Item>
          <Form.Item name="description" label={t('taskGroup.description')}>
            <Input.TextArea rows={3} />
          </Form.Item>
          <Form.Item
            name="namespace_id"
            label={t('taskGroup.namespace')}
            extra={t('taskGroup.namespacePlaceholder')}
          >
            <Select<number | undefined>
              allowClear
              placeholder={t('namespace.placeholder')}
              options={namespaces.map((n) => ({ value: n.id, label: n.name }))}
            />
          </Form.Item>
          <Form.Item
            name="cpu_limit"
            label={t('taskGroup.cpuLimit')}
            extra={t('taskGroup.limitsExtra')}
          >
            <InputNumber min={0} max={100} step={1} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="mem_limit_mb" label={t('taskGroup.memLimitMB')}>
            <InputNumber min={0} step={64} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  )
}

export default TaskGroupListPage
