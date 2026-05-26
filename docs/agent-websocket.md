# Agent WebSocket 接入文档

## 概述

Agent 支持通过 WebSocket 接收服务端下发的指令，实现日志文件实时查看和命令交互执行。WebSocket 连接路径为：**Frontend ↔ Server(WS Proxy) ↔ Agent(WS Server)**。

---

## 架构

```
┌──────────┐   WebSocket    ┌──────────────┐   WebSocket    ┌──────────────┐
│ Frontend │ ◄────────────► │ Server Proxy │ ◄────────────► │ Agent WS Srv │
│ (xterm)  │  /api/v1/      │ (限流+鉴权)   │  ws://addr/ws │ (执行指令)    │
│          │  nodes/{id}/ws │              │  ?token=xxx   │              │
└──────────┘                └──────────────┘                └──────────────┘
```

---

## Agent 配置

在 `configs/agent.yaml` 中启用 WebSocket：

```yaml
ws:
  enabled: true
  listen: "0.0.0.0:18081"       # 监听地址
  token: "secr-ws-shared-secret" # 认证 Token（需与 Server 端一致）
  max_sessions: 5                # 单 Agent 最大并发 WS 会话数
```

### 配置项说明

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `enabled` | bool | `false` | 是否启用 WebSocket 服务 |
| `listen` | string | `0.0.0.0:18081` | WS 监听地址 |
| `token` | string | `secr-ws-shared-secret` | 认证密钥，连接时需携带 |
| `max_sessions` | int | `5` | 最大并发会话数，超限拒绝新连接 |

---

## WebSocket 协议

### 连接方式

- **端点**: `ws://{agent_ip}:{port}/ws?token={shared_secret}`
- **协议**: JSON 文本帧，双向通信

### 前端 → Agent 指令格式

```json
{
  "type": "tail|terminal|pty|pty_input|resize|ping|stop|read_file|log_upload",
  "payload": { ... }
}
```

#### tail — 日志文件追踪

