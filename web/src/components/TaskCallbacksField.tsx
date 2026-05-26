/**
 * TaskCallbacksField.tsx —— 任务创建表单中的"回调方式"多条编辑控件（M11）。
 *
 * 与 antd Form 集成：作为受控组件挂在 Form.Item name="callbacks" 上，
 * value/onChange 即 CallbackConfigInput[]。
 *
 * 每条 callback 支持两种模式：
 *   - 引用已有 hook（默认）：远端搜索下拉，列出 callbackHookApi.list 的结果；
 *   - 临时新建：折叠展开 mysql 或 http 配置字段，server 端按 hash 去重。
 *
 * 设计取舍：
 *   - 不在此处做 SQL 预览 / 试连（这两件事在"回调方式"管理页内做更直观）；
 *     若用户需要复杂 MySQL 模板编辑，建议先去管理页建好 hook 再回任务表单引用。
 */

import React, { useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Input,
  InputNumber,
  Radio,
  Select,
  Space,
  Typography
} from 'antd'
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { callbackHookApi } from '../api/callbackHook'
import type { CallbackConfigInput, CallbackHook } from '../api/types'
import {
  CallbackHttpPayloadPanel,
  CallbackMySQLFieldsPanel
} from './CallbackPayloadHelp'

type Mode = 'reuse' | 'new'

interface ItemUIState {
  mode: Mode
}

interface Props {
  value?: CallbackConfigInput[]
  onChange?: (v: CallbackConfigInput[]) => void
}

const { Text } = Typography

/**
 * 单条 callback 编辑器（受控）。
 * 默认 mode=reuse，切到 new 时清空 id，保留 name/type/config。
 */
