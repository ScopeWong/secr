import React, { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Divider,
  Form,
  Input,
  InputNumber,
  Radio,
  Space,
  Switch,
  Tabs,
  Typography,
  message
} from 'antd'
import { useTranslation } from 'react-i18next'
import { configApi } from '../api/config'
import type { GlobalConfig } from '../api/types'

type OSSProvider = 'minio' | 's3' | 'cos'

const DEFAULT_LOG_DIR = '/data/secr/logs/'

/** 资源阈值模式：max=按"最高占用"；remain=按"最低剩余"。后端两者互斥（同时非 0 视为冲突）。
 *  注：与后端持久化字段 `resource_threshold_type`（取值 "max" | "min"）做映射：
 *    前端 "max"   <-> 后端 "max"
 *    前端 "remain" <-> 后端 "min"
 */
type ResourceThresholdMode = 'max' | 'remain'

/** 前端模式 ↔ 后端 resource_threshold_type 映射 */
const modeToType = (m: ResourceThresholdMode): 'max' | 'min' =>
  m === 'remain' ? 'min' : 'max'
const typeToMode = (t?: string): ResourceThresholdMode =>
  t === 'min' ? 'remain' : 'max'

/** 默认值：选择"最高占用"时 80%；选择"最低剩余"时 25% */
const DEFAULT_MAX_RESOURCE_PCT = 80
const DEFAULT_MIN_RESOURCE_REMAIN_PCT = 25
/** 任务 metadata 默认 2048 字节 */
const DEFAULT_TASK_METADATA_MAX_BYTES = 2048
/** Callback 全局重试默认：2 次 / 5000ms（与后端 biz.DefaultCallback* 常量对齐） */
const DEFAULT_CALLBACK_MAX_RETRY_NUM = 2
const DEFAULT_CALLBACK_RETRY_INTERVAL_MS = 5000

interface FormValues {
  // —— 全局开关（M8.4）——
  /** 操作审计总开关（false 时 server 端 audit.Record 顶部短路） */
  audit_enabled: boolean
  /** 告警发送总开关（false 时 AlertUsecase.Trigger 顶部短路） */
  alert_enabled: boolean

  // —— Server 配置（调度/资源/任务元数据）——
  /** 阈值模式选择（仅前端用） */
  resource_threshold_mode: ResourceThresholdMode
  max_resource_pct: number
  min_resource_remain_pct: number
  heartbeat_priority_pct: number
  task_metadata_max_bytes: number
  /** 单任务 metadata 文件路径模板（agent 端读取后浅合并到原 metadata 上报）。 */
  task_metadata_path_template: string
  /** Callback 全局默认重试策略 */
  default_callback_max_retry_num: number
  default_callback_retry_interval_ms: number

  // —— Agent 配置（节点行为/采集/对象存储/WS）——
  report_interval: number
  node_disable_after_seconds: number
  log_dir: string
  env_check_cmds_text: string
  max_ws_per_node: number

  // 对象存储
  oss_enabled: boolean
  oss_provider: OSSProvider
  oss_endpoint: string
  oss_region: string
  oss_bucket: string
  oss_access_key: string
  oss_secret_key: string
  oss_prefix: string
  oss_use_ssl: boolean

  // Agent WS
  agent_ws_port: number
  agent_ws_session_secret: string
  agent_ws_use_ssl: boolean
  agent_ws_cert_pem: string
  agent_ws_key_pem: string
}

/**
 * ConfigPage 全局配置
 *
 * 分组策略：
 *  - "Server 配置" 页签：调度阈值、心跳调度倾斜、任务元数据上限等仅影响 server 端行为的项
 *  - "Agent 配置" 页签：会下发到 agent 或与节点直接相关的项（心跳间隔、离线判定、日志目录、
 *    环境检查命令、单节点最大 WS 会话数、对象存储启用/凭据/桶/前缀、Agent WS 监听设置）
 *
 * 表单仍然共用一个 Form 实例：两个页签下的字段都被收集进同一个 payload 提交，避免切换 tab 丢失输入。
 */
