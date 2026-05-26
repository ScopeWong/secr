export type NodeStatus = 0 | 1 | 2 | 3

/**
 * NodeTopProcess —— 与 server `agent.proto::TopProcess` / `node.proto::NodeTopProcess`
 * 字段一一对应（snake_case，server 侧使用 protojson UseProtoNames）。
 */
export interface NodeTopProcess {
  pid: number
  cmd: string
  cpu: number
  user?: string
  mem_pct?: number
  time_sec?: number
  state?: string
  virt_kb?: number
  res_kb?: number
  shr_kb?: number
  command?: string
}

/** NodeTopProcessesGroup —— 同 HeartbeatReq.cpu.top_processes。 */
export interface NodeTopProcessesGroup {
  /** 上报阈值（单核 cpu% ≥ 该值的进程才会进入 process_list；默认 10） */
  top_used_min_pct: number
  process_list: NodeTopProcess[]
}

/** NodeCPUInfo —— 同 HeartbeatReq.cpu。 */
export interface NodeCPUInfo {
  total: number
  used_pct: number
  idle_pct: number
  system_pct: number
  io_wait_pct: number
  agent_pct: number
  top_processes?: NodeTopProcessesGroup
}

/** NodeMemInfo —— 同 HeartbeatReq.mem，total/used 单位为 GB（服务端 /1024^3）。 */
export interface NodeMemInfo {
  total: number
  used: number
  used_pct: number
}

/** NodeDiskInfo —— 同 HeartbeatReq.disk，total/used/avail 单位为 GB。 */
export interface NodeDiskInfo {
  total: number
  used: number
  avail: number
  used_pct: number
}

/** NodeRunningTask —— 同 HeartbeatReq.running 元素。 */
export interface NodeRunningTask {
  task_id: string
  name?: string
  pid?: number
  run_id?: number
  /** unix 秒 */
  started_at?: number
}

/**
 * NodeItem —— 节点列表 / 详情统一对外结构（server `openapipb.Node`）。
 *
 * 资源 / 运行情况严格按 `server/api/agent/v1/agent.proto::HeartbeatReq` 嵌套结构组织：
 *   - cpu  :NodeCPUInfo            （cpu 总核数、各占用率、top 进程）
 *   - mem  :NodeMemInfo            （内存 GB / 占用率）
 *   - disk :NodeDiskInfo           （磁盘 GB / avail / 占用率）
 *   - running_tasks :number        （运行中任务计数）
 *   - running :NodeRunningTask[]   （运行中任务清单，来自 server 内存）
 *   - ws_addr :string              （HeartbeatReq.ws_addr 同义）
 *
 * 旧扁平字段（cpu_total / cpu_used / cpu_used_pct / cpu_idle_pct / cpu_system_pct /
 * cpu_io_wait_pct / cpu_agent_pct / top_processes / mem_total / mem_used /
 * disk_total / disk_used）已下线。
 */
export interface NodeItem {
  id: number
  node_id: string
  ip: string
  hostname: string
  status: NodeStatus
  disable_reason?: string
  last_heartbeat_at?: string
  created_at?: string
  updated_at?: string
  ws_enabled: boolean
  ws_allow_exec: boolean
  ws_addr?: string
  ws_token?: string
  /** 派生字段：心跳是否在阈值内（节点 agent 进程是否在线） */
  online?: boolean
  /** 派生字段：是否被运维主动禁用（与 online 维度独立） */
  disabled?: boolean
  /** labels JSON 字符串（{"region":"...","role":"..."}） */
  labels?: string

  // ============= HeartbeatReq 同构资源/运行情况 =============
  cpu?: NodeCPUInfo
  mem?: NodeMemInfo
  disk?: NodeDiskInfo
  running_tasks?: number
  running?: NodeRunningTask[]
}

export interface ListResp<T> {
  list: T[]
  total: number
}

// 任务（M3）
export type TaskState =
  | 'draft'
  | 'pending'
  | 'scheduled'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'canceled'
  | 'timeout'

