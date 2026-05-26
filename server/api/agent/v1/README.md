# Agent <-> Server 通信契约（agent.proto / agentpb）

本目录承载 Agent ↔ Server 通信契约的 **proto 源**：

| 文件          | 角色                                                                  |
| ------------- | --------------------------------------------------------------------- |
| `agent.proto` | 权威 schema（字段名 / 类型 / 序号 / google.api.http 注解 / RPC 定义） |

Go 代码 **不在本目录手写**——所有传输 DTO 由 `protoc` 生成到 `server/api/gen/agent/v1`，
包名 `agentpb`，server / agent 两侧通过 go.mod replace 共享同一份生成产物。

## 共享方式

- `server` 仓库直接发布 `github.com/secr/server/api/gen/agent/v1` 包（`agentpb`）；
- `agent` 仓库通过 `go.mod` 中的 `replace github.com/secr/server => ../server` 引用同一份。

```
agent/internal/client/client.go
   ↓ import
github.com/secr/server/api/gen/agent/v1 (agentpb)   ← 由 agent.proto 生成的唯一 DTO
   ↑ import
server/internal/service/agent_service.go
server/internal/server/grpcsvc/agent_grpc.go
```

业务代码里 **不允许再单独定义 RegisterReq / HeartbeatReq / TaskDispatch ...** 这类传输 DTO；
若需要扩展字段，**必须先改 `agent.proto`，再 `bash scripts/gen_proto.sh` 重新生成，最后才改业务代码**。

## 字段命名

- proto 字段名一律 `snake_case`（`node_id` / `cpu` / `cpu_limit` / `oss_enabled` / `ws_use_ssl`），
  生成的 Go 结构体字段为 protoc 默认 camelCase（`NodeId` / `Cpu` / `CpuLimit` / `OssEnabled` / `WsUseSsl`）；
- HTTP/JSON 序列化由 server 端注册的 protojson UseProtoNames codec 输出，仍为 snake_case，
  与历史 wire 协议一致；agent 端 `client` 包用 `encoding/json` 走 proto 字段的 json tag，结果同样 snake_case。

## 生成

```sh
bash scripts/gen_proto.sh
```

生成产物落到 `server/api/gen/agent/v1/`：

- `agent.pb.go`（message struct + getter）
- `agent_grpc.pb.go`（gRPC service stub）
- `agent_http.pb.go`（kratos HTTP server 注册函数）

## 字段扩展守则

> **改字段必读**

1. **绝不复用历史 field number**。proto field number 是 wire 兼容的承诺；
   要废弃字段就用 `reserved` 锁死，不要直接挪用编号。
2. **mem/disk 子对象的单位是 GB**；server 持久化时如需字节请显式 `* 1024 * 1024 * 1024`，
   不要在 DTO 里再开一个"字节版"字段（历史教训：双份字段必漂移）。
3. **新字段必须先在 `agent.proto` 落定**（写好注释、字段号、`(google.api.http)` 路径），
   再 `gen_proto.sh` 重生成；反过来手改 `.pb.go` 会被下次生成覆盖。