const CallbackItemEditor: React.FC<{
  value: CallbackConfigInput
  mode: Mode
  onChange: (v: CallbackConfigInput) => void
  onModeChange: (m: Mode) => void
  onRemove: () => void
  // 用于"引用已有"模式的远端搜索结果与回填
  hooks: CallbackHook[]
  hooksLoading: boolean
  onSearchHooks: (kw: string) => void
}> = ({
  value,
  mode,
  onChange,
  onModeChange,
  onRemove,
  hooks,
  hooksLoading,
  onSearchHooks
}) => {
  const { t } = useTranslation()

  // 设置某个字段（保留其它）
  const patch = (p: Partial<CallbackConfigInput>) =>
    onChange({ ...value, ...p })

  const patchMySQL = (
    p: Partial<NonNullable<CallbackConfigInput['mysql']>>
  ) => onChange({ ...value, mysql: { ...(value.mysql || {}), ...p } })

  const patchHTTP = (
    p: Partial<NonNullable<CallbackConfigInput['http']>>
  ) => onChange({ ...value, http: { ...(value.http || {}), ...p } })

  const type = value.callback_type || 'mysql'

  return (
    <Card
      size="small"
      style={{ marginBottom: 8 }}
      bodyStyle={{ padding: 12 }}
      title={
        <Space>
          <Radio.Group
            size="small"
            value={mode}
            onChange={(e) => onModeChange(e.target.value as Mode)}
          >
            <Radio.Button value="reuse">
              {t('taskCallback.modeReuse')}
            </Radio.Button>
            <Radio.Button value="new">{t('taskCallback.modeNew')}</Radio.Button>
          </Radio.Group>
        </Space>
      }
      extra={
        <Button
          size="small"
          danger
          type="text"
          icon={<DeleteOutlined />}
          onClick={onRemove}
        >
          {t('taskCallback.remove')}
        </Button>
      }
    >
      {mode === 'reuse' ? (
        <>
          <Select
            showSearch
            allowClear
            placeholder={t('taskCallback.searchHook')}
            value={value.id || undefined}
            loading={hooksLoading}
            filterOption={false}
            onSearch={(kw) => onSearchHooks(kw)}
            onFocus={() => onSearchHooks('')}
            onChange={(v) => {
              // 选中时把 type 同步带上，便于提交时校验 + UI 提示
              const sel = hooks.find((h) => String(h.id) === v)
              patch({
                id: v || undefined,
                callback_type: sel?.type,
                name: sel?.name
              })
            }}
            style={{ width: '100%' }}
            options={hooks.map((h) => ({
              value: String(h.id),
              label: `#${h.id} ${h.name} [${h.type.toUpperCase()}]`
            }))}
          />
          {value.id && (
            <Text type="secondary" style={{ fontSize: 12, marginTop: 6, display: 'block' }}>
              {t('taskCallback.reuseHint')}
            </Text>
          )}

          {/* 复用模式下也支持 per-task 覆盖重试策略；0 表示沿用 hook 自带值 / 全局默认 */}
          <Space size={8} style={{ display: 'flex', marginTop: 8 }}>
            <div style={{ flex: 1 }}>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {t('taskCallback.maxRetryNum')}
              </Text>
              <InputNumber
                min={0}
                max={10}
                value={value.max_retry_num ?? 0}
                placeholder="0"
                onChange={(v) =>
                  patch({ max_retry_num: Number(v) || 0 })
                }
                style={{ width: '100%' }}
              />
            </div>
            <div style={{ flex: 1 }}>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {t('taskCallback.retryIntervalMs')}
              </Text>
              <InputNumber
                min={0}
                max={60000}
                step={500}
                value={value.retry_interval_millisecond ?? 0}
                placeholder="0"
                addonAfter="ms"
                onChange={(v) =>
                  patch({ retry_interval_millisecond: Number(v) || 0 })
                }
                style={{ width: '100%' }}
              />
            </div>
          </Space>
          <Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
            {t('taskCallback.retryHintReuse')}
          </Text>
        </>
      ) : (
        <>
          <Alert
            type="info"
            showIcon
            style={{ marginBottom: 8 }}
            message={t('taskCallback.newHint')}
          />
          <Space size={8} style={{ display: 'flex', marginBottom: 8 }}>
            <Input
              placeholder={t('taskCallback.newName')}
              value={value.name || ''}
              maxLength={128}
              onChange={(e) => patch({ name: e.target.value })}
              style={{ flex: 1 }}
            />
            <Select<'mysql' | 'http'>
              value={type as 'mysql' | 'http'}
              onChange={(v) => patch({ callback_type: v })}
              options={[
                { value: 'mysql', label: 'MySQL' },
                { value: 'http', label: 'HTTP POST' }
              ]}
              style={{ width: 140 }}
            />
          </Space>

          {type === 'mysql' ? (
            <>
              <Space size={8} style={{ display: 'flex', marginBottom: 8 }}>
                <Input
                  placeholder="host"
                  value={value.mysql?.host || ''}
                  onChange={(e) => patchMySQL({ host: e.target.value })}
                  style={{ flex: 1 }}
                />
                <Input
                  placeholder="port"
                  value={value.mysql?.port || ''}
                  onChange={(e) =>
                    patchMySQL({ port: Number(e.target.value) || 0 })
                  }
                  style={{ width: 100 }}
                />
              </Space>
              <Space size={8} style={{ display: 'flex', marginBottom: 8 }}>
                <Input
                  placeholder="username"
                  value={value.mysql?.username || ''}
                  onChange={(e) => patchMySQL({ username: e.target.value })}
                  style={{ flex: 1 }}
                />
                <Input.Password
                  placeholder="password"
                  value={value.mysql?.password || ''}
                  onChange={(e) => patchMySQL({ password: e.target.value })}
                  style={{ flex: 1 }}
                />
                <Input
                  placeholder="database"
                  value={value.mysql?.database || ''}
                  onChange={(e) => patchMySQL({ database: e.target.value })}
                  style={{ flex: 1 }}
                />
              </Space>
              <Input.TextArea
                rows={4}
                placeholder={
                  'INSERT INTO task_cb (task_id, state, raw) VALUES (${task_id}, ${state}, ${*})'
                }
                value={value.mysql?.sql_template || ''}
                onChange={(e) => patchMySQL({ sql_template: e.target.value })}
              />
              <CallbackMySQLFieldsPanel />
            </>
          ) : (
            <>
              <Input
                placeholder="https://example.com/secr/callback"
                value={value.http?.callback_url || ''}
                onChange={(e) => patchHTTP({ callback_url: e.target.value })}
                style={{ marginBottom: 8 }}
              />
              <Space size={8} style={{ display: 'flex' }}>
                <Select<'' | 'bearer' | 'basic'>
                  value={value.http?.callback_auth || ''}
                  onChange={(v) => patchHTTP({ callback_auth: v })}
                  options={[
                    { value: '', label: 'none' },
                    { value: 'bearer', label: 'Bearer' },
                    { value: 'basic', label: 'Basic' }
                  ]}
                  style={{ width: 140 }}
                />
                {value.http?.callback_auth && (
                  <Input.Password
                    placeholder="credential"
                    value={value.http?.callback_cred || ''}
                    onChange={(e) =>
                      patchHTTP({ callback_cred: e.target.value })
                    }
                    style={{ flex: 1 }}
                  />
                )}
              </Space>
              <CallbackHttpPayloadPanel />
            </>
          )}

          {/* —— per-callback 重试策略覆盖（0/留空 = 走全局默认 2/5000ms） —— */}
          <Space size={8} style={{ display: 'flex', marginTop: 8 }}>
            <div style={{ flex: 1 }}>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {t('taskCallback.maxRetryNum')}
              </Text>
              <InputNumber
                min={0}
                max={10}
                value={value.max_retry_num ?? 0}
                placeholder="0"
                onChange={(v) =>
                  patch({ max_retry_num: Number(v) || 0 })
                }
                style={{ width: '100%' }}
              />
            </div>
            <div style={{ flex: 1 }}>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {t('taskCallback.retryIntervalMs')}
              </Text>
              <InputNumber
                min={0}
                max={60000}
                step={500}
                value={value.retry_interval_millisecond ?? 0}
                placeholder="0"
                addonAfter="ms"
                onChange={(v) =>
                  patch({ retry_interval_millisecond: Number(v) || 0 })
                }
                style={{ width: '100%' }}
              />
            </div>
          </Space>
          <Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
            {t('taskCallback.retryHint')}
          </Text>
        </>
      )}
    </Card>
  )
}