export interface TaskItem {
  id: number
  task_id: string
  namespace_id?: number
  group_id?: number
  group_name?: string // M6：列表中由后端联表注入；为空表示未绑定任务组
  name: string
  cmd: string
  cpu_limit?: number
  mem_limit_mb?: number
  timeout_sec?: number
  target_mode: 'auto' | 'manual'
  target_node_id?: string
  state: TaskState
  exit_code?: number
  scheduled_node_id?: string
  callback_url?: string
  callback_auth?: '' | 'bearer' | 'basic'
  metadata?: string // M6：任务 metadata（JSON 字符串原文）
  created_at?: string
  started_at?: string
  finished_at?: string
}

export interface TaskRunItem {
  id: number
  task_id: string
  node_id: string
  namespace_id?: number
  group_id?: number
  source?: 'task' | 'group'
  state: TaskState
  exit_code?: number
  started_at?: string
  finished_at?: string
  stdout_url?: string
  stderr_url?: string
}

/**
 * CallbackMySQLConfig —— proto secr.openapi.v1.CallbackMySQL 镜像。
 * MySQL 回调结构化配置；server 端会拼为 driver DSN 执行。
 */
export interface CallbackMySQLConfig {
  host?: string
  port?: number
  username?: string
  password?: string
  database?: string
  sql_template?: string
}

/**
 * CallbackHttpPostConfig —— proto secr.openapi.v1.CallbackHttpPost 镜像。
 * HTTP POST 回调结构化配置。
 */
export interface CallbackHttpPostConfig {
  callback_url?: string
  callback_auth?: '' | 'bearer' | 'basic'
  callback_cred?: string
}

/**
 * CallbackHook —— proto secr.openapi.v1.CallbackHook 镜像。
 * 列表 / 详情对外结构；config_json 由 server 落库的 pretty JSON，前端按 type
 * 自行 parse 渲染为 CallbackMySQLConfig / CallbackHttpPostConfig。
 */
export interface CallbackHook {
  id: number
  name: string
  type: 'mysql' | 'http'
  config_json: string
  hash: string
  created_at?: string
  updated_at?: string
  // server protojson 同步反序列化的 oneof（前端可直接读，无需再 parse config_json）
  mysql?: CallbackMySQLConfig
  http?: CallbackHttpPostConfig
  /**
   * 重试策略（per-hook 覆盖；0 / 空 表示回退到全局 GlobalConfig.default_callback_*
   * 兜底默认 2 次 / 5000ms）。
   * 严格不参与 hash 计算（执行策略字段，与身份字段隔离）。
   */
  max_retry_num?: number
  retry_interval_millisecond?: number
}

export interface CallbackHookList {
  list: CallbackHook[]
  total: number
}

export interface PageReq {
  page: number
  size: number
}

export interface ListCallbackHooksParams {
  type?: 'mysql' | 'http' | ''
  keyword?: string
  page?: number
  size?: number
}

/**
 * CreateCallbackHookReq —— proto secr.openapi.v1.CreateCallbackHookReq 镜像。
 * 按 type 二选一填 mysql / http；server 端 hash 一致时直接返回既有 hook（去重）。
 *
 * max_retry_num / retry_interval_millisecond 为执行策略字段，不参与 hash；
 * 0 / 未填 表示回退全局默认（GlobalConfig.default_callback_*，兜底 2/5000ms）。
 */
export interface CreateCallbackHookReq {
  name: string
  type: 'mysql' | 'http'
  mysql?: CallbackMySQLConfig
  http?: CallbackHttpPostConfig
  max_retry_num?: number
  retry_interval_millisecond?: number
}

/**
 * UpdateCallbackHookReq —— proto secr.openapi.v1.UpdateCallbackHookReq 镜像。
 * 全量替换 config；id 在 URL 中也会传，body 内 id 仅为兼容，前端可省略。
 *
 * max_retry_num / retry_interval_millisecond：>0 才覆盖；0 表示沿用既有值
 * （配合"只改 name"场景）。
 */
