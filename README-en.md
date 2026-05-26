# Zhongshusheng Secr · Distributed Task Dispatch & Execution Platform

> **Secr** is a distributed task dispatch platform built for ops and platform teams. With a Server as the scheduling hub, it uniformly manages a fleet of long-running Agent nodes and dispatches arbitrary shell tasks to target nodes in a secure, observable, and callback-friendly way — with results, logs, and terminal states fully streamed back.

[![Go](https://img.shields.io/badge/Go-1.21+-00ADD8.svg)](https://go.dev/)
[![React](https://img.shields.io/badge/React-18-61DAFB.svg)](https://react.dev/)
[![TypeScript](https://img.shields.io/badge/TypeScript-5-3178C6.svg)](https://www.typescriptlang.org/)
[![License](https://img.shields.io/badge/license-internal-lightgrey.svg)](#)

> 中文版请见 [README.md](README.md)。

---

## Table of Contents

- [Introduction](#introduction)
  - [Architecture Overview](#architecture-overview)
  - [Core Capabilities](#core-capabilities)
  - [Tech Stack](#tech-stack)
- [Quick Start](#quick-start)
  - [Prerequisites](#prerequisites)
  - [One-shot Build](#one-shot-build)
  - [Local Multi-node Integration Test](#local-multi-node-integration-test)
- [User Guide](#user-guide)
  - [Deployment Topologies](#deployment-topologies)
  - [Server Configuration](#server-configuration)
  - [Agent Configuration](#agent-configuration)
  - [Console & OpenAPI](#console--openapi)
  - [Key API Cheatsheet](#key-api-cheatsheet)
- [Development Workflow](#development-workflow)
  - [Repository Layout](#repository-layout)
  - [Makefile Targets](#makefile-targets)
  - [Local Dev Workflows](#local-dev-workflows)
  - [Unit Tests & Smoke Cases](#unit-tests--smoke-cases)
  - [Proto & Code Generation](#proto--code-generation)
  - [Coding Standards](#coding-standards)
- [Milestones & Documents](#milestones--documents)
- [License](#license)

---

## Introduction

### Architecture Overview

```
                    ┌──────────────────────────────────────────────────┐
                    │                  Web Console                     │
                    │   (React 18 + AntD + TS, embedded in server)     │
                    └────────────────────────┬─────────────────────────┘
                                             │ HTTP(S) :8080
                                             │ (REST + Session/Token Auth)
                ┌────────────────────────────▼───────────────────────────┐
                │                   Secr Server (Go)                     │
                │                                                        │
                │  Service ──► Biz ──► Data(GORM, SQLite/MySQL)          │
                │      ▲          │                                      │
                │      │          ├─ Scheduler  scheduling / node scoring│
                │      │          ├─ Callback   terminal callback (retry │
                │      │          │             + audit)                 │
                │      │          ├─ Alert      alerting (SMTP / WeCom)  │
                │      │          ├─ Audit      full audit log           │
                │      │          └─ i18n       multi-language           │
                │      │                                                 │
                │      └── OpenAPI HTTP :8080  ◄── programmatic access   │
                │      └── OpenAPI gRPC :9090  ◄── programmatic access   │
                │      └── Agent  gRPC :9090   ──► task dispatch         │
                │                                  (server stream)       │
                └─────────────────▲──────────────────────────────────────┘
                                  │ gRPC :9090 (Register/Heartbeat/Subscribe/Report)
            ┌─────────────────────┴─────────────────────┐
            │                                           │
   ┌────────▼────────┐                         ┌────────▼────────┐
   │   Agent (Go)    │   …                     │   Agent (Go)    │
   │                 │                         │                 │
   │  ├─ Client      │  gRPC long-conn stream  │  ├─ Client      │
   │  ├─ Collector   │  CPU/Mem resource probe │  ├─ Collector   │
   │  ├─ Executor    │  sh -c subprocess       │  ├─ Executor    │
   │  ├─ Storage     │  log to disk + OSS      │  ├─ Storage     │
   │  └─ WS Server   │  :18081 reverse channel │  └─ WS Server   │
   │                 │  (log fetch / control)  │                 │
   └─────────────────┘                         └─────────────────┘
```

**Data plane (gRPC 9090)**: Agent actively `Register` → periodic `Heartbeat` reporting resources → opens `Subscribe` server-stream to receive task dispatches → terminal state / progress streamed back via `Report`.

**Control plane (HTTP 8080)**: The web console and OpenAPI share the same origin and port — browsers use Cookie/Session, while external integrations use Bearer Token.

**Reverse channel (WS 18081)**: The Server can push instant control commands (fetch logs, upload to OSS, etc.) through the Agent's built-in WebSocket port, providing "server → agent active pull" semantics.

### Core Capabilities

| Domain | Capability |
|---|---|
| **Node Management** | Auto-registration / heartbeat keep-alive / offline-on-loss / resource probing (CPU, memory, load) / Label system / node disablement |
| **Task Dispatch** | Arbitrary shell tasks, timeouts, concurrent execution, isolated subprocess groups (`setpgid`), `ulimit -v` memory limit, stdout/stderr tail-buffer + disk persistence |
| **Scheduling Policy** | Resource thresholds (max/min mutually exclusive), heartbeat-freshness weighting, Label selectors, node black/whitelists |
| **Terminal Callback** | Each task can configure `callback_url + bearer/basic auth`, with exponential-backoff retry on failure (count and interval globally configurable); fully recorded in `callback_logs` |
| **Alert Center** | SMTP / WeCom group bot dual channels; events cover node-offline, env-missing, task-failure, task-timeout; 5-min same-event dedup throttling |
| **Full Audit** | All write actions on nodes / tasks / config / alert channels / alert triggers land in `audit_logs`, with multi-dimensional filtering |
| **i18n** | Both server and frontend support i18n; ships with zh-CN / en-US; error codes all routed through i18n keys |
| **Observability** | Task log tail-buffer in memory + disk persistence + optional OSS archival (minio / s3 / cos) |
| **Multiple Entry Points** | Console username/password login, OpenAPI Token, gRPC OpenAPI — three entry points sharing the same business core |
| **Single-binary Deploy** | Frontend SPA embedded into the `secr-server` binary via `go:embed` — runs on a single box |

### Tech Stack

- **Server**: Go 1.21+, [Kratos](https://go-kratos.dev/)-style layering (service/biz/data/conf), GORM, dual gRPC + HTTP protocols, SQLite/MySQL dual drivers
- **Agent**: Go 1.21+, gRPC client streaming, `os/exec` + process-group isolation, `gorilla/websocket` reverse channel
- **Web**: React 18 + TypeScript 5 + Vite + Ant Design + react-router v6 + i18next
- **Protocol**: Protocol Buffers v3, `server/api/agent/v1` (Agent surface) and `server/api/openapi/v1` (external surface)
- **Build**: Makefile-driven; frontend via vite, backend via `go build -ldflags="-s -w"`

---

## Quick Start

### Prerequisites

| Tool | Version | Purpose |
|---|---|---|
| Go | ≥ 1.21 | server / agent build |
| Node.js | ≥ 18 | web build |
| npm | ≥ 9 | web dependency management |
| make | any | top-level task orchestration |
| curl | any | `make test` health probe |
| protoc | ≥ 3.20 (optional) | regenerate code locally when modifying `.proto` |

### One-shot Build

```bash
git clone <repo> secr && cd secr
make build        # web → server(embed SPA) → agent
ls -lh bin/
# bin/secr-server   single binary, SPA included
# bin/secr-agent
```

Build pipeline:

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

### Local Multi-node Integration Test

`make test` brings up **1 server + 1 real node + 2 fake nodes** in the sandbox at `dev/`. All runtime artifacts (DB, logs, PIDs, node_id state) are isolated under `dev/`, leaving the source tree untouched.

```bash
make build        # binaries must exist first
make test         # bring up the cluster
make test-status  # show processes and :8080 health
make test-logs    # tail -F dev/logs/*.log
open http://127.0.0.1:8080/   # console (admin / admin123)

make test-stop    # stop cluster, keep DB / logs for inspection
make test-clean   # reset sandbox (keep only dev/configs/)
```

Node matrix:

| Config | Role | `fake_ip` | `fake_hostname` | Agent WS | state file |
|---|---|---|---|---|---|
| `dev/configs/agent-real.yaml` | real node | auto-detect | `os.Hostname` | `:18081` | `dev/agent-state-real.json` |
| `dev/configs/agent-2.yaml` | fake #2 | `10.99.0.2` | `fake-node-2` | `:18082` | `dev/agent-state-2.json` |
| `dev/configs/agent-3.yaml` | fake #3 | `10.99.0.3` | `fake-node-3` | `:18083` | `dev/agent-state-3.json` |

> Agents simulate multiple nodes on a single host via `fake_ip` / `fake_hostname`; each of the three agents owns an independent `state_file` so the `node_id`s never overwrite each other.

---

## User Guide

### Deployment Topologies

#### Single host, single binary (recommended for production starter)

```
target-host
└── /opt/secr/
    ├── secr-server          # SPA already embedded
    └── server.yaml          # web_dir: "" means use the embedded SPA
```

```bash
./secr-server -config server.yaml
# Browse http://<host>:8080
```

#### Server + multiple Agents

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

Each target host only needs `secr-agent` + an `agent.yaml` pointing at the server's gRPC endpoint.

### Server Configuration

Key items in `server/configs/server.yaml`:

```yaml
server:
  http_addr: 0.0.0.0:8080    # frontend + OpenAPI HTTP (same origin & port)
  grpc_addr: 0.0.0.0:9090    # Agent + OpenAPI gRPC
  web_dir: ""                # empty: serve the go:embed SPA; non-empty: serve from disk (frontend hot-reload dev mode)
  i18n_default: zh-CN

data:
  database:
    driver: sqlite           # sqlite | mysql
    source: ./data/secr.db

auth:
  tokens:
    - token: "<openssl rand -hex 32>"   # OpenAPI Bearer Token
      scope: "openapi:rw"
  require_for_console: true             # console /api/v1/* requires auth
  console:
    username: "admin"
    password: "<strong password>"
    session_ttl_seconds: 43200

policy:
  cluster:
    node_disable_after_seconds: 60      # mark offline after N seconds of silence
    default_resource_threadhold_type: max   # max/min mutually exclusive
    default_max_resource_pct: 80
    default_callback_max_retry_num: 2
    default_callback_retry_interval_ms: 5000
  agent:
    ws:
      ws_session_secret: "<strong random string, must match agent.yaml ws.token>"
```

> ⚠️ `policy.*` is only seeded into DB `global_configs.id=1` on first deploy. After that, console edits become the source of truth — restarts will not roll them back.

### Agent Configuration

Key items in `agent/configs/agent.yaml`:

```yaml
server:
  grpc: 127.0.0.1:9090       # server gRPC address

agent:
  state_file: "./agent-state.json"   # persists node_id
  fake_ip: ""                         # fill in when simulating multiple nodes
  fake_hostname: ""
  report_interval: 10                 # heartbeat interval (s); server can push overrides
  labels:
    region: "shenzhen"
    role:   "prod"

ws:
  enabled: true
  listen:  "0.0.0.0:18081"
  token:   "<must match server.yaml ws_session_secret>"
  max_sessions: 5
```

### Console & OpenAPI

- **Console**: open `http://<host>:8080`, log in with `auth.console.username / password`
- **OpenAPI (HTTP)**: every `/api/v1/*` is exposed externally; use header `Authorization: Bearer <auth.tokens[].token>`
- **OpenAPI (gRPC)**: `grpc_addr` exposes a gRPC service equivalent to HTTP; protos live under `server/api/openapi/v1/`

### Key API Cheatsheet

| Method + Path | Description |
|---|---|
| `POST   /api/v1/sessions` | console username/password login |
| `GET    /api/v1/nodes` | node list (paged + Label filter) |
| `PATCH  /api/v1/nodes/{id}` | disable/enable node |
| `POST   /api/v1/tasks` | create task (may carry `callback_url` / `callback_auth` / `callback_cred`) |
| `GET    /api/v1/tasks/{id}` | task detail |
| `GET    /api/v1/tasks/{id}/logs` | task log (tail + chunked) |
| `GET    /api/v1/tasks/{id}/callbacks` | task callback delivery log |
| `GET/PUT /api/v1/config` | global config (max/min mutual-exclusion validated) |
| `GET    /api/v1/audits` | audit log (operator / action / target_* / time-window multi-filter) |
| `GET/POST /api/v1/alerts/channels` | alert channel CRUD |
| `POST   /api/v1/alerts/channels/{id}/test` | send a test alert |
| `GET    /api/v1/alerts/events` | paged alert events |

Full proto definitions in `server/api/openapi/v1/*.proto`.

---

## Development Workflow

### Repository Layout

```
secr/
├── Makefile                       # top-level orchestration
├── README.md                      # 中文
├── README-en.md                   # English
├── docs/                          # design docs & test cases
│   ├── 00-需求设计初始文档.md
│   ├── 01-服务设计文档.md
│   ├── 02-交互设计文档.md
│   ├── 03-需求拆分文档.md
│   ├── 04-全量测试用例.md
│   └── agent-websocket.md
│
├── server/                        # server side (Go)
│   ├── api/
│   │   ├── agent/v1/              # agent-facing proto (Register/Heartbeat/Subscribe/Report)
│   │   ├── openapi/v1/            # external proto (nodes / tasks / config / alerts / audit)
│   │   └── gen/                   # protoc-generated Go code
│   ├── cmd/server/                # main + webdist (go:embed SPA)
│   ├── configs/server.yaml
│   └── internal/
│       ├── audit/                 # audit action/target constants + Recorder
│       ├── biz/                   # business layer (with unit tests)
│       │   ├── node.go / scheduler.go / task.go
│       │   ├── config.go          # global config
│       │   ├── callback.go        # terminal callback delivery (exponential backoff)
│       │   └── alert.go           # alert channels & triggers
│       ├── conf/                  # config loader
│       ├── data/                  # GORM models + repos
│       ├── i18n/                  # i18n (with unit tests)
│       ├── server/                # HTTP / gRPC server wiring, SPA routes, Sweeper
│       └── service/               # application service (DTOs & orchestration)
│
├── agent/                         # node agent (Go)
│   ├── cmd/agent/                 # main + subscribeLoop (gRPC stream task dispatch)
│   ├── configs/agent.yaml
│   └── internal/
│       ├── client/                # gRPC client wrapper (Register / Heartbeat / Subscribe / Report)
│       ├── collector/             # CPU / Mem / load probe
│       ├── config/                # config loader
│       ├── executor/              # sh -c subprocess (own pgid + ulimit + tail log)
│       ├── storage/               # task log to disk + OSS archive
│       └── ws/                    # reverse-channel WebSocket server
│
├── web/                           # console (React 18 + AntD + TS)
│   ├── package.json / vite.config.ts
│   └── src/
│       ├── App.tsx                # five menus: Nodes / Tasks / Alerts / Audit / Config
│       ├── api/                   # same origin & port as server
│       ├── i18n/                  # zh-CN / en-US
│       └── pages/
│
├── dev/                           # local integration test sandbox
│   ├── configs/                   # test templates (checked in)
│   ├── logs/                      # generated at runtime (.gitignore)
│   ├── data/                      # test SQLite DB
│   └── agent-state-*.json
│
├── scripts/                       # smoke scripts
│   └── test/                      # m2 / m3 / m4 ... per-milestone scenario chains
│
└── bin/                           # make build artifacts
    ├── secr-server
    └── secr-agent
```

### Makefile Targets

```bash
make help          # list all targets
```

| Target | Description |
|---|---|
| `make build` | One-stop: web → server (embed SPA) → agent; artifacts in `./bin/` |
| `make web` | Frontend only: `vite build` → `web/dist/` → synced to `server/cmd/server/webdist/` (for `go:embed`) |
| `make server` | Backend only: `go vet` + `go build`; artifact `bin/secr-server` |
| `make agent` | Agent only: artifact `bin/secr-agent` |
| `make fmt` / `make vet` | run `gofmt -w` / `go vet` across server + agent |
| `make run-server` / `make run-agent` | foreground single process (uses each module's default yaml under `configs/`) |
| `make test` | bring up 1 server + 3 agents cluster (sandbox at `dev/`) |
| `make test-status` | tabular view of cluster processes + `:8080` health probe |
| `make test-logs` | live tail of `dev/logs/*.log` |
| `make test-stop` | stop cluster (keep DB / logs for inspection) |
| `make test-clean` | reset sandbox: stop processes + remove everything under `dev/` except `configs/` |
| `make clean` | clean `./bin/` + `web/dist/` + `server/cmd/server/webdist/*` (leaves `dev/` alone) |

### Local Dev Workflows

**Scenario A: backend logic only (frontend untouched)**

```bash
make build              # initial build
make test               # bring up cluster, verify wiring

# edit server/internal/biz/xxx.go
cd server && go test ./internal/biz/... -run TestXxx -count=1 -v

make server             # rebuild backend
make test-stop && make test    # restart cluster to verify
```

**Scenario B: frontend dev (with backend cluster running)**

```bash
# Terminal A: bring up backend cluster
make build && make test

# Terminal B: frontend dev server (HMR + proxy to :8080)
cd web && npm install && npm run dev
# browse http://localhost:5173
```

`vite.config.ts` already proxies `/api/*` to `127.0.0.1:8080` in dev mode, so frontend edits take effect instantly.

**Scenario C: agent dev**

```bash
# edit agent/internal/executor/runner.go etc.

make agent              # rebuild agent
# restart one fake agent only, leaving server alone
kill `cat dev/logs/agent-2.pid` && rm dev/logs/agent-2.pid
cd dev && nohup ../bin/secr-agent -config configs/agent-2.yaml \
  >> logs/agent-2.log 2>&1 & echo $! > logs/agent-2.pid

make test-status
```

**Scenario D: fully manual start (no Makefile)**

```bash
# Server
cd server && go run ./cmd/server -config configs/server.yaml

# Web (dev mode)
cd web && npm install && npm run dev

# Agent
cd agent && go run ./cmd/agent -config configs/agent.yaml

# Agent (simulate multiple nodes)
cd agent && go run ./cmd/agent -config configs/agent.yaml \
  -fake-ip 10.0.0.101 -fake-hostname mock-host-1 -state ./agent-state-1.json
```

### Unit Tests & Smoke Cases

**Unit tests** (80+ on the server side, covering biz / data / i18n / scheduler / callback / alert / config):

```bash
cd server && go test ./... -count=1
cd server && go test ./internal/biz/... -run TestCallback -v   # single case
cd server && go test ./... -cover                              # with coverage
```

**Integration smoke** (scripts chaining multiple API scenarios, verifying end-to-end behavior):

```bash
ls scripts/test/        # m2_*.sh / m3_*.sh / m4_*.sh ...
bash scripts/test/m4_smoke_test.sh    # e.g. M4 full smoke
```

Representative coverage:

- Global config `GET/PUT` with max/min mutual-exclusion validation
- Alert channel creation + `TestSend`
- Task terminal callback (Bearer auth + payload validation + retry-on-failure)
- A failing task also triggers `task.failed` alert event persistence
- Invalid `callback_url` rejection (i18n-key validation)
- Audit multi-dimensional filtering
- Node offline triggers `node.offline` alert

### Proto & Code Generation

After adding/modifying a `.proto`, in `server/`:

```bash
cd server
buf generate         # or protoc — refer to the proto target inside server/Makefile
```

Generated Go code lands in `server/api/gen/`; the business layer must not hand-edit this directory.

### Coding Standards

| Dimension | Requirement |
|---|---|
| Go formatting | `make fmt`; must be clean before commit |
| Go static check | `make vet`; no new warnings before commit |
| Error messages | User-facing errors MUST go through `internal/i18n` as i18n keys; no hardcoded Chinese/English strings |
| SQL injection | 100% GORM parameter binding / placeholders; dynamic columns/sorting MUST use a whitelist |
| Auth | All `/api/v1/*` require Bearer / Session by default; new endpoints must declare it explicitly at the service layer |
| Audit | Every write operation MUST call `audit.Recorder` to write to `audit_logs` |
| Config changes | Adjustments to `policy.*` defaults MUST be synced into `docs/01-服务设计文档.md` |
| Agent task execution | Subprocesses MUST set `SysProcAttr.Setpgid: true`; timeout / cancel MUST `kill(-pgid)` the whole group |

---

## Milestones & Documents

Full design documents:

- [00 Requirements (initial)](docs/00-需求设计初始文档.md)
- [01 Service Design](docs/01-服务设计文档.md)
- [02 Interaction Design](docs/02-交互设计文档.md)
- [03 Requirements Breakdown](docs/03-需求拆分文档.md)
- [04 Full Test Cases](docs/04-全量测试用例.md)
- [Agent WebSocket Protocol](docs/agent-websocket.md)

### Milestone Progress

#### Foundation (M1 – M4)

| Version | Status | Source doc section | Key deliverables |
|---|---|---|---|
| **M1** Skeleton | ✅ | Background 1–4 / Business Model 1 | Server (Kratos: HTTP + gRPC dual stack) / Agent (Go) skeletons; auto-registration, heartbeat keep-alive, node listing |
| **M2** Resources & Scheduling | ✅ | Background 2; per-node task resource limits | CPU / Mem / load probing; scheduler (resource threshold max/min mutually exclusive + heartbeat-freshness weighting); console node list / disable |
| **M3** Task Execution | ✅ | Business Model 3, 4; node resource limits 1–2 | Task / task-group dispatch template, `sh -c` + isolated pgid subprocess group, `ulimit -v` memory limit, stdout/stderr tail-buffer + disk persistence, task terminal/progress reporting |
| **M4** Platformization | ✅ | Business Model 7–10; Tech Choices 5, 6 | Global config (node report interval / resource threshold / offline-after time), terminal callback (HTTP POST + Bearer/Basic + exponential backoff), alert center (SMTP + WeCom, dispatched only to enabled channels), full audit, dual SQLite / MySQL driver, server i18n (zh-CN / en-US) |

#### Platform Enhancements (M5) — corresponds to "# Additional requirements"

| # | Requirement | Status | Notes |
|---|---|---|---|
| 5.1 | Frontend log viewer supports keyword filter; default shows latest 200 lines; ERROR lines highlighted in red | ✅ | task log page |
| 5.2 | Task registration supports `metadata` (≤2048B, globally tunable) and dispatches it together | ✅ | upper bound from global config |
| 5.3 | Audit log displayed in the current language uniformly | ✅ | frontend/backend i18n linkage |
| 5.4 | Login and third-party access (Agent excluded) require auth; console AuthKey management (add/del/enable/disable) | ✅ | new AuthKey page on the console |
| 5.5 | API docs add gRPC protobuf exports | ✅ | `server/api/openapi/v1/*.proto` published externally |
| 5.6 | Failed-task callback / alerts carry key fields from metadata, with `$name` → `metadata.name` mapping | ✅ | missing fields are skipped |
| 5.8 | Task list adds a "Bound task group" column; show the group name underneath when bound | ✅ | — |
| 5.9 | Log viewer supports download management: frontend specifies file name → Agent uploads to MinIO / COS; one-click download or get download URL | ✅ | object-storage connection info is centrally dispatched via server global config |
| 5.10 | Cluster mgmt supports active Agent installation: SSH info dialog → background async; "Cluster task management" menu tracks progress | ✅ | closing the dialog does not interrupt backend execution |
| 5.11 | In addition to "Enabled / Disabled", node status adds an independent "Online / Offline" dimension | ✅ | state machine: Pending / Enabled / Disabled / Offline |
| 5.12 | Full alert test cases (SMTP uses `scripts/test_env/163_smtp.txt`, not committed) | ✅ | test scripts complete |

#### Protocol Refactor (M6) — corresponds to "# Dispatch config changes" + "PR-Subscribe refactor note"

| # | Content | Status |
|---|---|---|
| 6.1 | `HeartbeatResp` removes `tasks` / `agent_config` fields and locks old tags with `reserved` | ✅ |
| 6.2 | Task and config dispatch unified onto `rpc Subscribe(SubscribeReq) returns (stream PushMessage)` | ✅ |
| 6.3 | Node initial state is Disabled; only marked Enabled after the Subscribe stream is established; stream broken → `MarkOffline` | ✅ |
| 6.4 | Scheduling path: `TaskUsecase` → `dispatcher.NotifyNode` → `TaskFetcher` (CAS scheduled→running) → `hub.PushTask`; offline nodes are not re-pushed — they retry on reconnect | ✅ |
| 6.5 | Config broadcast: `GlobalConfigUsecase.Update` → `BroadcastConfig`; first config pushed immediately when Subscribe is established | ✅ |
| 6.6 | Agent-side `subscribeLoop` + exponential backoff reconnect; `mgr.Has(taskID)` guards against duplicate dispatch | ✅ |
| 6.7 | End-to-end verification (`scripts/test/11_agent_lifecycle.sh` 6/6 PASS) | ✅ |

#### Metadata & Callback Refactor (M7) — corresponds to "# New global config items" + "# Callback method change" + "# Fix callback config issues"

| # | Content | Status |
|---|---|---|
| 7.1 | Agent config adds "per-task metadata storage path", default `/data/secr/task/metadata/{namespace_id}/{task_id}/metadata.json` | ✅ |
| 7.2 | When the agent reports status, it re-reads the metadata file and reports the merged-overwritten result | ✅ |
| 7.3 | Remove `/api/v1/tasks/with-callback`; everything goes through `server/api/openapi/v1/task.proto` | ✅ |
| 7.4 | New "callback method management module" (`task_callback_hooks` table; CRUD + delete confirmation + cascading task binding cleanup) | ✅ |
| 7.5 | Callback storage: config → `pretty_json` → hash; hit hash reuses the existing id | ✅ |
| 7.6 | `task` ↔ `task_callback_hooks` many-to-many bridge table; callbacks have their own name | ✅ |
| 7.7 | Callback module owns its proto: `server/api/openapi/v1/callback.proto`; `CreateTaskReq` now carries `repeated CallbackConfig` with `oneof config { CallbackMySQL \| CallbackHttpPost }` | ✅ |
| 7.8 | Frontend adds "Callbacks" entry in the left nav; task creation supports searching by name or directly attaching a callback | ✅ |
| 7.9 | Callback config gains `max_retry_num` / `retry_interval_millisecond` inputs; falls back to server global config when unset (default 2 / 5000ms) | ✅ |
| 7.10 | Callback creation page adds a collapsible "View callback payload sample" panel showing `biz.CallbackPayload` fields; MySQL callback config provides the same referenceable-fields panel | ✅ |

#### UX Closure (M8)

| # | Requirement | Owner | Status | Notes |
|---|---|---|---|---|
| 8.1 | AuthKey page supports one-click copy of a cURL test command | Frontend | ✅ | Follows the "plaintext only visible at creation" security design with two entry points only: ① the top "Copy cURL" uses the currently adopted Auth Key to compose `GET /api/v1/nodes` (falls back to `<YOUR_AUTH_KEY>` placeholder when no session key); ② the one-time plaintext dialog gains a "Copy cURL (with full Key)" button — the only moment the plaintext is available, served as a directly executable command. List rows no longer expose any plaintext-related action; Host is taken from `window.location.origin` |
| 8.2 | All frontend delete / task-cancel / task-group-cancel actions require a confirm-twice flow | Frontend | ✅ | Extracted `components/ConfirmAction.tsx` (`confirmAction` + `StrongConfirmModal`); TaskList draft-delete / task-cancel adopt the unified modal |
| 8.3 | "Bulk clean" on the task page — multi-select cleanup by status | Full-stack | ✅ | ① only cleans standalone tasks with group_id=0; ② dialog with multi-select statuses + cascade-to-task_runs flag; ③ confirm-twice before submit. RPC: `POST /api/v1/tasks/bulk_clean` (biz `TaskUsecase.BulkClean`, aggregated audit + hook binding cascade cleanup) |
| 8.4 | Audit log and alerts gain a global on/off switch | Full-stack | ✅ | `GlobalConfig.audit_enabled` / `alert_enabled` default to true; the audit sub-package breaks the cycle via a `SwitchProvider` interface + post-wire setter injection, and `AlertUsecase.Trigger` / `audit.Recorder.Record` short-circuit at the top |
| 8.5 | Alert channel config — secure encrypted transport | Backend | ✅ | Adopts an "API-boundary masking + placeholder backfill" approach (`service/alert_mask.go`): `ListChannels` replaces smtp.password / wecombot.hook_url with `••••••`; `UpdateChannel` uses `MergeChannelConfigSecret` to backfill placeholders from the DB value, and the frontend form shows a matching hint |

#### Advanced Capabilities (M9) — upcoming

| # | Requirement | Owner | Status | Notes |
|---|---|---|---|---|
| 9.1 | Task management supports uploading execution scripts | Backend | 🚧 | Task create/edit pages accept direct upload of script files (Shell / Python / Java etc.); Server archives them, and dispatches alongside the task to the target Agent's working directory, where the Agent runs them per the configured command template; must validate file size & type, and hash-dedup script contents |
| 9.2 | Cross-service WebSocket connection mutual auth | Backend | 🚧 | `data.GlobalConfigRepo.GetWsToken()` is currently a no-op; need to wire Server ↔ Agent WS Token consistency |
| 9.3 | Ship this service as an MCP Server with companion Skills | Backend | 🚧 | ① Expose Secr as an MCP Server based on the [Model Context Protocol](https://modelcontextprotocol.io), wrapping nodes / tasks / config / alerts / audit into MCP Tools callable from Claude / Cursor / CodeBuddy etc.; ② Curate official Skill packs around typical ops scenarios (task orchestration, fault diagnosis, alert handling), decoupled-but-reusing the MCP Tools; ③ Console provides a Skill marketplace page with browsing, versioning, and one-click install-to-local-client |
| 9.4 | Plug in AI management capabilities | Backend | 🚧 | Introduce an AI ops assistant: ① natural-language task creation / scheduling; ② root-cause summaries for node anomalies and task failures; ③ intelligent alert event aggregation & remediation suggestions; ④ conversational entry in the console, calling pluggable LLM Providers (OpenAI / in-house models), with credentials & quota centrally managed via global config. Recommended to start after 9.3 lands, to reuse the MCP Tool surface |
| 9.5 | Test-script OpenAPI contract fix | Test | 🚧 | `scripts/test/_lib.sh::api()` omits `Content-Type` / `-d` on empty body, causing `POST /api/v1/tasks/{id}/submit`, `/cancel`, `/bulk_clean` and other `body: "*"` endpoints to receive empty requests and return 400 / 301; need to default to `{}` body + `Content-Type: application/json` on POST/PUT, and re-run `05_task_basic.sh` and friends |
| 9.6 | Frontend interaction E2E automation | Test | 🚧 | M8.1 (AuthKey copy-cURL), M8.2 (delete / cancel double-confirm modal), M8.5 (alert-channel secret masking & placeholder backfill) currently only exist at the code layer with manual smoke testing; need click-level regression. Suggest introducing Playwright / Cypress and chaining them into `scripts/test/` |

---
