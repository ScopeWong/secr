import React, { useEffect, useState } from 'react'
import { Card, Button, Table, Space, Typography, Alert, Tag } from 'antd'
import { DownloadOutlined, ReloadOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { docsApi, type ProtoFile, type ProtoListResp } from '../api/docs'

/**
 * API 文档页：
 *   - 调用 GET /api/v1/docs/proto（proto DocsService）拉取 proto 文件清单
 *   - 提供"下载 protobuf 包"按钮，直链到 GET /api/v1/docs/proto.zip（stdlib 二进制流）
 *   - 当部署未携带 proto（available=false）时，仅展示提示文案与已知 HTTP 路由表
 *
 * 设计取舍：
 *   - 直接 window.open 下载 zip，避免走 axios 的 JSON 拦截器（zip 是二进制流）
 *   - HTTP 路由表硬编码在前端，作为"无 proto 部署"时的兜底文档
 */

const ApiDocsPage: React.FC = () => {
  const { t } = useTranslation()
  const [data, setData] = useState<ProtoListResp | null>(null)
  const [loading, setLoading] = useState(false)

  const load = async () => {
    setLoading(true)
    try {
      const resp = await docsApi.list()
      setData(resp)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load()
  }, [])

  const handleDownload = () => {
    // 二进制下载，绕开 JSON 拦截器
    window.open(docsApi.zipUrl, '_blank')
  }

  // 为"无 proto 部署"准备一份关键 HTTP 路由速查（按页面模块切分后的最新契约）
  const HTTP_ROUTES: Array<{ method: string; path: string; desc: string }> = [
    { method: 'POST', path: '/api/v1/auth/login', desc: 'Console login' },
    { method: 'POST', path: '/api/v1/auth/logout', desc: 'Console logout' },
    { method: 'GET', path: '/api/v1/nodes', desc: 'List nodes' },
    { method: 'POST', path: '/api/v1/nodes/{id}/enable', desc: 'Enable node' },
    { method: 'POST', path: '/api/v1/nodes/{id}/disable', desc: 'Disable node' },
    { method: 'GET', path: '/api/v1/tasks', desc: 'List tasks' },
    { method: 'POST', path: '/api/v1/tasks', desc: 'Create task' },
    { method: 'GET', path: '/api/v1/instances', desc: 'List task runs (instances)' },
    { method: 'GET', path: '/api/v1/namespaces', desc: 'List namespaces' },
    { method: 'GET', path: '/api/v1/task_groups', desc: 'List task groups' },
    { method: 'GET', path: '/api/v1/audits', desc: 'List audit records' },
    { method: 'GET', path: '/api/v1/alerts/channels', desc: 'List alert channels' },
    { method: 'GET', path: '/api/v1/alerts/events', desc: 'List alert events' },
    { method: 'GET', path: '/api/v1/tasks/{id}/callbacks', desc: 'List task callback logs' },
    { method: 'GET', path: '/api/v1/auth_keys', desc: 'List auth keys' },
    { method: 'POST', path: '/api/v1/cluster_tasks/install_agent', desc: 'Install agent on remote node' },
    { method: 'GET', path: '/api/v1/config', desc: 'Get global config' },
    { method: 'PUT', path: '/api/v1/config', desc: 'Update global config' }
  ]

  return (
    <div>
      <Card
        title={t('apiDocs.title')}
        extra={
          <Space>
            <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
              {t('apiDocs.refresh')}
            </Button>
            <Button
              type="primary"
              icon={<DownloadOutlined />}
              disabled={!data?.available}
              onClick={handleDownload}
            >
              {t('apiDocs.downloadProto')}
            </Button>
          </Space>
        }
      >
        <Typography.Paragraph>{t('apiDocs.description')}</Typography.Paragraph>
        <Typography.Paragraph type="secondary">{t('apiDocs.note')}</Typography.Paragraph>

        {data && !data.available && (
          <Alert
            type="warning"
            showIcon
            message={t('apiDocs.notAvailable')}
            description={data.hint || ''}
            style={{ marginBottom: 16 }}
          />
        )}

        {data?.available && (
          <Card type="inner" title={t('apiDocs.fileList')} style={{ marginBottom: 16 }}>
            <Table<ProtoFile>
              size="small"
              rowKey="path"
              pagination={false}
              dataSource={data.list}
              columns={[
                { title: t('apiDocs.pathHeader'), dataIndex: 'path', key: 'path' },
                {
                  title: t('apiDocs.sizeHeader'),
                  dataIndex: 'size',
                  key: 'size',
                  width: 140,
                  align: 'right'
                }
              ]}
            />
          </Card>
        )}

        <Card type="inner" title={t('apiDocs.httpRoutes')}>
          <Table
            size="small"
            rowKey={(r) => `${r.method} ${r.path}`}
            pagination={false}
            dataSource={HTTP_ROUTES}
            columns={[
              {
                title: 'Method',
                dataIndex: 'method',
                key: 'method',
                width: 90,
                render: (v: string) => (
                  <Tag color={v === 'GET' ? 'blue' : v === 'POST' ? 'green' : v === 'DELETE' ? 'red' : 'orange'}>
                    {v}
                  </Tag>
                )
              },
              { title: 'Path', dataIndex: 'path', key: 'path' },
              { title: 'Description', dataIndex: 'desc', key: 'desc' }
            ]}
          />
        </Card>
      </Card>
    </div>
  )
}

export default ApiDocsPage