```json
{
  "type": "tail",
  "payload": {
    "path": "/var/log/secr/agent.log",
    "from_line": 50,
    "last_lines": 100
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `path` | string | 是 | 目标日志文件绝对路径，禁止包含 `..`（路径穿越） |
| `from_line` | int | 否 | 从文件第 N 行开始打印（对应 `tail -n +N`），随后 follow |
| `last_lines` | int | 否 | 打印末尾 N 行（对应 `tail -n N`），随后 follow |

行数读取规则（`from_line` 优先于 `last_lines`）：

1. `from_line > 0` → 从第 N 行开始，行号从 1 开始计数
2. `from_line` 为空且 `last_lines > 0` → 打印末尾 N 行
3. 二者均未指定 → 默认读取末尾约 4KB 内容（向后兼容旧客户端）

读取完初始内容后，统一进入 `follow` 模式（轮询新增内容，1 秒间隔）。

#### terminal — 命令执行

> **变更说明**：v1 之前类型名为 `exec`，现已统一更名为 `terminal`，语义与 `LINES` / `COLUMNS` 终端环境注入更契合。旧的 `exec` 类型不再支持，请前端升级。

```json
{
  "type": "terminal",
  "payload": {
    "cmd": "ls -la",
    "cols": 80,
    "rows": 24
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `cmd` | string | 是 | 要执行的 shell 命令（通过 `sh -c` 启动，支持管道、重定向等） |
| `cols` | int | 否 | 终端列宽，注入子进程 `COLUMNS` 环境变量 |
| `rows` | int | 否 | 终端行高，注入子进程 `LINES` 环境变量 |

> ⚠️ **行模式的关键限制**：每条 `terminal` 指令都会起一个独立的 `sh -c` 子进程。`cd` / `export` / `alias` / shell 函数等**会话状态在两条命令之间不保留**。需要这些能力时请使用下面的 `pty` 模式。

#### pty — 启动常驻 PTY 会话

打开一个真正的伪终端（PTY），在其中常驻运行一个交互式 shell（`bash -i` / `zsh -i` 等）。
WS 连接全程双向桥接 PTY 主端的 stdin/stdout，因此 `cd`、`export`、`vim`、`top`、`htop`、`ssh` 等所有依赖终端语义的程序都能正常工作。

```json
{
  "type": "pty",
  "payload": {
    "cols": 120,
    "rows": 32,
    "shell": "/bin/zsh",
    "cwd": "/home/ubuntu"
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `cols` | int | 否 | 初始终端列宽，默认 80 |
| `rows` | int | 否 | 初始终端行高，默认 24 |
| `shell` | string | 否 | 指定 shell 绝对路径或可执行名，留空则自动选择 |
| `cwd` | string | 否 | PTY 启动后的工作目录；必须存在且为目录，否则返回 `error` 帧并放弃启动 |

**Shell 选择优先级**：`payload.shell`（且 `LookPath` 成功）→ `$SHELL` → `bash` → `zsh` → `sh` → `/bin/sh`。
对 `bash` / `zsh` / `fish` / `sh` 自动追加 `-i` 参数，让 `PS1` / `alias` 等交互特性生效。

**生命周期**：
1. Agent 收到 `pty` 后启动 shell，发送 `{"type":"pty_ready","data":"<shell-path>"}`；
2. 此后所有 `pty_input` 直接写入 PTY；shell 输出原样以 `{"type":"stdout"}` 帧返回；
3. shell 退出（`exit` / Ctrl-D / kill）→ 发送 `{"type":"exit","exit_code":N}` 并关闭进程组；
4. 客户端发送 `stop` 或断开 WS → Agent 向整个进程组发 `SIGHUP` + `SIGTERM`，关闭 PTY 主端 fd。

**单连接独占**：一个 WS 连接同一时刻只能持有一个 PTY 会话；若已经在 `tail` / `terminal` / `pty` 中再次发 `pty`，旧 handler 会先被 `cancel`（PTY 子进程组被杀），然后启动新会话。

#### pty_input — 写入 PTY 标准输入

PTY 模式下，前端不做行编辑，按键 / 粘贴 / 控制字符（`\x03` Ctrl-C、`\x04` Ctrl-D、`\x0c` Ctrl-L、方向键的 ANSI 序列等）都通过本指令原样透传到 PTY 主端：

```json
{
  "type": "pty_input",
  "payload": {
    "data": "ls -la\r"
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `data` | string | 是 | 写入 PTY stdin 的原始字节（UTF-8 字符串）。回车请使用 `\r` 而非 `\n` |

> 注意：Agent 内核会做回显，前端**不要**再本地回显，否则每个字符会显示两次。

仅在已经发送过 `pty` 且收到 `pty_ready` 之后才有意义；若此时没有活跃 PTY，Agent 会回 `error` 帧 `pty session not active`。

#### resize — 终端大小调整

```json
{
  "type": "resize",
  "payload": {
    "cols": 120,
    "rows": 40
  }
}
```

行为按当前 handler 区分：

- **行模式（terminal）**：仅更新会话记忆的 `cols`/`rows`，下一条 `terminal` 时通过 `COLUMNS`/`LINES` 注入新子进程；
- **PTY 模式**：实时调用 `ioctl(TIOCSWINSZ)` 修改 PTY 主端窗口大小，shell 与前台进程会立即收到 `SIGWINCH`，`vim` / `top` 等会重排版面。

#### ping — 心跳保活

```json
{
  "type": "ping"
}
```

Agent 收到后回复一条 `{"type":"stdout","data":"pong"}`。

#### stop — 主动停止并关闭连接

```json
{
  "type": "stop"
}
```

收到该指令后，Agent 会：

1. 立即取消正在运行的 `tail` / `terminal` / `pty` 子任务（kill 子进程或子进程组、关闭文件句柄、关闭 PTY 主端 fd）；
2. 回写一条 `{"type":"stopped","data":"stopped by client"}` 通知；
3. 以正常关闭码（`1000 NormalClosure`）关闭 WebSocket 连接并释放 session 名额。

如需继续下发新指令，前端需要重新建立 WebSocket 连接。

#### log_upload — Agent 自助上传节点日志到对象存储

把 Agent 节点本地的某个日志文件直接由 **Agent 自身**上传到对象存储（OSS / MinIO / S3 兼容），并通过 `log_upload_done` 输出帧返回一个**预签名 GET URL**给调用方。Server 不再承担 OSS 上传职责。

```json
{
  "type": "log_upload",
  "payload": {
    "path": "/var/log/app.log",
    "max_bytes": 268435456
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `path` | string | 是 | 节点本地日志文件**绝对路径**；禁止包含 `..`（路径穿越保护） |
| `max_bytes` | int64 | 否 | 单文件大小上限，0 或省略表示使用默认 256MB |

**OSS 配置来源**：

Agent 在每次心跳响应里都会从 Server 拿到一份完整的 `agent_config`，其中包含：

```
oss_enabled / oss_provider / oss_endpoint / oss_region / oss_bucket /
oss_access_key / oss_secret_key / oss_prefix / oss_use_ssl
```

这些字段会被刷新到 Agent 内部 `runtimeState`，`log_upload` handler **每次执行时实时读取最新值**——也就是说：

- 控制台修改"全局配置 → Agent 配置 → OSS 段"后，无需重启 agent，下一次心跳后立即生效；
- `oss_enabled=false` 时 agent 直接以 `log_upload_error` 拒绝；
- `oss_endpoint / oss_bucket / oss_access_key / oss_secret_key` 任一为空时同样拒绝。

**Object key 规则**：

```
[<oss_prefix>/]<node_id>/<basename-no-ext>-<unix_nano>.log
```

- `node_id` 来自 agent 注册返回值，自动嵌入用于多节点区分；
- `unix_nano` 时间戳后缀避免同名覆盖，便于按节点 + 时间回溯；
- 例：`logs/node-abc123/agent-1716480000000000000.log`。

**生命周期**：

1. Agent 收到 `log_upload`，先做安全校验（绝对路径 + 非 `..`、非目录、大小 ≤ `max_bytes`）；
2. 用心跳下发的最新 OSS 配置构造 minio S3 兼容客户端，`PutObject` 上传整个文件；
3. 上传成功后 `PresignedGetObject` 生成默认 1 小时有效的 GET URL；
4. 通过 `log_upload_done` 帧返回 URL（`data` 字段）+ 字节数（`size` 字段）；
5. 任一阶段失败则返回 `log_upload_error` 帧，`data` 字段为错误描述。

**输出帧**：

```jsonc
// 成功
{ "type": "log_upload_done",  "data": "https://minio.local/logs/...?X-Amz-...", "size": 12345 }
// 上传失败 / 配置缺失 / 路径非法
{ "type": "log_upload_error", "data": "oss disabled by server config" }
```

**与 read_file 的区别**：

- `read_file` 是把整个文件 base64 通过 WS 回传给前端，受 16MB 上限限制，适合小文件预览/下载；
- `log_upload` 是 agent 直接 PUT 到对象存储，最大 256MB，适合长日志归档/分享场景。

#### read_file — 一次性读取整个文件内容

```json
{
  "type": "read_file",
  "payload": {
    "path": "/var/log/secr/agent.log",
    "max_bytes": 16777216
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `path` | string | 是 | 目标文件绝对路径，禁止包含 `..` |
| `max_bytes` | int64 | 否 | 单次读取上限；0 或省略表示默认 16MB；超过返回 `error` |

成功返回两帧：`file_data`（base64 编码的整个文件内容）+ `file_eof`（携带 size）。

### Agent → 前端 输出格式

```json
{
  "type": "stdout|stderr|tail_data|pty_ready|stopped|error|exit|file_data|file_eof|log_upload_done|log_upload_error",
  "data": "输出内容",
  "exit_code": 0,
  "size": 0
}
```

| type | 说明 |
|------|------|
| `stdout` | 命令标准输出（行模式：一行一条；PTY 模式：原始字节分片，含 ANSI 控制序列，前端**不要**做 `\n→\r\n` 替换） |
| `stderr` | 命令标准错误（仅一次性命令使用；PTY 模式下 stderr 已合并到 PTY 输出，统一走 `stdout`） |
| `tail_data` | 日志文件新增行 |
| `pty_ready` | PTY 会话已就绪，`data` 字段为实际启动的 shell 路径 |
| `stopped` | handler 已被主动停止（`stop` 指令 / 切换 handler 等触发） |
| `error` | 错误信息（如非法 `cwd`、PTY 启动失败、`read_file` 路径穿越/超大等） |
| `exit` | 命令 / PTY 会话执行完成，附带 `exit_code` |
| `file_data` | `read_file` 返回的整个文件内容（base64 编码），附带 `size` |
| `file_eof` | `read_file` 完成，附带 `size`（文件字节数） |
| `log_upload_done` | `log_upload` 上传成功，`data` 为预签名 GET URL，`size` 为文件字节数 |
| `log_upload_error` | `log_upload` 失败（OSS 未启用、配置缺失、路径非法、上传错误等），`data` 为错误描述 |

---

## Server 代理

### API 端点

| 端点 | 方法 | 说明 |
|------|------|------|
| `/api/v1/nodes/{id}/ws` | WebSocket | 代理到 Agent WS |
| `/api/v1/nodes/{id}/ws_toggle` | POST | 开关节点 WebSocket |

### ws_toggle 请求

```json
{
  "ws_enabled": true,
  "ws_allow_exec": false
}
```

- `ws_enabled`: 是否启用 WebSocket（总开关）
- `ws_allow_exec`: 是否允许通过 WS 执行命令（需 `ws_enabled=true`）

### 会话限流

Server 从 `GlobalConfig.max_ws_per_node` 读取单节点最大 WS 并发数，默认 5。可通过全局配置页面修改。

---

## 前端接入

### 节点详情页

节点详情页 (`NodeDetail.tsx`) 已集成以下功能：

1. **WebSocket 开关**: `Switch` 控件，控制节点的 WS 启用状态
2. **命令执行开关**: 仅当 WS 启用时可操作
3. **日志查看按钮**: 打开 `LogTailModal`，输入文件路径后实时追踪
4. **命令终端按钮**: 仅当 `ws_allow_exec=true` 时可用，打开 `TerminalModal`

### WebSocket 连接 URL 构造

```typescript
// 行模式：协议跟随当前页面（http→ws，https→wss）
const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
const host = window.location.host || `${window.location.hostname}:8080`
const wsUrl = `${protocol}//${host}/api/v1/nodes/${nodeId}/ws`
const ws = new WebSocket(wsUrl)
```

> 🔒 **PTY 模式额外约束（前端硬性安全要求）**
>
> PTY 是一个常驻、可执行任意命令的双向通道，明文传输等于把宿主机暴露给中间人。
> 因此前端在启用 PTY 模式时**必须强制使用 `wss://`**：
>
> - 当前页面是 `https://...` → 直接走 `wss://...`，正常建连；
> - 当前页面是 `http://...` → **直接拒绝建立 PTY 连接**并提示用户改用 `https://` 访问，
>   不应把 URL 改写成 `wss://` 投递给一个未配 TLS 的端口（那只会得到莫名其妙的握手失败）。
>
> 实现见 `web/src/components/TerminalModal.tsx` 中 `buildWSUrl(forcePty)` 与 `connectWS()`：
> 该函数在 `forcePty && !isHttps` 时返回 `null`，调用方据此弹错并阻止 `new WebSocket(...)`；
> UI 上「连接」按钮在该场景下也会被禁用并附 Tooltip 提示原因。
>
> 行模式不受此约束，便于内网/演示场景使用。

### 发送 tail 指令

```typescript
// 默认：末尾 4KB
ws.send(JSON.stringify({
  type: 'tail',
  payload: { path: '/var/log/app.log' }
}))

// 从第 50 行开始（tail -n +50）
ws.send(JSON.stringify({
  type: 'tail',
  payload: { path: '/var/log/app.log', from_line: 50 }
}))

// 末尾 100 行（tail -n 100）
ws.send(JSON.stringify({
  type: 'tail',
  payload: { path: '/var/log/app.log', last_lines: 100 }
}))
```

### 发送 terminal 指令

```typescript
ws.send(JSON.stringify({
  type: 'terminal',
  payload: { cmd: 'ls -la', cols: 80, rows: 24 }
}))
```

### 发送 pty 会话指令

```typescript
// 1) 连接成功后立即开 PTY
ws.onopen = () => {
  ws.send(JSON.stringify({
    type: 'pty',
    payload: {
      cols: term.cols,
      rows: term.rows
      // shell / cwd 可选
    }
  }))
}

// 2) xterm 用户输入透传
term.onData((data) => {
  ws.send(JSON.stringify({ type: 'pty_input', payload: { data } }))
})

// 3) 终端尺寸变化实时同步给 PTY
term.onResize(({ cols, rows }) => {
  ws.send(JSON.stringify({ type: 'resize', payload: { cols, rows } }))
})
```

收到 `pty_ready` 之前不要发 `pty_input`；收到 `exit` 之后 PTY 会话已结束，需要重连才能再开。

### 接收消息

```typescript
ws.onmessage = (event) => {
  const msg = JSON.parse(event.data)
  switch (msg.type) {
    case 'pty_ready':
      // PTY 已就绪，msg.data 为实际 shell 路径
      term.writeln(`[secr] PTY ready (shell=${msg.data})`)
      break
    case 'stdout':
      // 行模式：一行；PTY 模式：原始字节，必须用 term.write 而不是 writeln
      term.write(msg.data)
      break
    case 'stderr':
      term.writeln(msg.data)
      break
    case 'tail_data':
      // 追加日志行
      term.writeln(msg.data)
      break
    case 'exit':
      // 命令 / PTY 会话退出
      console.log('exit code:', msg.exit_code)
      break
    case 'stopped':
      term.writeln(`[secr] ${msg.data}`)
      break
    case 'error':
      // 错误信息
      term.writeln(`[ERROR] ${msg.data}`)
      break
  }
}
```

---

## 心跳上报

Agent 在心跳请求中携带 `ws_addr` 字段，格式为 `IP:Port`：

```json
{
  "node_id": "node-xxx",
  "ip": "192.168.1.10",
  "ws_addr": "192.168.1.10:18081",
  ...
}
```

Server 收到后更新 Node 表的 `ws_addr` 字段，前端代理连接时使用此地址。

---

## 安全机制

1. **Token 认证**: Agent WS Server 校验共享密钥 `token`，防止未授权连接
2. **双重开关**: 命令执行需 `ws_enabled` + `ws_allow_exec` 均为 true
3. **Server 侧限流**: `GlobalConfig.max_ws_per_node` 全局配置限制并发数
4. **Agent 侧限流**: `max_sessions` 配置本地最大会话数，双重保护
5. **路径安全**: Tail 功能禁止路径穿越（`..` 检测）
6. **审计记录**: WS 开关操作记录审计日志
7. **PTY 强制 wss**: 前端在启用 PTY 模式时硬性要求 `wss://`；非 https 页面下直接拒绝建连，避免明文传输高权限交互通道
8. **PTY 进程组隔离**: PTY 子进程使用 `Setsid` 单独进程组；`stop` / 连接断开时整组发 `SIGHUP`+`SIGTERM`，杜绝孤儿进程

---

## 文件清单

### Agent 新增文件

| 文件 | 说明 |
|------|------|
| `internal/ws/protocol.go` | WS 消息协议定义（含 PTYStartPayload / PTYInputPayload / `pty_ready` / `LogUploadPayload` 等） |
| `internal/ws/server.go` | WS 服务器（coder/websocket），分发 tail / terminal / pty / pty_input / read_file / log_upload |
| `internal/ws/session.go` | 会话管理与限流 |
| `internal/ws/handler_tail.go` | 日志文件 Tail 处理器（支持 from_line / last_lines） |
| `internal/ws/handler_terminal.go` | 命令执行处理器（原 handler_exec.go） |
| `internal/ws/handler_pty.go` | 常驻 PTY 会话处理器（基于 `creack/pty`，支持 ioctl resize / 进程组 kill） |
| `internal/ws/handler_read_file.go` | 一次性读取整个文件并 base64 返回 |
| `internal/ws/handler_log_upload.go` | Agent 自助上传日志到对象存储（minio S3 兼容客户端，返回 presigned GET URL） |

### Agent 修改文件

| 文件 | 变更 |
|------|------|
| `internal/config/config.go` | 新增 WSConf / OSSConf 结构体；AgentConf 新增 EnvCheckCmds 字段 |
| `internal/client/client.go` | HeartbeatReq 增加 WSAddr；AgentRuntimeConfig 增加 OSS 全套 + EnvCheckCmds |
| `internal/ws/manager.go` | Manager 注入 OSSConfigProvider，下沉到每次新建/重启的 Server |
| `cmd/agent/main.go` | runtimeState 持有 OSS / nodeID / envCheckCmds，并实现 ws.OSSConfigProvider |
| `configs/agent.yaml` | 新增 ws / oss 配置段 |
| `go.mod` | 引入 `github.com/creack/pty`、`github.com/minio/minio-go/v7` 依赖 |

### Server 新增文件

| 文件 | 说明 |
|------|------|
| `internal/service/ws_proxy_service.go` | WS 代理服务 |

### Server 修改文件

| 文件 | 变更 |
|------|------|
| `internal/data/models.go` | Node 增加 WSEnabled/WSAllowExec/WSAddr，GlobalConfig 增加 MaxWSPerNode |
| `internal/data/node_repo.go` | 新增 UpdateWS/UpdateWSAddr |
| `internal/data/config_repo.go` | Upsert 增加 max_ws_per_node |
| `internal/biz/node.go` | HeartbeatRequest 增加 WSAddr，新增 ToggleWS |
| `internal/biz/config.go` | GlobalConfigSnapshot 增加 MaxWSPerNode |
| `internal/service/agent_service.go` | HeartbeatReq 增加 WSAddr |
| `internal/service/console_service.go` | 新增 ToggleWS |
| `internal/service/admin_service.go` | DTO 增加 MaxWSPerNode |
| `internal/server/http.go` | 新增 ws/ws_toggle 路由，增加 WSProxy 依赖 |
| `cmd/server/main.go` | 注入 WSProxyService |

### Web 新增文件

| 文件 | 说明 |
|------|------|
| `src/components/TerminalModal.tsx` | 命令终端弹窗（xterm.js） |
| `src/components/LogTailModal.tsx` | 日志 Tail 查看弹窗（xterm.js） |

### Web 修改文件

| 文件 | 变更 |
|------|------|
| `src/api/types.ts` | NodeItem 增加 WS 字段，GlobalConfig 增加 max_ws_per_node |
| `src/api/node.ts` | 新增 wsToggle API |
| `src/pages/NodeDetail.tsx` | WS 控制区 + 弹窗按钮 |
| `src/pages/ConfigPage.tsx` | max_ws_per_node 配置项 |
| `src/components/TerminalModal.tsx` | 新增 PTY 会话开关；`buildWSUrl(forcePty)` 在 PTY 模式下强制 `wss://`，非 https 页面拒绝建连；输入按 PTY/行模式分流 |
| `src/i18n/zh-CN.ts` | 新增中文翻译（含 `node.ptyMode` / `node.ptyHint` / `node.ptyRequiresHttps`） |
| `src/i18n/en-US.ts` | 新增英文翻译（同上） |
| `package.json` | 新增 xterm.js 依赖 |