const ConfigPage: React.FC = () => {
  const { t } = useTranslation()
  const [form] = Form.useForm<FormValues>()
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)

  const load = async () => {
    setLoading(true)
    try {
      const data = await configApi.get()
      // 模式优先取后端持久化字段 resource_threshold_type；
      // 兼容旧数据：未返回该字段时用 min_resource_remain_pct 反推。
      const mode: ResourceThresholdMode = data.resource_threshold_type
        ? typeToMode(data.resource_threshold_type)
        : (data.min_resource_remain_pct ?? 0) > 0
          ? 'remain'
          : 'max'
      form.setFieldsValue({
        // M8.4 全局开关：后端默认 true，未返回时也按 true 兜底
        audit_enabled: data.audit_enabled ?? true,
        alert_enabled: data.alert_enabled ?? true,

        report_interval: data.report_interval,
        node_disable_after_seconds: data.node_disable_after_seconds,
        resource_threshold_mode: mode,
        // 仅展示当前模式对应字段的值；另一个字段保持 0 以满足后端互斥约束
        max_resource_pct:
          mode === 'max'
            ? data.max_resource_pct > 0
              ? data.max_resource_pct
              : DEFAULT_MAX_RESOURCE_PCT
            : 0,
        min_resource_remain_pct:
          mode === 'remain'
            ? data.min_resource_remain_pct > 0
              ? data.min_resource_remain_pct
              : DEFAULT_MIN_RESOURCE_REMAIN_PCT
            : 0,
        heartbeat_priority_pct: data.heartbeat_priority_pct ?? 0,
        // 默认值由 5 调整为 10：未配置或后端返回 0 时，UI 默认展示 10
        max_ws_per_node:
          data.max_ws_per_node && data.max_ws_per_node > 0
            ? data.max_ws_per_node
            : 10,
        // 日志目录默认 /data/secr/logs/（仅当后端未设置时回填）
        log_dir: data.log_dir || DEFAULT_LOG_DIR,
        env_check_cmds_text: (data.env_check_cmds || []).join('\n'),
        // 任务 metadata 默认 2048（后端 0 表示沿用默认 2048，但 UI 直接展示 2048 让用户感知）
        task_metadata_max_bytes:
          data.task_metadata_max_bytes && data.task_metadata_max_bytes > 0
            ? data.task_metadata_max_bytes
            : DEFAULT_TASK_METADATA_MAX_BYTES,
        task_metadata_path_template: data.task_metadata_path_template ?? '',
        // Callback 全局默认重试：DB 0 表示沿用 server 内置常量，UI 直接展示常量值让用户感知
        default_callback_max_retry_num:
          data.default_callback_max_retry_num && data.default_callback_max_retry_num > 0
            ? data.default_callback_max_retry_num
            : DEFAULT_CALLBACK_MAX_RETRY_NUM,
        default_callback_retry_interval_ms:
          data.default_callback_retry_interval_ms && data.default_callback_retry_interval_ms > 0
            ? data.default_callback_retry_interval_ms
            : DEFAULT_CALLBACK_RETRY_INTERVAL_MS,

        // 对象存储：默认关闭
        oss_enabled: data.oss_enabled ?? false,
        // provider 兜底 minio（兼容旧数据 oss_provider 为空的情况）
        oss_provider:
          (data.oss_provider as OSSProvider) ||
          ('minio' as OSSProvider),
        oss_endpoint: data.oss_endpoint ?? '',
        oss_region: data.oss_region ?? '',
        oss_bucket: data.oss_bucket ?? '',
        oss_access_key: data.oss_access_key ?? '',
        oss_secret_key: data.oss_secret_key ?? '',
        oss_prefix: data.oss_prefix ?? '',
        oss_use_ssl: data.oss_use_ssl ?? true,

        // Agent WS
        agent_ws_port: data.agent_ws_port ?? 18081,
        agent_ws_session_secret: data.agent_ws_session_secret ?? '',
        agent_ws_use_ssl: data.agent_ws_use_ssl ?? false,
        agent_ws_cert_pem: data.agent_ws_cert_pem ?? '',
        agent_ws_key_pem: data.agent_ws_key_pem ?? ''
      })
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load()
  }, [])

  const submit = async () => {
    // validateFields() 默认会校验所有字段，无论它们当前位于哪个 tab，
    // 因为我们把全部 Form.Item 都挂在同一个 Form 上。
    const v = await form.validateFields()
    const ossEnabled = !!v.oss_enabled
    const wssOn = !!v.agent_ws_use_ssl
    // 资源阈值二选一：未选中的字段强制下发 0，避免触发后端互斥校验
    const useMax = v.resource_threshold_mode === 'max'

    const payload: Partial<GlobalConfig> = {
      // M8.4 全局开关：始终下发以避免 omitempty 误清零
      audit_enabled: !!v.audit_enabled,
      alert_enabled: !!v.alert_enabled,

      report_interval: v.report_interval,
      node_disable_after_seconds: v.node_disable_after_seconds,
      // 显式下发后端持久化字段（与下面互斥的数值字段保持一致）
      resource_threshold_type: modeToType(v.resource_threshold_mode),
      max_resource_pct: useMax ? v.max_resource_pct ?? DEFAULT_MAX_RESOURCE_PCT : 0,
      min_resource_remain_pct: useMax
        ? 0
        : v.min_resource_remain_pct ?? DEFAULT_MIN_RESOURCE_REMAIN_PCT,
      heartbeat_priority_pct: v.heartbeat_priority_pct ?? 0,
      max_ws_per_node: v.max_ws_per_node ?? 10,
      log_dir: v.log_dir,
      env_check_cmds: (v.env_check_cmds_text || '')
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean),
      task_metadata_max_bytes:
        v.task_metadata_max_bytes ?? DEFAULT_TASK_METADATA_MAX_BYTES,
      task_metadata_path_template: (v.task_metadata_path_template ?? '').trim(),
      default_callback_max_retry_num:
        v.default_callback_max_retry_num ?? DEFAULT_CALLBACK_MAX_RETRY_NUM,
      default_callback_retry_interval_ms:
        v.default_callback_retry_interval_ms ?? DEFAULT_CALLBACK_RETRY_INTERVAL_MS,

      // 对象存储：未启用时下发空字段，避免残留旧凭据被无效引用
      oss_enabled: ossEnabled,
      oss_provider: ossEnabled ? v.oss_provider : '',
      oss_endpoint: ossEnabled ? v.oss_endpoint ?? '' : '',
      oss_region: ossEnabled ? v.oss_region ?? '' : '',
      oss_bucket: ossEnabled ? v.oss_bucket ?? '' : '',
      oss_access_key: ossEnabled ? v.oss_access_key ?? '' : '',
      oss_secret_key: ossEnabled ? v.oss_secret_key ?? '' : '',
      oss_prefix: ossEnabled ? v.oss_prefix ?? '' : '',
      oss_use_ssl: ossEnabled ? !!v.oss_use_ssl : false,

      // Agent WS：关闭 wss 时清空证书，避免下发到 agent 出现误用
      agent_ws_port: v.agent_ws_port ?? 0,
      agent_ws_session_secret: v.agent_ws_session_secret ?? '',
      agent_ws_use_ssl: wssOn,
      agent_ws_cert_pem: wssOn ? v.agent_ws_cert_pem ?? '' : '',
      agent_ws_key_pem: wssOn ? v.agent_ws_key_pem ?? '' : ''
    }
    setSaving(true)
    try {
      await configApi.update(payload)
      void message.success(t('common.success'))
      void load()
    } finally {
      setSaving(false)
    }
  }

  /** Server 配置页签：仅 server 侧调度/限额相关 */
  const serverPane = (
    <>
      {/* —— M8.4 全局开关：操作审计 / 告警发送 —— */}
      <Alert
        type="warning"
        showIcon
        message={t('config.globalSwitchHint')}
        style={{ marginBottom: 16 }}
      />
      <Space size={32} style={{ display: 'flex', marginBottom: 8 }}>
        <Form.Item
          label={t('config.auditEnabled')}
          name="audit_enabled"
          valuePropName="checked"
          extra={t('config.auditEnabledHint')}
        >
          <Switch />
        </Form.Item>
        <Form.Item
          label={t('config.alertEnabled')}
          name="alert_enabled"
          valuePropName="checked"
          extra={t('config.alertEnabledHint')}
        >
          <Switch />
        </Form.Item>
      </Space>
      <Divider />

      {/* 资源阈值二选一：max=最高占用，remain=最低剩余；后端要求两者互斥（同时非 0 视为冲突） */}
      <Form.Item
        label={t('config.resourceThresholdMode')}
        name="resource_threshold_mode"
        rules={[{ required: true }]}
      >
        <Radio.Group
          optionType="button"
          buttonStyle="solid"
          options={[
            { label: t('config.resourceModeMax'), value: 'max' },
            { label: t('config.resourceModeRemain'), value: 'remain' }
          ]}
          onChange={(e) => {
            // 切换模式时：清零未选中字段，并为新选中字段回填默认值（如果当前为 0/空）
            const mode = e.target.value as ResourceThresholdMode
            if (mode === 'max') {
              form.setFieldsValue({
                min_resource_remain_pct: 0,
                max_resource_pct:
                  form.getFieldValue('max_resource_pct') > 0
                    ? form.getFieldValue('max_resource_pct')
                    : DEFAULT_MAX_RESOURCE_PCT
              })
            } else {
              form.setFieldsValue({
                max_resource_pct: 0,
                min_resource_remain_pct:
                  form.getFieldValue('min_resource_remain_pct') > 0
                    ? form.getFieldValue('min_resource_remain_pct')
                    : DEFAULT_MIN_RESOURCE_REMAIN_PCT
              })
            }
          }}
        />
      </Form.Item>

      <Form.Item
        noStyle
        shouldUpdate={(prev, next) =>
          prev.resource_threshold_mode !== next.resource_threshold_mode
        }
      >
        {({ getFieldValue }) => {
          const mode: ResourceThresholdMode =
            (getFieldValue('resource_threshold_mode') as ResourceThresholdMode) ||
            'max'
          return mode === 'max' ? (
            <Form.Item
              label={t('config.maxResourcePct')}
              name="max_resource_pct"
              rules={[{ type: 'number', min: 0, max: 100 }]}
            >
              <InputNumber min={0} max={100} addonAfter="%" style={{ width: 200 }} />
            </Form.Item>
          ) : (
            <Form.Item
              label={t('config.minResourceRemain')}
              name="min_resource_remain_pct"
              rules={[{ type: 'number', min: 0, max: 100 }]}
            >
              <InputNumber min={0} max={100} addonAfter="%" style={{ width: 200 }} />
            </Form.Item>
          )
        }}
      </Form.Item>

      <Alert
        type="info"
        showIcon
        message={t('config.heartbeatPriorityHint')}
        style={{ marginBottom: 16 }}
      />
      <Form.Item
        label={t('config.heartbeatPriorityPct')}
        name="heartbeat_priority_pct"
        rules={[{ type: 'number', min: 0, max: 20, message: '0 - 20' }]}
      >
        <InputNumber min={0} max={20} addonAfter="%" style={{ width: 200 }} />
      </Form.Item>

      <Form.Item
        label={t('config.taskMetadataMax')}
        name="task_metadata_max_bytes"
        extra={t('config.taskMetadataMaxHint')}
        rules={[{ type: 'number', min: 0, max: 65535 }]}
      >
        <InputNumber
          min={0}
          max={65535}
          addonAfter="bytes"
          style={{ width: 200 }}
        />
      </Form.Item>

      <Form.Item
        label={t('config.taskMetadataPathTpl')}
        name="task_metadata_path_template"
        extra={t('config.taskMetadataPathTplHint')}
      >
        <Input
          placeholder="/data/secr/task/metadata/{namespace_id}/{task_id}/metadata.json"
          style={{ width: 600 }}
        />
      </Form.Item>

      {/* —— Callback 全局默认重试策略：per-hook 未配置时回退至此 —— */}
      <Divider orientation="left" plain>
        <Typography.Text strong>{t('config.callbackSection')}</Typography.Text>
      </Divider>
      <Alert
        type="info"
        showIcon
        message={t('config.callbackRetryHint')}
        style={{ marginBottom: 16 }}
      />
      <Space size={16} style={{ display: 'flex' }}>
        <Form.Item
          label={t('config.defaultCallbackMaxRetry')}
          name="default_callback_max_retry_num"
          rules={[{ type: 'number', min: 0, max: 10 }]}
        >
          <InputNumber min={0} max={10} style={{ width: 200 }} />
        </Form.Item>
        <Form.Item
          label={t('config.defaultCallbackRetryIntervalMs')}
          name="default_callback_retry_interval_ms"
          rules={[{ type: 'number', min: 0, max: 60000 }]}
        >
          <InputNumber
            min={0}
            max={60000}
            step={500}
            addonAfter="ms"
            style={{ width: 240 }}
          />
        </Form.Item>
      </Space>
    </>
  )

  /** OSS 字段块：根据 provider 渲染不同字段 */
  const renderOSSFields = (provider: OSSProvider) => {
    // 通用：bucket、ak/sk、prefix
    const common = (
      <>
        <Form.Item
          label={t('config.ossBucket')}
          name="oss_bucket"
          rules={[
            { required: true, message: t('config.ossBucketRequired') }
          ]}
        >
          <Input
            placeholder={
              provider === 'cos'
                ? 'examplebucket-1250000000'
                : 'secr-logs'
            }
            style={{ width: 320 }}
          />
        </Form.Item>
        <Form.Item
          label={t('config.ossAccessKey')}
          name="oss_access_key"
          rules={[
            { required: true, message: t('config.ossAccessKeyRequired') }
          ]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          label={t('config.ossSecretKey')}
          name="oss_secret_key"
          rules={[
            { required: true, message: t('config.ossSecretKeyRequired') }
          ]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          label={t('config.ossPrefix')}
          name="oss_prefix"
          extra={t('config.ossPrefixHint')}
        >
          <Input placeholder="run-logs/" />
        </Form.Item>
      </>
    )

    if (provider === 'minio') {
      // MinIO：endpoint（host:port）+ 是否 https
      return (
        <>
          <Form.Item
            label={t('config.ossEndpoint')}
            name="oss_endpoint"
            extra={t('config.ossEndpointHintMinio')}
            rules={[
              { required: true, message: t('config.ossEndpointRequired') }
            ]}
          >
            <Input placeholder="minio.local:9000" />
          </Form.Item>
          <Form.Item
            label={t('config.ossUseSSL')}
            name="oss_use_ssl"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          {common}
        </>
      )
    }
    if (provider === 's3') {
      // S3：region 必填；endpoint 可选（用于 S3-compatible 自建端点）
      return (
        <>
          <Form.Item
            label={t('config.ossRegion')}
            name="oss_region"
            rules={[
              { required: true, message: t('config.ossRegionRequired') }
            ]}
          >
            <Input placeholder="us-east-1" style={{ width: 240 }} />
          </Form.Item>
          <Form.Item
            label={t('config.ossEndpoint')}
            name="oss_endpoint"
            extra={t('config.ossEndpointHintS3')}
          >
            <Input placeholder="s3.amazonaws.com（可留空走 AWS 默认）" />
          </Form.Item>
          <Form.Item
            label={t('config.ossUseSSL')}
            name="oss_use_ssl"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          {common}
        </>
      )
    }
    // COS：region 必填；endpoint 通常根据 region 推导，允许显式指定
    return (
      <>
        <Form.Item
          label={t('config.ossRegion')}
          name="oss_region"
          rules={[
            { required: true, message: t('config.ossRegionRequired') }
          ]}
        >
          <Input placeholder="ap-guangzhou" style={{ width: 240 }} />
        </Form.Item>
        <Form.Item
          label={t('config.ossEndpoint')}
          name="oss_endpoint"
          extra={t('config.ossEndpointHintCos')}
        >
          <Input placeholder="cos.ap-guangzhou.myqcloud.com" />
        </Form.Item>
        <Form.Item
          label={t('config.ossUseSSL')}
          name="oss_use_ssl"
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
        {common}
      </>
    )
  }

  /** Agent 配置页签：心跳/离线/日志/环境检查/WS 上限/对象存储/Agent WS 监听 */
  const agentPane = (
    <>
      <Space size={16} style={{ display: 'flex' }}>
        <Form.Item
          label={t('config.reportInterval')}
          name="report_interval"
          rules={[{ required: true }]}
        >
          <InputNumber min={1} max={3600} />
        </Form.Item>
        <Form.Item
          label={t('config.disableAfter')}
          name="node_disable_after_seconds"
          rules={[{ required: true }]}
        >
          <InputNumber min={1} max={86400} />
        </Form.Item>
      </Space>

      <Form.Item label={t('config.logDir')} name="log_dir">
        <Input placeholder={DEFAULT_LOG_DIR} />
      </Form.Item>

      <Form.Item label={t('config.envCheckCmds')} name="env_check_cmds_text">
        <Input.TextArea
          rows={5}
          placeholder={'command -v python3\ncommand -v sh\nwhich docker'}
        />
      </Form.Item>

      <Alert
        type="info"
        showIcon
        message={t('config.maxWSPerNodeHint')}
        style={{ marginBottom: 16 }}
      />
      <Form.Item
        label={t('config.maxWSPerNode')}
        name="max_ws_per_node"
        rules={[{ required: true }]}
      >
        <InputNumber min={1} max={50} style={{ width: 200 }} />
      </Form.Item>

      {/* —— Agent WebSocket 监听设置 —— */}
      <Divider orientation="left" plain>
        <Typography.Text strong>{t('config.agentWSSection')}</Typography.Text>
      </Divider>
      <Alert
        type="info"
        showIcon
        message={t('config.agentWSHint')}
        style={{ marginBottom: 16 }}
      />
      <Space size={16} style={{ display: 'flex' }}>
        <Form.Item
          label={t('config.agentWSPort')}
          name="agent_ws_port"
          rules={[{ type: 'number', min: 0, max: 65535 }]}
        >
          <InputNumber min={0} max={65535} style={{ width: 160 }} />
        </Form.Item>
        <Form.Item
          label={t('config.agentWSUseSSL')}
          name="agent_ws_use_ssl"
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
      </Space>
      <Form.Item
        label={t('config.agentWSSessionSecret')}
        name="agent_ws_session_secret"
        extra={t('config.agentWSSessionSecretHint')}
      >
        <Input.Password autoComplete="new-password" />
      </Form.Item>
      {/* 启用 wss 时才展示证书/私钥并设置必填 */}
      <Form.Item
        noStyle
        shouldUpdate={(prev, next) =>
          prev.agent_ws_use_ssl !== next.agent_ws_use_ssl
        }
      >
        {({ getFieldValue }) =>
          getFieldValue('agent_ws_use_ssl') ? (
            <>
              <Form.Item
                label={t('config.agentWSCertPEM')}
                name="agent_ws_cert_pem"
                rules={[
                  {
                    required: true,
                    message: t('config.agentWSCertRequired')
                  }
                ]}
                extra={t('config.agentWSCertHint')}
              >
                <Input.TextArea
                  rows={6}
                  placeholder={'-----BEGIN CERTIFICATE-----\n...'}
                />
              </Form.Item>
              <Form.Item
                label={t('config.agentWSKeyPEM')}
                name="agent_ws_key_pem"
                rules={[
                  {
                    required: true,
                    message: t('config.agentWSKeyRequired')
                  }
                ]}
                extra={t('config.agentWSKeyHint')}
              >
                <Input.TextArea
                  rows={6}
                  placeholder={'-----BEGIN PRIVATE KEY-----\n...'}
                />
              </Form.Item>
            </>
          ) : null
        }
      </Form.Item>

      {/* —— 对象存储 —— */}
      <Divider orientation="left" plain>
        <Typography.Text strong>{t('config.ossSection')}</Typography.Text>
      </Divider>
      <Alert
        type="info"
        showIcon
        message={t('config.ossHint')}
        style={{ marginBottom: 16 }}
      />
      <Form.Item
        label={t('config.ossEnabled')}
        name="oss_enabled"
        valuePropName="checked"
        extra={t('config.ossEnabledHint')}
      >
        <Switch />
      </Form.Item>

      {/* 仅启用对象存储后才展示 provider 选择和具体配置 */}
      <Form.Item
        noStyle
        shouldUpdate={(prev, next) =>
          prev.oss_enabled !== next.oss_enabled ||
          prev.oss_provider !== next.oss_provider
        }
      >
        {({ getFieldValue }) => {
          if (!getFieldValue('oss_enabled')) {
            return null
          }
          const provider: OSSProvider =
            (getFieldValue('oss_provider') as OSSProvider) || 'minio'
          return (
            <>
              <Form.Item
                label={t('config.ossProvider')}
                name="oss_provider"
                rules={[{ required: true }]}
              >
                <Radio.Group
                  optionType="button"
                  buttonStyle="solid"
                  options={[
                    { label: 'MinIO', value: 'minio' },
                    { label: 'S3', value: 's3' },
                    { label: 'COS', value: 'cos' }
                  ]}
                />
              </Form.Item>
              {renderOSSFields(provider)}
            </>
          )
        }}
      </Form.Item>
    </>
  )

  return (
    <Card title={t('config.title')} loading={loading}>
      <Form<FormValues> form={form} layout="vertical" style={{ maxWidth: 720 }}>
        <Tabs
          defaultActiveKey="server"
          items={[
            {
              key: 'server',
              label: t('config.tabServer'),
              // forceRender 保证未激活的 tab 内字段也被挂载，避免提交时丢失
              forceRender: true,
              children: serverPane
            },
            {
              key: 'agent',
              label: t('config.tabAgent'),
              forceRender: true,
              children: agentPane
            }
          ]}
        />

        <Form.Item style={{ marginTop: 8 }}>
          <Button type="primary" loading={saving} onClick={() => void submit()}>
            {t('config.save')}
          </Button>
        </Form.Item>
      </Form>
    </Card>
  )
}

export default ConfigPage