export interface UpdateCallbackHookReq {
  id?: number
  name: string
  type: 'mysql' | 'http'
  mysql?: CallbackMySQLConfig
  http?: CallbackHttpPostConfig
  max_retry_num?: number
  retry_interval_millisecond?: number
}

/**
 * MySQLSQLPreview —— SQL 模板渲染预览。
 *
 * - sql_with_placeholders: 真实下发到 driver 的语句（${...} → ?）；
 * - args:                 顺序对应 sql_with_placeholders 中 ? 的位置；
 * - preview:              "人眼可读"模拟渲染，仅作 UI 展示，不参与执行；
 * - missing:              未命中的占位路径（${path} 保留为字面量）。
 */
export interface MySQLSQLPreview {
  sql_with_placeholders: string
  args: unknown[]
  preview: string
  missing?: string[]
}

/**
 * CallbackConfigInput —— 任务创建时携带的"一条回调引用"。
 *
 * 两种使用模式（互斥）：
 *   1) 复用既有 hook：仅填 id（其它字段忽略）；
 *   2) 临时新建：id 为空 / 0，必填 callback_type + name + 对应 oneof 配置。
 *      server 端按 hash 去重，命中即复用，不命中则新写入。
 *
 * 字段命名与 proto secr.openapi.v1.CallbackConfig 完全对齐（snake_case）。
 */
export interface CallbackConfigInput {
  // 既有 hook id（string 以兼容 antd Select；后端 parseInt64）
  id?: string
  // 临时新建时的 hook 名称
  name?: string
  // "mysql" | "http"
  callback_type?: 'mysql' | 'http' | ''
  // 重试策略：0 走 server 默认值
  max_retry_num?: number
  retry_interval_millisecond?: number
  // oneof
  mysql?: CallbackMySQLConfig
  http?: CallbackHttpPostConfig
}

/**
 * CreateTaskReq —— M11 新版任务创建请求体。
 *
 * 旧字段（callback_url/callback_auth/callback_cred/callback_mode/callback_mysql_dsn/
 * callback_mysql_sql）已移除；统一改走 `callbacks: CallbackConfigInput[]`，
 * 支持多条回调（一对多）并复用平台 hook。
 */
export interface CreateTaskReq {
  name: string
  cmd: string
  cpu_limit?: number
  mem_limit_mb?: number
  timeout_sec?: number
  target_mode: 'auto' | 'manual'
  target_node_id?: string
  namespace_id?: number
  group_id?: number
  draft?: boolean
  // M11：回调方式列表（复用已有 hook + 临时新建 混合）
  callbacks?: CallbackConfigInput[]
  // M6: 任务 metadata（JSON 字符串）
  metadata?: string
}

// ============ M4 新增 ============

