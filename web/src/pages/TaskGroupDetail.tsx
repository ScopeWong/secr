import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Radio,
  Select,
  Space,
  Table,
  Tag,
  Transfer,
  Typography,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import {
  taskGroupApi,
  type AddTaskInGroupReq,
  type SubmitGroupResp,
  type TaskGroupDetail
} from '../api/task_group'
import { taskApi } from '../api/task'
import { nodeApi } from '../api/node'
import { namespaceApi, type NamespaceItem } from '../api/namespace'
import type { NodeItem, TaskItem, TaskState } from '../api/types'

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

const TaskGroupDetailPage: React.FC = () => {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { id } = useParams()
  const gid = Number(id)

  const [detail, setDetail] = useState<TaskGroupDetail | null>(null)
  const [loading, setLoading] = useState(false)
  const [namespaces, setNamespaces] = useState<NamespaceItem[]>([])

  const [editOpen, setEditOpen] = useState(false)
  const [editForm] = Form.useForm<{
    name?: string
    description?: string
    namespace_id?: number
    cpu_limit?: number
    mem_limit_mb?: number
  }>()

  const [addOpen, setAddOpen] = useState(false)
  const [addForm] = Form.useForm<AddTaskInGroupReq>()
  const [enabledNodes, setEnabledNodes] = useState<NodeItem[]>([])

  const [attachOpen, setAttachOpen] = useState(false)
  const [draftFreeTasks, setDraftFreeTasks] = useState<TaskItem[]>([])
  const [attachTargets, setAttachTargets] = useState<string[]>([])
  const [attachLoading, setAttachLoading] = useState(false)

  const [submitResult, setSubmitResult] = useState<SubmitGroupResp | null>(null)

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

  const nsMap = useMemo(() => {
    const m = new Map<number, string>()
    namespaces.forEach((n) => m.set(n.id, n.name))
    return m
  }, [namespaces])

  const loadDetail = useCallback(async () => {
    if (!gid) return
    setLoading(true)
    try {
      const d = await taskGroupApi.get(gid)
      setDetail(d)
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setLoading(false)
    }
  }, [gid])

  useEffect(() => {
    void loadDetail()
  }, [loadDetail])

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

  const isDraft = detail?.state === 'draft'

  const openEdit = () => {
    if (!detail) return
    editForm.setFieldsValue({
      name: detail.name,
      description: detail.description,
      namespace_id: detail.namespace_id,
      cpu_limit: detail.cpu_limit,
      mem_limit_mb: detail.mem_limit_mb
    })
    setEditOpen(true)
  }

  const submitEdit = async () => {
    const v = await editForm.validateFields()
    try {
      await taskGroupApi.update(gid, v)
      message.success(t('common.success'))
      setEditOpen(false)
      void loadDetail()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const onDelete = () => {
    Modal.confirm({
      title: t('taskGroup.confirmDelete'),
      okType: 'danger',
      onOk: async () => {
        try {
          await taskGroupApi.remove(gid)
          message.success(t('common.success'))
          navigate('/task-groups')
        } catch (e) {
          message.error((e as Error).message)
        }
      }
    })
  }

  const openAdd = async () => {
    try {
      const r = await nodeApi.list({ page: 1, size: 200, status: 1 })
      setEnabledNodes(r.list || [])
    } catch {
      setEnabledNodes([])
    }
    addForm.resetFields()
    addForm.setFieldsValue({
      target_mode: 'auto',
      cpu_limit: 50,
      mem_limit_mb: 512,
      timeout_sec: 600,
      callback_auth: ''
    })
    setAddOpen(true)
  }

  const submitAdd = async () => {
    const v = await addForm.validateFields()
    if (v.target_mode === 'manual' && !v.target_node_id) {
      message.error(t('task.targetNode'))
      return
    }
    try {
      await taskGroupApi.addTask(gid, v)
      message.success(t('common.success'))
      setAddOpen(false)
      void loadDetail()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const openAttach = async () => {
    try {
      const r = await taskApi.draftFree({ limit: 500 })
      setDraftFreeTasks(r.list || [])
      setAttachTargets([])
      setAttachOpen(true)
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const submitAttach = async () => {
    if (attachTargets.length === 0) {
      setAttachOpen(false)
      return
    }
    setAttachLoading(true)
    try {
      await taskGroupApi.attach(
        gid,
        attachTargets.map((s) => Number(s))
      )
      message.success(t('common.success'))
      setAttachOpen(false)
      void loadDetail()
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setAttachLoading(false)
    }
  }

  const onDetach = (row: TaskItem) => {
    Modal.confirm({
      title: t('taskGroup.confirmDetach'),
      content: row.name,
      onOk: async () => {
        try {
          await taskGroupApi.detach(gid, row.id)
          message.success(t('common.success'))
          void loadDetail()
        } catch (e) {
          message.error((e as Error).message)
        }
      }
    })
  }

  const onSubmitTask = async (row: TaskItem) => {
    try {
      await taskApi.submit(row.id)
      message.success(t('common.success'))
      void loadDetail()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const onDeleteDraftTask = (row: TaskItem) => {
    Modal.confirm({
      title: t('task.confirmDeleteDraft'),
      okType: 'danger',
      onOk: async () => {
        try {
          await taskApi.removeDraft(row.id)
          message.success(t('common.success'))
          void loadDetail()
        } catch (e) {
          message.error((e as Error).message)
        }
      }
    })
  }

  const onSubmitGroup = () => {
    Modal.confirm({
      title: t('taskGroup.confirmSubmit'),
      onOk: async () => {
        try {
          const res = await taskGroupApi.submit(gid)
          setSubmitResult(res)
          void loadDetail()
        } catch (e) {
          message.error((e as Error).message)
        }
      }
    })
  }

  const transferData = useMemo(
    () =>
      draftFreeTasks.map((tk) => ({
        key: String(tk.id),
        title: tk.name,
        description: tk.cmd
      })),
    [draftFreeTasks]
  )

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
      width: 130,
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
    },
    {
      title: t('node.actions'),
      width: 240,
      fixed: 'right',
      render: (_, row) => (
        <Space size="small">
          <Link to={`/tasks/${row.id}`}>{t('common.detail')}</Link>
          {row.state === 'draft' && isDraft && (
            <>
              <Button size="small" onClick={() => void onSubmitTask(row)}>
                {t('task.submitDraft')}
              </Button>
              <Button size="small" onClick={() => onDetach(row)}>
                {t('taskGroup.detach')}
              </Button>
              <Button
                size="small"
                danger
                onClick={() => onDeleteDraftTask(row)}
              >
                {t('task.deleteDraft')}
              </Button>
            </>
          )}
        </Space>
      )
    }
  ]

  return (
    <Space direction="vertical" style={{ width: '100%' }} size={16}>
      <Card
        title={`${t('taskGroup.detail')} · ${detail?.name || '...'}`}
        loading={loading && !detail}
        extra={
          <Space>
            {isDraft && (
              <Button type="primary" onClick={onSubmitGroup}>
                {t('taskGroup.submit')}
              </Button>
            )}
            <Button onClick={openEdit} disabled={!isDraft}>
              {t('taskGroup.edit')}
            </Button>
            <Button danger onClick={onDelete} disabled={!isDraft}>
              {t('common.delete')}
            </Button>
            <Button onClick={() => navigate(-1)}>{t('common.back')}</Button>
          </Space>
        }
      >
        {detail && (
          <Descriptions bordered size="small" column={2}>
            <Descriptions.Item label={t('taskGroup.name')}>
              <Text copyable>{detail.name}</Text>
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.state')}>
              {(() => {
                const s = detail.state
                const color =
                  s === 'submitted'
                    ? 'processing'
                    : s === 'succeeded'
                    ? 'success'
                    : s === 'failed'
                    ? 'error'
                    : s === 'partial_succeeded'
                    ? 'warning'
                    : 'default'
                const text =
                  s === 'submitted'
                    ? t('taskGroup.stateSubmitted')
                    : s === 'succeeded'
                    ? t('taskGroup.stateSucceeded')
                    : s === 'failed'
                    ? t('taskGroup.stateFailed')
                    : s === 'partial_succeeded'
                    ? t('taskGroup.statePartialSucceeded')
                    : t('taskGroup.stateDraft')
                return <Tag color={color}>{text}</Tag>
              })()}
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.description')} span={2}>
              {detail.description || '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.namespace')}>
              {detail.namespace_id && detail.namespace_id > 0
                ? nsMap.get(detail.namespace_id) || `#${detail.namespace_id}`
                : t('namespace.none')}
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.tasksCount')}>
              {detail.tasks?.length || 0}
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.operator')}>
              {detail.operator || '-'}
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.groupId')}>
              <Text copyable>{detail.group_id}</Text>
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.createdAt')}>
              {formatTime(detail.created_at)}
            </Descriptions.Item>
            <Descriptions.Item label={t('taskGroup.submittedAt')}>
              {formatTime(detail.submitted_at)}
            </Descriptions.Item>
          </Descriptions>
        )}
      </Card>

      <Card
        title={`${t('taskGroup.tabTasks')} (${detail?.tasks?.length || 0})`}
        extra={
          isDraft && (
            <Space>
              <Button onClick={() => void openAttach()}>
                {t('taskGroup.attachTask')}
              </Button>
              <Button type="primary" onClick={() => void openAdd()}>
                {t('taskGroup.addTask')}
              </Button>
            </Space>
          )
        }
      >
        <Table<TaskItem>
          rowKey="id"
          size="small"
          dataSource={detail?.tasks || []}
          columns={taskCols}
          scroll={{ x: 1200 }}
          pagination={false}
        />
      </Card>

      <Modal
        title={t('taskGroup.edit')}
        open={editOpen}
        onCancel={() => setEditOpen(false)}
        onOk={() => void submitEdit()}
        destroyOnClose
      >
        <Form layout="vertical" form={editForm} preserve={false}>
          <Form.Item name="name" label={t('taskGroup.name')}>
            <Input maxLength={128} />
          </Form.Item>
          <Form.Item name="description" label={t('taskGroup.description')}>
            <Input.TextArea rows={3} />
          </Form.Item>
          <Form.Item name="namespace_id" label={t('taskGroup.namespace')}>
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

      <Modal
        title={t('taskGroup.addTask')}
        open={addOpen}
        onCancel={() => setAddOpen(false)}
        onOk={() => void submitAdd()}
        okText={t('task.submit')}
        cancelText={t('common.cancel')}
        destroyOnClose
        width={640}
      >
        <Form<AddTaskInGroupReq> form={addForm} layout="vertical">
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
                >
                  <Select
                    showSearch
                    optionFilterProp="label"
                    options={enabledNodes.map((n) => ({
                      value: n.node_id,
                      label: `${n.node_id} (${n.ip})`
                    }))}
                  />
                </Form.Item>
              ) : null
            }
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={t('taskGroup.attachTask')}
        open={attachOpen}
        onCancel={() => setAttachOpen(false)}
        onOk={() => void submitAttach()}
        confirmLoading={attachLoading}
        width={760}
        destroyOnClose
      >
        <Text type="secondary" style={{ display: 'block', marginBottom: 12 }}>
          {t('taskGroup.selectDraftTasks')}
        </Text>
        {draftFreeTasks.length === 0 ? (
          <Alert type="info" message={t('taskGroup.noDraftTasks')} />
        ) : (
          <Transfer
            dataSource={transferData}
            targetKeys={attachTargets}
            onChange={(keys) => setAttachTargets(keys as string[])}
            render={(item) =>
              `${item.title} - ${(item.description || '').slice(0, 40)}`
            }
            listStyle={{ width: 320, height: 380 }}
            showSearch
            filterOption={(input, item) =>
              (item.title || '').toLowerCase().includes(input.toLowerCase())
            }
          />
        )}
      </Modal>

      <Modal
        title={t('taskGroup.submitResult')}
        open={!!submitResult}
        onCancel={() => setSubmitResult(null)}
        onOk={() => setSubmitResult(null)}
        cancelButtonProps={{ style: { display: 'none' } }}
      >
        {submitResult && (
          <Space direction="vertical" style={{ width: '100%' }}>
            <Alert
              type="success"
              message={`${t('taskGroup.submitted')}: ${submitResult.submitted.length}`}
            />
            {submitResult.failed.length > 0 && (
              <Alert
                type="error"
                message={`${t('taskGroup.submitFailed')}: ${submitResult.failed.length}`}
                description={
                  <ul style={{ margin: 0, paddingLeft: 16 }}>
                    {submitResult.failed.map((f) => (
                      <li key={f.task_id}>
                        #{f.task_id} - {f.reason}
                      </li>
                    ))}
                  </ul>
                }
              />
            )}
          </Space>
        )}
      </Modal>
    </Space>
  )
}

export default TaskGroupDetailPage
