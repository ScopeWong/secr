import React, { useCallback, useEffect, useState } from 'react'
import {
  Button,
  Card,
  Form,
  Input,
  Modal,
  Space,
  Table,
  message
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { namespaceApi, type NamespaceItem } from '../api/namespace'

const formatTime = (s?: string) => (s ? new Date(s).toLocaleString() : '-')

const NamespaceListPage: React.FC = () => {
  const { t } = useTranslation()
  const [list, setList] = useState<NamespaceItem[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [loading, setLoading] = useState(false)

  const [createOpen, setCreateOpen] = useState(false)
  const [createForm] = Form.useForm<{ name: string; description?: string }>()

  const fetchList = useCallback(async () => {
    setLoading(true)
    try {
      const r = await namespaceApi.list({ page, size, keyword })
      setList(r.list)
      setTotal(r.total)
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setLoading(false)
    }
  }, [page, size, keyword])

  useEffect(() => {
    void fetchList()
  }, [fetchList])

  const onCreate = async () => {
    const values = await createForm.validateFields()
    try {
      await namespaceApi.create(values)
      message.success(t('common.success'))
      setCreateOpen(false)
      createForm.resetFields()
      void fetchList()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const onDelete = (row: NamespaceItem) => {
    Modal.confirm({
      title: t('namespace.confirmDelete'),
      onOk: async () => {
        try {
          await namespaceApi.remove(row.id)
          message.success(t('common.success'))
          void fetchList()
        } catch (e) {
          message.error((e as Error).message)
        }
      }
    })
  }

  const columns: ColumnsType<NamespaceItem> = [
    {
      title: t('namespace.name'),
      dataIndex: 'name',
      width: 200,
      render: (v: string, row) => <Link to={`/namespaces/${row.id}`}>{v}</Link>
    },
    {
      title: t('namespace.description'),
      dataIndex: 'description',
      ellipsis: true
    },
    {
      title: t('namespace.createdBy'),
      dataIndex: 'created_by',
      width: 140,
      render: (v?: string) => v || '-'
    },
    {
      title: t('namespace.createdAt'),
      dataIndex: 'created_at',
      width: 180,
      render: formatTime
    },
    {
      title: t('node.actions'),
      width: 200,
      fixed: 'right',
      render: (_, row) => (
        <Space size="small">
          <Link to={`/namespaces/${row.id}`}>{t('common.detail')}</Link>
          <Button size="small" danger onClick={() => onDelete(row)}>
            {t('common.delete')}
          </Button>
        </Space>
      )
    }
  ]

  return (
    <Card
      title={t('namespace.list')}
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
          <Button onClick={() => void fetchList()}>{t('common.refresh')}</Button>
          <Button type="primary" onClick={() => setCreateOpen(true)}>
            {t('namespace.create')}
          </Button>
        </Space>
      }
    >
      <Table
        rowKey="id"
        loading={loading}
        columns={columns}
        dataSource={list}
        scroll={{ x: 900 }}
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
        title={t('namespace.create')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void onCreate()}
        destroyOnClose
      >
        <Form layout="vertical" form={createForm} preserve={false}>
          <Form.Item
            name="name"
            label={t('namespace.name')}
            rules={[
              { required: true },
              {
                pattern: /^[a-zA-Z0-9_-]{1,64}$/,
                message: t('namespace.nameInvalid')
              }
            ]}
            extra={t('namespace.nameHint')}
          >
            <Input placeholder="my-team-prod" />
          </Form.Item>
          <Form.Item name="description" label={t('namespace.description')}>
            <Input.TextArea
              rows={3}
              placeholder={t('namespace.descriptionPlaceholder')}
            />
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  )
}

export default NamespaceListPage