export interface GlobalConfig {
  report_interval: number
  node_disable_after_seconds: number
  /**
   * 资源阈值模式："max"=按最高占用，"min"=按最低剩余。
   * 后端持久化字段；空兼容旧数据，按数值反推（min_resource_remain_pct>0 视为 "min"）。
   */
  resource_threshold_type?: 'max' | 'min' | ''
  max_resource_pct: number
  min_resource_remain_pct: number
  /**
   * 心跳时间优先允许的评分相差百分比（0-20，0=禁用）。
   * 当评分差距 ≤ top × pct% 时，按 last_heartbeat_at 距当前时间更近者优先下发。
   */
  heartbeat_priority_pct: number
  max_ws_per_node: number
  log_dir: string
  env_check_cmds: string[]
  /** M6：任务 metadata 字节上限（0 表示使用默认 2048）。 */
  task_metadata_max_bytes?: number
  /**
   * 单任务 metadata 文件路径模板（agent 在任务终态上报前读取该文件并浅合并到原 metadata）。
   * 支持占位符 {namespace_id} / {task_id}。空值时 agent 走兜底常量
   * /data/secr/task/metadata/{namespace_id}/{task_id}/metadata.json。
   */
  task_metadata_path_template?: string
  // M9：对象存储（日志上传）
  oss_enabled?: boolean
  /** 对象存储类型：minio | s3 | cos */
  oss_provider?: 'minio' | 's3' | 'cos' | ''
  oss_endpoint?: string
  oss_region?: string
  oss_bucket?: string
  oss_access_key?: string
  oss_secret_key?: string
  oss_prefix?: string
  oss_use_ssl?: boolean
  // Agent WebSocket 服务监听设置（下发给 agent）
  /** Agent WebSocket 监听端口（0 表示沿用 agent.yaml 本地配置） */
  agent_ws_port?: number
  agent_ws_session_secret?: string
  agent_ws_use_ssl?: boolean
  /** 启用 wss 时的服务器证书（PEM） */
  agent_ws_cert_pem?: string
  /** 启用 wss 时的服务器私钥（PEM） */
  agent_ws_key_pem?: string
  /**
   * Callback 全局默认重试策略（per-hook 未配置时回退到此处）。
   * 默认 2 次 / 5000ms；范围 [0,10] / [0,60000]。
   */
  default_callback_max_retry_num?: number
  default_callback_retry_interval_ms?: number
  /**
   * M8.4：操作审计总开关（false 时 server 端 audit.Record 顶部短路返回）。
   * 默认 true；UI Server 配置 Tab 顶部展示。
   */
  audit_enabled?: boolean
  /**
   * M8.4：告警发送总开关（false 时 AlertUsecase.Trigger 顶部短路返回）。
   * 默认 true；UI Server 配置 Tab 顶部展示。
   */
  alert_enabled?: boolean
}

export interface AuditLog {
  id: number
  operator: string
  action: string
  target_type: string
  target_id: string
  detail: string
  created_at: string
}

export type AlertChannelType = 'smtp' | 'wecom'

/**
 * AlertSmtpConfig —— 与 server `openapipb.Smtp` 一一对应。
 * SMTP 渠道（type === 'smtp'）的全部字段。
 */
export interface AlertSmtpConfig {
  host?: string
  port?: number
  username?: string
  password?: string
  from?: string
  to?: string[]
  use_tls?: boolean
  use_ssl?: boolean
}

/**
 * AlertWecombotConfig —— 与 server `openapipb.Wecombot` 一一对应。
 * 注意 proto 字段名是 hook_url（与历史存储 webhook_url 不同），前端契约同 proto。
 */
export interface AlertWecombotConfig {
  hook_url?: string
}

/**
 * AlertConfig —— 与 server `openapipb.AlertConfig` 一一对应。
 *
 * proto3 oneof 在 protojson 序列化下表现为「同时只出现一个 key」的对象：
 *   - SMTP : { smtp: { host, port, ... } }
 *   - WeCom: { wecombot: { hook_url } }
 *
 * 前端按当前 type 二选一构造；未携带 config 字段表示「不更新 config」。
 */
export interface AlertConfig {
  smtp?: AlertSmtpConfig
  wecombot?: AlertWecombotConfig
}

/**
 * AlertChannel —— 与 server `openapipb.AlertChannel` 一一对应。
 *
 * 设计：渠道配置走嵌套 oneof（`config.smtp` / `config.wecombot`），
 * 不再使用历史的 `config: string`（JSON 文本）。
 */
export interface AlertChannel {
  id: number
  name: string
  type: AlertChannelType
  enabled: boolean
  created_at?: string
  updated_at?: string
  config?: AlertConfig
}

export interface AlertEvent {
  id: number
  event_type: string
  target_id: string
  severity: string
  title: string
  message: string
  channel_ids: string
  status: 'sent' | 'failed' | 'suppressed'
  created_at: string
}

export interface CallbackLog {
  id: number
  task_id: string
  url: string
  status: 'pending' | 'succeeded' | 'failed'
  attempts: number
  http_status: number
  resp_body: string
  error: string
  created_at: string
}

// 节点上报的运行中任务（来自 agent 心跳，server 内存缓存后透出）
export interface RunningTaskInfo {
  task_id: string
  name?: string
  pid?: number
  run_id?: number
  started_at?: number // unix 秒
}
