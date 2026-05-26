/**
 * CallbackPayloadHelp.tsx —— Callback 配置参考的折叠展示组件（M11+）。
 *
 * 两个独立 Panel：
 *   - CallbackHttpPayloadPanel : HTTP POST 终态投递 JSON 示例（biz.CallbackPayload 镜像）
 *   - CallbackMySQLFieldsPanel : MySQL SQL 模板可引用的 ${path} 字段语义说明
 *
 * 两者均作为可折叠面板出现在「新建/编辑 Callback」与「任务 Callback 字段」中，
 * 默认折叠，让初次使用者按需查看参考、不打扰已熟悉用户。
 *
 * 注：示例 JSON 与后端 biz.CallbackPayload 结构保持同步。
 *
 * 重要约束（与 server / agent 实现一致）：
 *   metadata 仅由「用户创建任务时填写」与「agent 通过 task_metadata_path_template
 *   读取本地文件浅合并」两个来源贡献；前端展示、Callback 投递、Server 处理、
 *   Agent 上报等任何环节，都不会向 metadata 内塞入系统字段。
 *   系统侧上下文（run_id / node_id / namespace_id / group_id 等）均以顶层字段呈现。
 */

import React from 'react'
import { Collapse, Table, Typography } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useTranslation } from 'react-i18next'

const { Paragraph, Text } = Typography

/**
 * CALLBACK_PAYLOAD_EXAMPLE —— biz.CallbackPayload 的 JSON 示例（终态 succeeded）。
 * 与 server 实际投递结构镜像；任何后端字段调整都应同步这里。
 *
 * metadata 内的字段全部为「用户自定义示例」，不应包含系统注入字段。
 */
export const CALLBACK_PAYLOAD_EXAMPLE = {
  task_id: 't-20251015-abc123',
  state: 'succeeded',
  exit_code: 0,
  started_at: '2025-10-15T08:00:00Z',
  finished_at: '2025-10-15T08:00:42Z',
  duration_ms: 42000,
  attempts: 1,
  run_id: 1024,
  node_id: 'node-001',
  namespace_id: 1,
  group_id: 0,
  metadata: {
    '{custom-field}': '{custom-value}'
  }
}

interface FieldRow {
  key: string
  placeholder: string
  desc: string
}

/**
 * CallbackHttpPayloadPanel —— HTTP 模式下的 Payload 示例折叠面板。
 *
 * 用户参考用：默认折叠，展开后展示完整 JSON 示例 + 重试机制说明。
 */
export const CallbackHttpPayloadPanel: React.FC = () => {
  const { t } = useTranslation()
  return (
    <Collapse
      ghost
      size="small"
      style={{ marginTop: 8 }}
      items={[
        {
          key: 'http-payload',
          label: <Text strong>{t('callbackHook.payloadExampleTitle')}</Text>,
          children: (
            <>
              <Paragraph type="secondary" style={{ marginBottom: 8 }}>
                {t('callbackHook.payloadExampleHint')}
              </Paragraph>
              <pre
                style={{
                  background: '#fafafa',
                  padding: 12,
                  borderRadius: 4,
                  fontSize: 12,
                  maxHeight: 320,
                  overflow: 'auto',
                  margin: 0
                }}
              >
                {JSON.stringify(CALLBACK_PAYLOAD_EXAMPLE, null, 2)}
              </pre>
            </>
          )
        }
      ]}
    />
  )
}

/**
 * CallbackMySQLFieldsPanel —— MySQL 模式下的字段说明折叠面板。
 *
 * 列出 SQL 模板 ${path} 占位可引用的 biz.CallbackPayload 字段，供编辑时参考。
 * 系统字段全部位于顶层；metadata 下仅暴露用户自定义占位语法（`metadata.<custom>`）。
 */
export const CallbackMySQLFieldsPanel: React.FC = () => {
  const { t } = useTranslation()

  // 字段表（覆盖最常用 path；${*} 单独说明）
  const rows: FieldRow[] = [
    { key: 'task_id', placeholder: '${task_id}', desc: t('callbackHook.fieldDesc.task_id') },
    { key: 'state', placeholder: '${state}', desc: t('callbackHook.fieldDesc.state') },
    { key: 'exit_code', placeholder: '${exit_code}', desc: t('callbackHook.fieldDesc.exit_code') },
    { key: 'started_at', placeholder: '${started_at}', desc: t('callbackHook.fieldDesc.started_at') },
    { key: 'finished_at', placeholder: '${finished_at}', desc: t('callbackHook.fieldDesc.finished_at') },
    { key: 'duration_ms', placeholder: '${duration_ms}', desc: t('callbackHook.fieldDesc.duration_ms') },
    { key: 'attempts', placeholder: '${attempts}', desc: t('callbackHook.fieldDesc.attempts') },
    { key: 'run_id', placeholder: '${run_id}', desc: t('callbackHook.fieldDesc.run_id') },
    { key: 'node_id', placeholder: '${node_id}', desc: t('callbackHook.fieldDesc.node_id') },
    { key: 'namespace_id', placeholder: '${namespace_id}', desc: t('callbackHook.fieldDesc.namespace_id') },
    { key: 'group_id', placeholder: '${group_id}', desc: t('callbackHook.fieldDesc.group_id') },
    {
      key: 'metadata.<custom>',
      placeholder: '${metadata.<your_field>}',
      desc: t('callbackHook.fieldDesc.metadata_custom')
    },
    { key: 'whole', placeholder: '${*}', desc: t('callbackHook.fieldDesc.whole') }
  ]

  const columns: ColumnsType<FieldRow> = [
    {
      title: t('callbackHook.fieldCol.placeholder'),
      dataIndex: 'placeholder',
      width: 240,
      render: (v: string) => <code style={{ fontSize: 12 }}>{v}</code>
    },
    {
      title: t('callbackHook.fieldCol.desc'),
      dataIndex: 'desc'
    }
  ]

  return (
    <Collapse
      ghost
      size="small"
      style={{ marginTop: 8 }}
      items={[
        {
          key: 'mysql-fields',
          label: <Text strong>{t('callbackHook.mysqlFieldsTitle')}</Text>,
          children: (
            <>
              <Paragraph type="secondary" style={{ marginBottom: 8 }}>
                {t('callbackHook.mysqlFieldsHint')}
              </Paragraph>
              <Table<FieldRow>
                size="small"
                rowKey="key"
                pagination={false}
                columns={columns}
                dataSource={rows}
              />
            </>
          )
        }
      ]}
    />
  )
}
