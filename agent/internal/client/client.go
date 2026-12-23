// Package client 与 Server 通信的 gRPC 客户端。
//
// # 通信契约
//
// 自 Step 3 起，Agent 上行通道（Register / FinishEnvCheck / Heartbeat / ReportTask）
// 全部走 **gRPC**，与 server 端 *kgrpc.Server 直连。
// 字段定义来自 server 仓库的 github.com/secr/server/api/gen/agent/v1（agentpb 包，
// 由 api/agent/v1/agent.proto 通过 protoc-gen-go / protoc-gen-go-grpc 生成），通过
// go.mod replace 指向 ../server 实现源码级共享，避免 server 与 agent 各持一份
// struct 静默漂移的历史问题。
//
// 字段命名一律 proto camelCase（NodeId / Ip / Cpu / RunId / WsPort / OssEnabled ...），
// gRPC wire 编码由 protobuf 自动完成；与 HTTP+JSON 路径相比省去了 codec / 路由层，
// 错误模型直接走 grpc.Status + kratos errors.FromError。
//
// # 连接策略
//
//   - grpc.Dial 默认采用 grpc.WithBlock=false，连接惰性建立；首次 RPC 时才真正握手。
//   - DialOption 走 insecure（plaintext），与 server 端 :9090 监听 plaintext 对齐；
//     若未来要走 mTLS，再增加 cfg.Server.GrpcTLS / CA 证书选项。
//   - Close 在 main 进程退出时由 defer 调用；运行期连接由 grpc-go 内部自动重连。
//
// 本文件仅保留：
//   - gRPC 客户端封装（target / 超时 / 连接生命周期）
//   - 4 个上行接口（Register / FinishEnvCheck / Heartbeat / ReportTask）
//   - 历史命名 alias（RegisterReq → agentpb.RegisterReq 等），保持 main.go 调用面对类型名稳定
//
// 字段需要扩展时，请先改 server/api/agent/v1/agent.proto 重新 protoc 再使用。
package client

