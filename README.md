# 中书省 Secr · 分布式任务下发与执行平台

> **Secr** 是一个面向运维与平台团队的分布式任务下发平台：以 Server 为调度中枢，统一管理一组常驻 Agent 节点，安全、可观测、可回调地把任意 Shell 任务下发到目标节点执行，并把结果、日志、终态完整回流。

[![Go](https://img.shields.io/badge/Go-1.21+-00ADD8.svg)](https://go.dev/)
[![React](https://img.shields.io/badge/React-18-61DAFB.svg)](https://react.dev/)
[![TypeScript](https://img.shields.io/badge/TypeScript-5-3178C6.svg)](https://www.typescriptlang.org/)
[![License](https://img.shields.io/badge/license-internal-lightgrey.svg)](#)

---

## 目录

- [项目介绍](#项目介绍)
  - [架构总览](#架构总览)
  - [核心能力](#核心能力)
  - [技术栈](#技术栈)
- [快速开始](#快速开始)
  - [环境依赖](#环境依赖)
  - [一键构建](#一键构建)
  - [本地多节点集成测试](#本地多节点集成测试)
- [使用指南](#使用指南)
  - [部署形态](#部署形态)
  - [Server 配置](#server-配置)
  - [Agent 配置](#agent-配置)
  - [控制台与 OpenAPI](#控制台与-openapi)
  - [关键 API 速览](#关键-api-速览)
- [开发流程](#开发流程)
  - [仓库结构](#仓库结构)
  - [Makefile 任务速查](#makefile-任务速查)
  - [本地开发工作流](#本地开发工作流)
  - [单元测试与冒烟用例](#单元测试与冒烟用例)
  - [Proto 与代码生成](#proto-与代码生成)
  - [编码规范](#编码规范)
- [里程碑与文档](#里程碑与文档)
- [License](#license)

---

## 项目介绍

### 架构总览

```
                    ┌──────────────────────────────────────────────────┐
                    │                   Web 控制台                      │
                    │       (React 18 + AntD + TS, 嵌入 server)         │
                    └────────────────────────┬─────────────────────────┘
                                             │ HTTP(S) :8080
                                             │ (REST + Session/Token Auth)
                ┌────────────────────────────▼───────────────────────────┐
                │                   Secr Server (Go)                     │
                │                                                        │
                │  Service ──► Biz ──► Data(GORM, SQLite/MySQL)          │
                │      ▲          │                                      │
                │      │          ├─ Scheduler  调度 / 节点打分            │
                │      │          ├─ Callback   终态回调（重试 + 审计）     │
                │      │          ├─ Alert      告警（SMTP / WeCom）      │
                │      │          ├─ Audit      全量审计                  │
                │      │          └─ i18n       多语言                    │
                │      │                                                 │
                │      └── OpenAPI HTTP :8080  ◄── 程序化对接             │
                │      └── OpenAPI gRPC :9090  ◄── 程序化对接             │
                │      └── Agent  gRPC :9090   ──► 任务下发 (server stream)│
                └─────────────────▲──────────────────────────────────────┘
                                  │ gRPC :9090 (Register/Heartbeat/Subscribe/Report)
            ┌─────────────────────┴─────────────────────┐
            │                                           │
   ┌────────▼────────┐                         ┌────────▼────────┐
   │   Agent (Go)    │   …                     │   Agent (Go)    │
   │                 │                         │                 │
   │  ├─ Client      │  gRPC 长连接 + 流          │  ├─ Client      │
   │  ├─ Collector   │  CPU/Mem 资源采集           │  ├─ Collector   │
   │  ├─ Executor    │  sh -c 子进程执行           │  ├─ Executor   │
   │  ├─ Storage     │  日志落盘 + OSS 归档        │  ├─ Storage     │
   │  └─ WS Server   │  :18081 反向通道（日志/控制）│  └─ WS Server   │
   └─────────────────┘                         └─────────────────┘
```

**数据面（gRPC 9090）**：Agent 主动 `Register` → 周期 `Heartbeat` 上报资源 → 开启 `Subscribe` 服务端流接收任务下发 → 任务终态/进度通过 `Report` 回流。

**控制面（HTTP 8080）**：浏览器控制台与 OpenAPI 共享同源同端口，前端走 Cookie/Session，对外集成走 Bearer Token。

**反向通道（WS 18081）**：Server 可通过 Agent 自带的 WebSocket 端口下发即时控制指令（取日志、上传 OSS 等），承担"server → agent 主动拉数据"的语义。

### 核心能力

| 域 | 能力 |
|---|---|
| **节点管理** | 自动注册 / 心跳保活 / 失联离线 / 资源采集（CPU、内存、负载）/ Label 体系 / 节点禁用 |
| **任务下发** | 任意 Shell 任务、超时、并发执行、独立子进程组（`setpgid`）、`ulimit -v` 内存限制、stdout/stderr 限尾缓存 + 落盘 |
| **调度策略** | 资源阈值（max/min 互斥）、心跳新鲜度加权、Label 选择器、节点黑白名单 |
| **终态回调** | 每任务可配 `callback_url + bearer/basic auth`，失败指数退避重试（次数与间隔全局可配），全程入 `callback_logs` |
| **告警中心** | SMTP / 企业微信群机器人 双渠道；事件覆盖节点离线、环境缺失、任务失败、任务超时；5min 同事件去重防抖 |
| **全量审计** | 节点 / 任务 / 配置 / 告警渠道 / 告警触发 动作全部入 `audit_logs`，支持多维筛选 |
| **国际化** | Server / 前端 双侧 i18n，内置 zh-CN / en-US，错误码全部走 i18n key |
| **可观测** | 任务日志限尾内存缓存 + 磁盘落盘 + 可选 OSS 归档（minio / s3 / cos） |
| **多接入** | 控制台账号密码登录、OpenAPI Token、gRPC OpenAPI 三种入口共用同一套业务 |
| **单文件部署** | 前端 SPA 通过 `go:embed` 嵌入 `secr-server` 二进制，落地一台机器即可运行 |

### 技术栈

- **Server**：Go 1.21+，[Kratos](https://go-kratos.dev/) 风格分层（service/biz/data/conf），GORM，gRPC + HTTP 双协议，SQLite/MySQL 双驱动
- **Agent**：Go 1.21+，gRPC client streaming，`os/exec` + 进程组隔离，`gorilla/websocket` 反向通道
- **Web**：React 18 + TypeScript 5 + Vite + Ant Design + react-router v6 + i18next
- **协议**：Protocol Buffers v3，`server/api/agent/v1`（Agent 面）与 `server/api/openapi/v1`（对外面）
- **构建**：Makefile 驱动；前端 vite，后端 `go build -ldflags="-s -w"`

---

## 快速开始

### 环境依赖

| 工具 | 版本 | 用途 |
|---|---|---|
| Go | ≥ 1.21 | server / agent 构建 |
| Node.js | ≥ 18 | web 构建 |
| npm | ≥ 9 | web 依赖管理 |
| make | 任意 | 顶层任务编排 |
| curl | 任意 | `make test` 健康探活 |
| protoc | ≥ 3.20（可选） | 改动 `.proto` 时本地重生成代码 |

### 一键构建

```bash
git clone <repo> secr && cd secr
make build        # web → server(embed SPA) → agent
ls -lh bin/
# bin/secr-server   单文件，含前端 SPA
# bin/secr-agent
```

构建链路：

```
make web          npm run build           web/dist/
   │                                          │
   │   rsync                                  │
   ▼                                          ▼
server/cmd/server/webdist/  ──go:embed──►  bin/secr-server   ← make server
                                              │
                            go build           │
                                              ▼
                                           bin/secr-agent    ← make agent
```

### 本地多节点集成测试

`make test` 在本机沙盒 `dev/` 中拉起 **1 个 server + 1 个真实节点 + 2 个 fake 节点**，所有运行产物（DB、日志、PID、node_id 状态）全部隔离在 `dev/` 下，不污染源码目录。

```bash
make build        # 首次必须先有二进制
make test         # 启动集群
make test-status  # 查看进程与 :8080 健康状态
make test-logs    # tail -F dev/logs/*.log
open http://127.0.0.1:8080/   # 控制台（账号 admin / admin123）

make test-stop    # 停集群，保留 DB/日志现场
make test-clean   # 重置沙盒（仅保留 dev/configs/）
```

节点矩阵：

| 配置 | 角色 | `fake_ip` | `fake_hostname` | Agent WS | state 文件 |
|---|---|---|---|---|---|
| `dev/configs/agent-real.yaml` | 真实节点 | 自动探测 | `os.Hostname` | `:18081` | `dev/agent-state-real.json` |
| `dev/configs/agent-2.yaml` | fake #2 | `10.99.0.2` | `fake-node-2` | `:18082` | `dev/agent-state-2.json` |
| `dev/configs/agent-3.yaml` | fake #3 | `10.99.0.3` | `fake-node-3` | `:18083` | `dev/agent-state-3.json` |

> Agent 通过 `fake_ip` / `fake_hostname` 在同机模拟多节点；三个 agent 各持独立 `state_file` 以保证 `node_id` 互不覆盖。

---

## 使用指南

### 部署形态

#### 单机单文件（推荐生产入门）

```
target-host
└── /opt/secr/
    ├── secr-server          # 已嵌入 SPA
    └── server.yaml          # web_dir: "" 表示走嵌入 SPA
```

```bash
./secr-server -config server.yaml
# 浏览器访问 http://<host>:8080
```

#### Server + 多 Agent

```
                 ┌──────────────┐
                 │  secr-server │  (control plane host)
                 └──────┬───────┘
                        │ gRPC :9090
        ┌───────────────┼────────────────┐
        ▼               ▼                ▼
   secr-agent      secr-agent      secr-agent
   (node-A)        (node-B)        (node-C)
```

每台目标机器只需部署 `secr-agent` + `agent.yaml`，指向 server 的 gRPC 端口即可。

### Server 配置

`server/configs/server.yaml` 关键项：

```yaml
server:
  http_addr: 0.0.0.0:8080    # 前端 + OpenAPI HTTP（同源同端口）
  grpc_addr: 0.0.0.0:9090    # Agent + OpenAPI gRPC
  web_dir: ""                # 空则走 go:embed 嵌入的 SPA；非空走磁盘目录（开发模式热改前端）
  i18n_default: zh-CN

data:
  database:
    driver: sqlite           # sqlite | mysql
    source: ./data/secr.db

auth:
  tokens:
    - token: "<openssl rand -hex 32>"   # OpenAPI Bearer Token
      scope: "openapi:rw"
  require_for_console: true             # 控制台 /api/v1/* 强制鉴权
  console:
    username: "admin"
    password: "<强密码>"
    session_ttl_seconds: 43200

policy:
  cluster:
    node_disable_after_seconds: 60      # 失联多久置离线
    default_resource_threadhold_type: max   # max/min 互斥
    default_max_resource_pct: 80
    default_callback_max_retry_num: 2
    default_callback_retry_interval_ms: 5000
  agent:
    ws:
      ws_session_secret: "<强随机串，与 agent.yaml ws.token 一致>"
```

> ⚠️ `policy.*` 仅在首次部署 seed 到 DB `global_configs.id=1`；之后控制台中的修改才是事实来源，重启不会回滚。

### Agent 配置

`agent/configs/agent.yaml` 关键项：

```yaml
server:
  grpc: 127.0.0.1:9090       # 指向 server 的 gRPC 地址

agent:
  state_file: "./agent-state.json"   # 持久化 node_id
  fake_ip: ""                         # 多节点模拟时填入
  fake_hostname: ""
  report_interval: 10                 # 心跳间隔（秒），server 可下发覆盖
  labels:
    region: "shenzhen"
    role:   "prod"

ws:
  enabled: true
  listen:  "0.0.0.0:18081"
  token:   "<与 server.yaml ws_session_secret 保持一致>"
  max_sessions: 5
```

### 控制台与 OpenAPI

- **控制台**：浏览器打开 `http://<host>:8080`，使用 `auth.console.username / password` 登录
- **OpenAPI（HTTP）**：所有 `/api/v1/*` 接口对外可调，请求头 `Authorization: Bearer <auth.tokens[].token>`
- **OpenAPI（gRPC）**：`grpc_addr` 同时提供与 HTTP 等价的 gRPC 服务，proto 在 `server/api/openapi/v1/`

### 关键 API 速览

| Method + Path | 说明 |
|---|---|
| `POST   /api/v1/sessions` | 控制台账号密码登录 |
| `GET    /api/v1/nodes` | 节点列表（分页 + Label 筛选） |
| `PATCH  /api/v1/nodes/{id}` | 节点禁用/启用 |
| `POST   /api/v1/tasks` | 创建任务（可附 `callback_url` / `callback_auth` / `callback_cred`） |
| `GET    /api/v1/tasks/{id}` | 任务详情 |
| `GET    /api/v1/tasks/{id}/logs` | 任务日志（限尾 + 分段） |
| `GET    /api/v1/tasks/{id}/callbacks` | 任务回调投递日志 |
| `GET/PUT /api/v1/config` | 全局配置（max/min 互斥校验） |
| `GET    /api/v1/audits` | 审计日志（operator / action / target_* / 时间窗多维筛选） |
| `GET/POST /api/v1/alerts/channels` | 告警渠道 CRUD |
| `POST   /api/v1/alerts/channels/{id}/test` | 发送测试告警 |
| `GET    /api/v1/alerts/events` | 告警事件分页 |

完整 proto 定义见 `server/api/openapi/v1/*.proto`。

---

## 开发流程

### 仓库结构

```
secr/
├── Makefile                       # 顶层任务编排
├── README.md
├── docs/                          # 设计文档与测试用例
│   ├── 00-需求设计初始文档.md
│   ├── 01-服务设计文档.md
│   ├── 02-交互设计文档.md
│   ├── 03-需求拆分文档.md
│   ├── 04-全量测试用例.md
│   └── agent-websocket.md
│
├── server/                        # 服务端（Go）
│   ├── api/
│   │   ├── agent/v1/              # Agent 面 proto（Register/Heartbeat/Subscribe/Report）
│   │   ├── openapi/v1/            # 对外 proto（节点 / 任务 / 配置 / 告警 / 审计）
│   │   └── gen/                   # protoc 生成的 Go 代码
│   ├── cmd/server/                # main + webdist (go:embed SPA)
│   ├── configs/server.yaml
│   └── internal/
│       ├── audit/                 # 审计动作/目标常量 + Recorder
│       ├── biz/                   # 业务层（含单测）
│       │   ├── node.go / scheduler.go / task.go
│       │   ├── config.go          # 全局配置
│       │   ├── callback.go        # 终态回调投递（指数退避）
│       │   └── alert.go           # 告警渠道与触发
│       ├── conf/                  # 配置加载
│       ├── data/                  # GORM 模型 + 仓储
│       ├── i18n/                  # 多语言（含单测）
│       ├── server/                # HTTP / gRPC server 装配、SPA 路由、Sweeper
│       └── service/               # 应用服务（DTO 与编排）
│
├── agent/                         # 节点 Agent（Go）
│   ├── cmd/agent/                 # main + subscribeLoop（gRPC 流任务派发）
│   ├── configs/agent.yaml
│   └── internal/
│       ├── client/                # gRPC client 封装（Register / Heartbeat / Subscribe / Report）
│       ├── collector/             # CPU / Mem / 负载采集
│       ├── config/                # 配置加载
│       ├── executor/              # sh -c 子进程执行（独立 pgid + ulimit + 限尾日志）
│       ├── storage/               # 任务日志落盘 + OSS 归档
│       └── ws/                    # 反向通道 WebSocket server
│
├── web/                           # 控制台（React 18 + AntD + TS）
│   ├── package.json / vite.config.ts
│   └── src/
│       ├── App.tsx                # 节点 / 任务 / 告警 / 审计 / 配置 五大菜单
│       ├── api/                   # 与 server 同源同端口
│       ├── i18n/                  # zh-CN / en-US
│       └── pages/
│
├── dev/                           # 本地集成测试沙盒
│   ├── configs/                   # 入仓的测试模板
│   ├── logs/                      # 运行期生成（.gitignore）
│   ├── data/                      # 测试 SQLite DB
│   └── agent-state-*.json
│
├── scripts/                       # 冒烟脚本
│   └── test/                      # m2 / m3 / m4 ... 各里程碑场景串测
│
└── bin/                           # make build 产物
    ├── secr-server
    └── secr-agent
```

### Makefile 任务速查

```bash
make help          # 列出所有目标
```

| 目标 | 说明 |
|---|---|
| `make build` | 一站式：web → server（嵌入 SPA） → agent，产物在 `./bin/` |
| `make web` | 仅前端：`vite build` → `web/dist/` → 同步到 `server/cmd/server/webdist/`（供 `go:embed`） |
| `make server` | 仅后端：`go vet` + `go build`，产物 `bin/secr-server` |
| `make agent` | 仅 Agent：产物 `bin/secr-agent` |
| `make fmt` / `make vet` | 对 server + agent 执行 `gofmt -w` / `go vet` |
| `make run-server` / `make run-agent` | 前台启动单进程（使用各自 `configs/` 下默认 yaml） |
| `make test` | 启动 1 server + 3 agent 集群（沙盒在 `dev/`） |
| `make test-status` | 表格化展示集群进程 + `:8080` 健康探活 |
| `make test-logs` | 实时跟随 `dev/logs/*.log` |
| `make test-stop` | 停集群（保留 DB / 日志现场用于排查） |
| `make test-clean` | 重置沙盒：停进程 + 删 `dev/` 内除 `configs/` 外的全部产物 |
| `make clean` | 清理 `./bin/` + `web/dist/` + `server/cmd/server/webdist/*`（不动 `dev/`） |

### 本地开发工作流

**场景一：调后端逻辑（不动前端）**

```bash
make build              # 首次构建
make test               # 起集群，验证联调正常

# 改 server/internal/biz/xxx.go
cd server && go test ./internal/biz/... -run TestXxx -count=1 -v

make server             # 重新构建后端
make test-stop && make test    # 重启集群验证
```

**场景二：调前端（同时跑后端集群）**

```bash
# 终端 A：起后端集群
make build && make test

# 终端 B：前端 dev server（热更新 + 代理到 :8080）
cd web && npm install && npm run dev
# 浏览器访问 http://localhost:5173
```

`vite.config.ts` 已配置开发期 `/api/*` 代理到 `127.0.0.1:8080`，前端改动即时生效。

**场景三：调 Agent**

```bash
# 改 agent/internal/executor/runner.go 等

make agent              # 重新构建 agent
# 单独重启某一个 fake agent，不动 server
kill `cat dev/logs/agent-2.pid` && rm dev/logs/agent-2.pid
cd dev && nohup ../bin/secr-agent -config configs/agent-2.yaml \
  >> logs/agent-2.log 2>&1 & echo $! > logs/agent-2.pid

make test-status
```

**场景四：纯手工启动（不用 Makefile）**

```bash
# Server
cd server && go run ./cmd/server -config configs/server.yaml

# Web（开发模式）
cd web && npm install && npm run dev

# Agent
cd agent && go run ./cmd/agent -config configs/agent.yaml

# Agent（模拟多节点）
cd agent && go run ./cmd/agent -config configs/agent.yaml \
  -fake-ip 10.0.0.101 -fake-hostname mock-host-1 -state ./agent-state-1.json
```

### 单元测试与冒烟用例

**单元测试**（server 端 80+ 用例，覆盖 biz / data / i18n / scheduler / callback / alert / config）：

```bash
cd server && go test ./... -count=1
cd server && go test ./internal/biz/... -run TestCallback -v   # 单 case
cd server && go test ./... -cover                              # 带覆盖率
```

**集成冒烟**（脚本串联多个 API 场景，验证端到端行为）：

```bash
ls scripts/test/        # m2_*.sh / m3_*.sh / m4_*.sh ...
bash scripts/test/m4_smoke_test.sh    # 例如 M4 全量冒烟
```

代表性冒烟覆盖：

- 全局配置 `GET/PUT` 与 max/min 互斥校验
- 告警渠道创建 + `TestSend`
- 任务终态回调（Bearer 鉴权 + payload 校验 + 失败重试）
- 失败任务同时触发 `task.failed` 告警事件落库
- 非法 `callback_url` 拦截（i18n key 校验）
- 审计多维筛选
- 节点离线触发 `node.offline` 告警

### Proto 与代码生成

新增/修改 `.proto` 后，在 `server/` 下：

```bash
cd server
buf generate         # 或 protoc，参考 server/Makefile 内的 proto 目标
```

生成的 Go 代码落到 `server/api/gen/`，业务层不应手改这个目录。

### 编码规范

| 维度 | 要求 |
|---|---|
| Go 格式化 | `make fmt`，提交前必须 clean |
| Go 静态检查 | `make vet`，提交前必须无新增 warning |
| 错误信息 | 用户可见错误一律通过 `internal/i18n` 包返回 i18n key，不允许硬编码中文/英文 |
| SQL 注入 | 100% 使用 GORM 参数绑定 / 占位符；动态列/排序必须走白名单 |
| 鉴权 | 所有 `/api/v1/*` 默认要求 Bearer / Session；新增接口需在 service 层显式声明 |
| 审计 | 所有写操作必须调用 `audit.Recorder` 落 `audit_logs` |
| 配置变更 | 涉及 `policy.*` 默认值的调整需同步更新 `docs/01-服务设计文档.md` |
| Agent 任务执行 | 子进程必须 `SysProcAttr.Setpgid: true`，超时/取消必须 `kill(-pgid)` 整组清理 |

---

## 里程碑与文档

完整设计文档：

- [00 需求设计初始文档](docs/00-需求设计初始文档.md)
- [01 服务设计文档](docs/01-服务设计文档.md)
- [02 交互设计文档](docs/02-交互设计文档.md)
- [03 需求拆分文档](docs/03-需求拆分文档.md)
- [04 全量测试用例](docs/04-全量测试用例.md)
- [Agent WebSocket 协议](docs/agent-websocket.md)

### 里程碑进展


#### 基础能力（M1 – M4）

| 版本 | 状态 | 对应文档需求段 | 关键交付 |
|---|---|---|---|
| **M1** 骨架 | ✅ | 背景 1–4 / 业务模型 1 | Server（Kratos：HTTP + gRPC 双栈） / Agent（Go）骨架；Agent 自动注册、心跳保活、节点列表 |
| **M2** 资源与调度 | ✅ | 背景 2、节点对任务的资源限制 | CPU / Mem / 负载采集；调度器（资源阈值 max/min 互斥 + 心跳新鲜度加权）；控制台节点列表 / 禁用 |
| **M3** 任务执行 | ✅ | 业务模型 3、4、节点资源限制 1–2 | 任务 / 任务组下发模板、`sh -c` + 独立 pgid 子进程组、`ulimit -v` 内存限制、stdout/stderr 限尾缓存 + 落盘、任务终态/进度上报 |
| **M4** 平台化 | ✅ | 业务模型 7–10、技术选型 5、6 | 全局配置（节点上报间隔 / 资源阈值 / 失联离线时间）、终态回调（HTTP POST + Bearer/Basic + 指数退避）、告警中心（SMTP + 企微，仅启用渠道发送）、全量审计、SQLite / MySQL 双驱动、Server i18n（zh-CN / en-US） |

#### 平台增强（M5）— 对应"# 增加如下需求内容"

| # | 需求 | 状态 | 备注 |
|---|---|---|---|
| 5.1 | 前端日志查看支持关键字过滤；默认仅展示最近 200 行；ERROR 行红色高亮 | ✅ | 任务日志页 |
| 5.2 | 任务注册支持 `metadata`（≤2048B，全局可改），下发时一并下发 | ✅ | 上限走全局配置 |
| 5.3 | 审计日志按语言切换统一展示 | ✅ | 前后端 i18n 联动 |
| 5.4 | 登录与第三方接入（Agent 除外）请求认证；控制台 AuthKey 管理（增/删/启用/禁用） | ✅ | 控制台新增 AuthKey 页 |
| 5.5 | API 文档补充 gRPC protobuf 导出 | ✅ | `server/api/openapi/v1/*.proto` 对外公开 |
| 5.6 | 任务失败 callback / 告警 携带 metadata 关键字段，支持 `$name` → `metadata.name` 映射 | ✅ | 不存在的字段跳过 |
| 5.8 | 任务管理列表新增"是否绑定任务组"列，绑定时在下方展示任务组名称 | ✅ | — |
| 5.9 | 日志查看页支持下载管理：前端指定文件名 → Agent 上传 MinIO / COS；支持一键下载或获取下载链接 | ✅ | 对象存储连接信息由 Server 全局配置统一下发 |
| 5.10 | 集群管理支持主动安装 Agent：弹窗输入 SSH 信息 → 后台异步执行，"集群任务管理"菜单查看进度 | ✅ | 关闭窗口任务继续在后端执行 |
| 5.11 | 节点状态除"启用 / 禁用"外，新增"在线 / 离线"独立维度 | ✅ | 状态机：Pending / Enabled / Disabled / Offline |
| 5.12 | 告警全用例测试（SMTP 使用 `scripts/test_env/163_smtp.txt`，不入仓） | ✅ | 测试脚本完成 |

#### 协议改造（M6）— 对应"# 下发配置修改" + "PR-Subscribe 改造说明"

| # | 内容 | 状态 |
|---|---|---|
| 6.1 | `HeartbeatResp` 删除 `tasks` / `agent_config` 字段，使用 `reserved` 锁定旧 tag | ✅ |
| 6.2 | 任务与配置下发统一改走 `rpc Subscribe(SubscribeReq) returns (stream PushMessage)` | ✅ |
| 6.3 | 节点初始状态为禁用，识别 Subscribe 流建立后才置为 Enabled；流断开 → `MarkOffline` | ✅ |
| 6.4 | 调度链路：`TaskUsecase` → `dispatcher.NotifyNode` → `TaskFetcher`（CAS scheduled→running） → `hub.PushTask`；离线节点不补推，等重连重试 | ✅ |
| 6.5 | 配置广播：`GlobalConfigUsecase.Update` → `BroadcastConfig`；Subscribe 建立时立即推一份首份配置 | ✅ |
| 6.6 | Agent 端 `subscribeLoop` + 指数退避重连，`mgr.Has(taskID)` 重复下发兜底 | ✅ |
| 6.7 | 端到端验证（`scripts/test/11_agent_lifecycle.sh` 6/6 PASS） | ✅ |

#### 元数据与回调重构（M7）— 对应"# 全局配置增加配置项" + "# 回调方式修改" + "# 修改 Callback 配置问题"

| # | 内容 | 状态 |
|---|---|---|
| 7.1 | Agent 配置新增"单任务 metadata 存储路径"，默认 `/data/secr/task/metadata/{namespace_id}/{task_id}/metadata.json` | ✅ |
| 7.2 | Agent 状态上报时重新读取 metadata 文件，与原有 metadata 合并覆盖后上报 | ✅ |
| 7.3 | 删除 `/api/v1/tasks/with-callback`，全部走 `server/api/openapi/v1/task.proto` | ✅ |
| 7.4 | 新增"回调方式管理模块"（`task_callback_hooks` 表，CRUD + 删除二次确认 + 联级清理任务关联） | ✅ |
| 7.5 | Callback 存储：配置 → `pretty_json` → 计算 hash，hash 命中直接复用已有 id | ✅ |
| 7.6 | `task` ↔ `task_callback_hooks` 多对多中间表，回调拥有独立名称 | ✅ |
| 7.7 | 回调模块独立 proto：`server/api/openapi/v1/callback.proto`；`CreateTaskReq` 改为携带 `repeated CallbackConfig` 与 `oneof config { CallbackMySQL \| CallbackHttpPost }` | ✅ |
| 7.8 | 前端新增"回调方式"左侧导航；任务创建页支持按名称搜索或直接配置关联回调 | ✅ |
| 7.9 | Callback 配置增加 `max_retry_num` / `retry_interval_millisecond` 入口，未配置时回落到 Server 全局配置（默认 2 次 / 5000ms） | ✅ |
| 7.10 | 前端 Callback 新建页新增"查看回调 Payload 示例"折叠面板，展示 `biz.CallbackPayload` 字段；MySQL Callback 配置同样提供可引用字段折叠示例 | ✅ |

#### 体验闭环（M8）

| # | 需求 | 主导 | 状态 | 说明 |
|---|---|---|---|---|
| 8.1 | AuthKey 页支持一键复制 cURL 测试命令 | 前端 | ✅ | 遵循"密钥明文仅创建时可见"安全设计，仅两处入口：① 顶部"复制 cURL"使用当前会话已采纳的 Auth Key 拼 `GET /api/v1/nodes`（无会话 Key 时占位 `<YOUR_AUTH_KEY>`）；② 一次性明文弹窗新增"复制 cURL（含完整 Key）"按钮，在唯一能拿到明文的时刻一次性给出可执行命令；列表行不再暴露任何与明文相关的操作，Host 取 `window.location.origin` |
| 8.2 | 前端所有删除操作 / 任务取消提交 / 任务组取消提交均需二次确认 | 前端 | ✅ | 抽出 `components/ConfirmAction.tsx`（`confirmAction` + `StrongConfirmModal`）；TaskList 删除草稿 / 取消任务接入统一弹窗 |
| 8.3 | 任务管理页"一键清理"，按状态多选清理 | 全栈 | ✅ | ① 仅清理 group_id=0 的独立任务；② 弹窗多选清理状态 + 是否级联 task_runs；③ 提交前二次确认。RPC：`POST /api/v1/tasks/bulk_clean`（biz `TaskUsecase.BulkClean`，聚合审计 + hook binding 级联清理） |
| 8.4 | 审计日志、告警增加全局开关 | 全栈 | ✅ | `GlobalConfig.audit_enabled` / `alert_enabled` 默认 true；audit 子包通过 `SwitchProvider` 接口 + post-wire setter 注入解循环，`AlertUsecase.Trigger` / `audit.Recorder.Record` 顶部短路 |
| 8.5 | 告警渠道配置的安全加密传输 | 后端 | ✅ | 采用"API 边界脱敏 + 占位符回填"方案（`service/alert_mask.go`）：`ListChannels` 把 smtp.password / wecombot.hook_url 替换为 `••••••`，`UpdateChannel` 通过 `MergeChannelConfigSecret` 用 DB 原值回填占位符，前端表单同步显示提示 |

#### 进阶能力（M9）— 后续规划

| # | 需求 | 主导 | 状态 | 说明 |
|---|---|---|---|---|
| 9.1 | 任务管理支持执行脚本上传 | 后端 | 🚧 | 任务创建 / 编辑页支持直接上传脚本文件（Shell / Python / Java 等），Server 接收后入库归档，下发时随任务一并分发到目标 Agent 的工作目录，由 Agent 按配置的命令模板执行；需校验文件大小、类型与脚本内容哈希去重 |
| 9.2 | 跨服务 WebSocket 连接的认证互信 | 后端 | 🚧 | `data.GlobalConfigRepo.GetWsToken()` 当前为空实现；需打通 Server ↔ Agent WS Token 一致性 |
| 9.3 | 实现本服务的 MCP Server 与配套 Skill 能力 | 后端 | 🚧 | ① 基于 [Model Context Protocol](https://modelcontextprotocol.io) 暴露 Secr MCP Server，将节点 / 任务 / 配置 / 告警 / 审计等核心能力封装为 MCP Tool，供 Claude / Cursor / CodeBuddy 等客户端直接调用；② 围绕典型运维场景沉淀官方 Skill 包（任务编排、故障诊断、告警处置等），与 MCP Tool 解耦复用；③ 控制台提供 Skill 市场页，支持在线浏览、版本管理与一键下载安装到本地客户端 |
| 9.4 | 接入 AI 管理能力 | 后端 | 🚧 | 引入 AI 运维助手：① 自然语言创建 / 调度任务；② 节点异常与任务失败的根因摘要；③ 告警事件智能聚合与处置建议；④ 控制台对话式入口，调用走可插拔的 LLM Provider（OpenAI / 企业内模型），凭据与配额在全局配置中统一管理；建议在 9.3 落地后再启动，以复用 MCP Tool 能力面 |
| 9.5 | 测试脚本 OpenAPI 契约修复 | 测试 | 🚧 | `scripts/test/_lib.sh::api()` 在空 body 时不发 `Content-Type` / `-d`，导致 `POST /api/v1/tasks/{id}/submit`、`/cancel`、`/bulk_clean` 等 `body: "*"` 接口收到空请求返回 400 / 301；需统一在 POST/PUT 默认补 `{}` 空对象 body 与 `Content-Type: application/json`，并复测 `05_task_basic.sh` 等场景脚本 |
| 9.6 | 前端交互 E2E 自动化 | 测试 | 🚧 | M8.1（AuthKey 复制 cURL）、M8.2（删除 / 取消二次确认弹窗）、M8.5（告警渠道密钥脱敏与占位符回填）当前仅停留在代码层与人工冒烟，缺点击级回归；建议引入 Playwright / Cypress 编写 E2E 用例，纳入 `scripts/test/` 串测流水线 |

---