const TaskCallbacksField: React.FC<Props> = ({ value, onChange }) => {
  const { t } = useTranslation()
  const items = useMemo(() => value || [], [value])
  // 每条 item 的 UI mode 状态（受控 value 不存 UI mode；这里按 index 维护）
  const [modes, setModes] = useState<ItemUIState[]>([])
  const [hooks, setHooks] = useState<CallbackHook[]>([])
  const [hooksLoading, setHooksLoading] = useState(false)

  // 保持 modes 长度与 items 一致（增删时同步）
  useEffect(() => {
    setModes((prev) => {
      if (prev.length === items.length) return prev
      const next = [...prev]
      while (next.length < items.length) {
        const it = items[next.length]
        next.push({ mode: it?.id ? 'reuse' : 'new' })
      }
      while (next.length > items.length) next.pop()
      return next
    })
  }, [items])

  // 远端搜索 hooks（防抖由 antd Select 内部 debounce 即可，这里简单实现）
  const searchHooks = async (kw: string) => {
    setHooksLoading(true)
    try {
      const resp = await callbackHookApi.list({
        keyword: kw || undefined,
        page: 1,
        size: 30
      })
      setHooks(resp.list || [])
    } finally {
      setHooksLoading(false)
    }
  }

  const setItem = (i: number, v: CallbackConfigInput) => {
    const next = [...items]
    next[i] = v
    onChange?.(next)
  }

  const setMode = (i: number, m: Mode) => {
    setModes((prev) => {
      const next = [...prev]
      next[i] = { mode: m }
      return next
    })
    // 切到 reuse 时清空临时新建的 oneof / name；切到 new 时清空 id。
    // retry 策略字段（max_retry_num / retry_interval_millisecond）在两种模式下都允许
    // 覆盖，故跨模式保留，不在切换时清零。
    const v = items[i] || {}
    if (m === 'reuse') {
      setItem(i, {
        id: v.id,
        callback_type: v.callback_type,
        max_retry_num: v.max_retry_num,
        retry_interval_millisecond: v.retry_interval_millisecond
      })
    } else {
      setItem(i, {
        callback_type: v.callback_type || 'mysql',
        name: v.name,
        mysql: v.mysql,
        http: v.http,
        max_retry_num: v.max_retry_num,
        retry_interval_millisecond: v.retry_interval_millisecond
      })
    }
  }

  const addItem = () => {
    const next = [...items, { callback_type: 'mysql' as const }]
    onChange?.(next)
  }

  const removeItem = (i: number) => {
    const next = items.filter((_, idx) => idx !== i)
    onChange?.(next)
  }

  return (
    <div>
      {items.length === 0 ? (
        <Text type="secondary" style={{ fontSize: 12 }}>
          {t('taskCallback.empty')}
        </Text>
      ) : (
        items.map((it, i) => (
          <CallbackItemEditor
            key={i}
            value={it}
            mode={modes[i]?.mode || (it.id ? 'reuse' : 'new')}
            onChange={(v) => setItem(i, v)}
            onModeChange={(m) => setMode(i, m)}
            onRemove={() => removeItem(i)}
            hooks={hooks}
            hooksLoading={hooksLoading}
            onSearchHooks={(kw) => void searchHooks(kw)}
          />
        ))
      )}
      <Button
        type="dashed"
        icon={<PlusOutlined />}
        onClick={addItem}
        style={{ marginTop: 4, width: '100%' }}
      >
        {t('taskCallback.add')}
      </Button>
    </div>
  )
}

export default TaskCallbacksField