import (
	"context"
	"fmt"
	"time"

	agentpb "github.com/secr/server/api/gen/agent/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// 默认 RPC 超时（单次 unary call）。
// Heartbeat 调用方通常会再叠一层 ctx WithTimeout，这里只是兜底。
const defaultRPCTimeout = 10 * time.Second

// Client Agent 上行 gRPC 客户端。
//
// 字段说明：
//   - target：grpc.Dial 的目标（host:port，不含 scheme）
//   - conn：底层连接，main 进程退出时 Close
//   - cli：proto 生成的 stub
type Client struct {
	target string
	conn   *grpc.ClientConn
	cli    agentpb.AgentServiceClient
}

// HTTPClient 历史命名 alias，保持 main.go 与其它调用方升级时的最小改动面。
// 名字保留 "HTTP" 仅是历史包袱，实际承载已是 gRPC（见 New 实现）。
//
// Deprecated: 新代码请直接用 *Client。该 alias 仅在 Step 3 迁移期保留。
type HTTPClient = Client

// New 构造一个 gRPC 客户端。
//
// 参数 grpcAddr 接受形如 "127.0.0.1:9090" 的 host:port 字符串；不应再带 http/https
// scheme（旧版 yaml 习惯写 base_url: http://... 已下线，由 config.applyDefaults 兜底为
// 127.0.0.1:9090）。
//
// 错误处理：grpc.NewClient 现行 API（grpc-go ≥ 1.63）不再阻塞建立 TCP，
// 仅做参数校验；任何后续 unary call 失败都会在 RPC 层返回 status.Error。
func New(grpcAddr string) *Client {
	conn, err := grpc.NewClient(
		grpcAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		// 仅参数错误才会到这里（如 target 解析失败）。返回一个 cli=nil 的占位 Client，
		// 让首次 RPC 调用以 panic 形式暴露问题，避免 main 启动期吃掉错误。
		// 调用方应在生产环境对返回值再做一次健壮性兜底（main 当前以 fail-fast 为先）。
		panic(fmt.Errorf("grpc.NewClient(%q): %w", grpcAddr, err))
	}
	return &Client{
		target: grpcAddr,
		conn:   conn,
		cli:    agentpb.NewAgentServiceClient(conn),
	}
}

// Close 关闭 gRPC 连接。建议在 main 退出前 defer 调用。
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// Target 返回当前连接的目标地址（用于日志展示）。
func (c *Client) Target() string {
	if c == nil {
		return ""
	}
	return c.target
}

// =============================================================================
// DTO 全部 alias 自 agentpb（server/api/gen/agent/v1）。
//
// alias 的目的仅是为了让 main.go / runtimeState 用 client.X 这样更短的名字；
// 新代码也允许直接用 agentpb.* 类型。
// =============================================================================

type (
	RegisterReq        = agentpb.RegisterReq
	RegisterResp       = agentpb.RegisterResp
	EnvCheckReq        = agentpb.EnvCheckReq
	HeartbeatReq       = agentpb.HeartbeatReq
	HeartbeatResp      = agentpb.HeartbeatResp
	CPUInfo            = agentpb.CPUInfo
	MemInfo            = agentpb.MemInfo
	DiskInfo           = agentpb.DiskInfo
	TopProcess         = agentpb.TopProcess
	TopProcessesGroup  = agentpb.TopProcessesGroup
	RunningTask        = agentpb.RunningTask
	TaskDispatch       = agentpb.TaskDispatch
	AgentRuntimeConfig = agentpb.AgentRuntimeConfig
	TaskReportReq      = agentpb.TaskReportReq
	PushMessage        = agentpb.PushMessage
	TaskControl        = agentpb.TaskControl
)

// =========== Methods =============
//
// 所有方法都直接转发到 stub；不再做 JSON 编解码与错误码解析（gRPC 自带）。
// 调用方传入的 ctx 决定单次 RPC 超时；ctx 没设置截止时间时由 withDefaultTimeout 兜底。

// Register 注册节点（首次启动时调用）。
func (c *Client) Register(ctx context.Context, req *RegisterReq) (*RegisterResp, error) {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	return c.cli.Register(ctx, req)
}

// FinishEnvCheck 上报环境检查结果。
func (c *Client) FinishEnvCheck(ctx context.Context, req *EnvCheckReq) error {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	_, err := c.cli.FinishEnvCheck(ctx, req)
	return err
}

// Heartbeat 周期上报。
//
// PR-Subscribe（本次改造）：HeartbeatResp 已不再回带 agent_config / tasks；
// 这两路下发改由 Subscribe（server-streaming）承担。Heartbeat 仅用于上报指标 +
// 拉取 interval。
func (c *Client) Heartbeat(ctx context.Context, req *HeartbeatReq) (*HeartbeatResp, error) {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	return c.cli.Heartbeat(ctx, req)
}

// Subscribe 建立 server-streaming 长连接，接收 server 主动下发的 PushMessage
// （type=config | type=task）。返回的 stream 客户端在 ctx 取消或 server EOF 时
// 由 grpc-go 自动关闭。
//
// 注意：此方法与 unary RPC 行为不同——不应叠加 withDefaultTimeout，调用方需要
// 用一个长生命周期 ctx（一般绑定 main 的 ctx）让流可以一直存活。
func (c *Client) Subscribe(ctx context.Context, nodeID string) (agentpb.AgentService_SubscribeClient, error) {
	return c.cli.Subscribe(ctx, &agentpb.SubscribeReq{NodeId: nodeID})
}

// ReportTask 上报任务执行结果（含 stdout/stderr 尾部 + 落盘路径）。
func (c *Client) ReportTask(ctx context.Context, req *TaskReportReq) error {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	_, err := c.cli.ReportTask(ctx, req)
	return err
}

// withDefaultTimeout 当传入 ctx 没有 deadline 时，叠加默认超时；
// 已经有 deadline 时返回 noop cancel，避免缩短调用方意图。
func withDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, defaultRPCTimeout)
}
