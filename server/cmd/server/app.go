// Copyright (c) Secr.
//
// app.go — 顶层应用容器 + 几个 wire 用 provider。
//
// App 聚合了 main 启动后需要的运行时句柄：
//   - Kratos：合并了 HTTP（:8080，业务 API）+ gRPC（:9090，agent 上行 + 业务 gRPC）
//     的统一 kratos 应用；调 Kratos.Run() 即同时启动两个 transport。
//   - Sweeper：周期性扫描节点心跳超时并标记 offline 的后台 goroutine。
//   - Static：前端静态资源 HTTP 服务（独立 http.Server，监听 cfg.Server.WebAddr）。
//     可为 nil（cfg.Server.WebAddr / WebDir 任一为空时跳过装配）。
//
// 设计要点：
//   - 把 kratos / static / sweeper 三类生命周期句柄统一收纳，让 main.go 只需
//     `app.Sweeper.Start(ctx)` + `app.Kratos.Run()` + `app.Static.ListenAndServe()`，
//     彻底摆脱旧版到处穿插依赖的散装装配。
//   - Static 直接走标准库 http.FileServer 即可，不参与 kratos middleware 链；
//     /api/* 与 /agent/* 由 kratos 在 :8080 接管。
package main

import (
	iofs "io/fs"
	"net/http"
	stdhttp "net/http"
	"os"
	stdpath "path"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v2"
	klog "github.com/go-kratos/kratos/v2/log"
	kgrpc "github.com/go-kratos/kratos/v2/transport/grpc"
	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"go.uber.org/zap"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/server/agentsrv"
	"github.com/secr/server/internal/server/openapisrv"
	"github.com/secr/server/internal/service"
)

// init：把 BuildStaticHandler 注入 openapisrv，使 kratos HTTP server 在
// 装配阶段就能把前端静态资源挂到 NotFoundHandler，实现前后端同源同端口。
//
// 解耦动机：openapisrv 不直接 import cmd/server，避免循环依赖；
// 走运行时变量注入即可。
func init() {
	openapisrv.StaticHandlerProvider = BuildStaticHandler
}

// App 聚合 main 需要 hold 住的运行时容器。
//
// 字段顺序与生命周期一致：先 Sweeper（goroutine）→ Kratos（双 transport）→
// Static（独立 stdhttp.Server）。
//
// GCUC 暴露 GlobalConfigUsecase 给 main 启动期使用：完成全量 SeedIfAbsent 与
// 局部字段 backfill（如 EnsureCallbackDefaults），把 yaml 默认值同步到 DB 单例。
type App struct {
	Kratos  *kratos.App
	Sweeper *service.SweeperNodeService
	Static  *stdhttp.Server
	GCUC    *biz.GlobalConfigUsecase
}

// staticSrv 兼容旧 main.go 中 `if staticSrv != nil` 形态：
// 实际 main.go 使用的是 app.Static；此处保留 nil 占位，使旧代码可编译，
// 待 main.go 迁移到 app.Static 后即可删除。
var staticSrv *stdhttp.Server

// provideKratosApp 把 *khttp.Server 与 *kgrpc.Server 装配成 kratos.App。
//
// 两个 transport 并行启动，关闭信号也同步传递；middleware 已在各自 Provide* 中挂好。
// AgentRegister / OpenApiRegister 都是"副作用 provider"——构造时立刻把 handler
// 注册到对应 server，再把 server 包进 kratos.App 即可。
func provideKratosApp(
	httpSrv *khttp.Server,
	grpcSrv *kgrpc.Server,
	_ *agentsrv.AgentServer, // 仅为强制 wire 调用 NewAgentRegister 副作用
	logger *zap.Logger,
) *kratos.App {
	return kratos.New(
		kratos.Name("secr-server"),
		kratos.Logger(kratosZapAdapter{l: logger}),
		kratos.Server(httpSrv, grpcSrv),
	)
}

// kratosZapAdapter 把 zap.Logger 适配为 kratos log.Logger 接口；只支持 INFO 以上。
type kratosZapAdapter struct{ l *zap.Logger }

// Log 实现 log.Logger.Log；忽略 keyvals 中的 level 键，统一以 Info 输出。
func (k kratosZapAdapter) Log(_ klog.Level, keyvals ...any) error {
	if len(keyvals) == 0 {
		return nil
	}
	// 简化处理：偶数 keyvals 视为 k/v 对，奇数则原样拼接为 message。
	var msg strings.Builder
	for i := 0; i < len(keyvals); i += 2 {
		if i > 0 {
			msg.WriteString(" ")
		}
		msg.WriteString(toStringLog(keyvals[i]))
		if i+1 < len(keyvals) {
			msg.WriteString("=")
			msg.WriteString(toStringLog(keyvals[i+1]))
		}
	}
	k.l.Info(msg.String())
	return nil
}

func toStringLog(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case error:
		return x.Error()
	default:
		return ""
	}
}

// provideSweeper 派生 disableAfterSec int 给 NewSweeperNodeService。
//
// 来源：cfg.Policy.Cluster.NodeDisableAfterSeconds；≤0 时 service 自身兜底 60s。
func provideSweeperDisableSec(cfg *conf.Config) int {
	return cfg.Policy.Cluster.NodeDisableAfterSeconds
}

// BuildStaticHandler 构造"静态资源 + SPA history fallback" handler。
//
// 双源策略（优先级从高到低）：
//  1. dir 非空 → 磁盘 FileServer（开发模式 `web_dir: ../web/dist`，热改前端无需重 build server）
//  2. dir 为空但 embed 内有 SPA 产物（`make build` 产物）→ 走 //go:embed 嵌入 FS，
//     实现\"单二进制部署\"，无需随包附带 web/dist 目录
//  3. 两者皆无 → 返回 nil，纯 API 模式（调用方自行跳过装配）
//
// 行为细节（两种模式一致）：
//   - 仅 GET/HEAD 走 SPA fallback；其余方法直接交给 FileServer（让其返回 405）。
//   - 真实存在的静态文件（含 /assets/* 哈希资源）直接 FileServer 流式返回；
//   - 其它路径统一回退 index.html，让前端路由（/login、/dashboard 等）接管。
//
// 该 handler 既被 provideStaticServer 复用为独立 :8081 server，
// 也被 ProvideHttpServer 复用为 kratos HTTP（:8080）的 NotFoundHandler，
// 实现"前端页面 + 后端 API 同源同端口"。
func BuildStaticHandler(dir string) stdhttp.Handler {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		return buildDiskStaticHandler(dir)
	}
	if hasEmbeddedWeb() {
		return buildEmbedStaticHandler()
	}
	return nil
}

// buildDiskStaticHandler 磁盘 FileServer + SPA fallback。
func buildDiskStaticHandler(dir string) stdhttp.Handler {
	fs := stdhttp.FileServer(stdhttp.Dir(dir))
	indexPath := strings.TrimRight(dir, "/") + "/index.html"
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if r.Method != stdhttp.MethodGet && r.Method != stdhttp.MethodHead {
			fs.ServeHTTP(w, r)
			return
		}
		clean := stdpath.Clean(r.URL.Path)
		full := stdpath.Join(dir, clean)
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		stdhttp.ServeFile(w, r, indexPath)
	})
}

// buildEmbedStaticHandler 基于 //go:embed FS 的 FileServer + SPA fallback。
//
// 与磁盘版唯一差异：index.html 通过 fs.ReadFile + w.Write 回退，
// 因为 stdhttp.ServeFile 不接受 fs.FS 路径。
func buildEmbedStaticHandler() stdhttp.Handler {
	sub, err := webDistSub()
	if err != nil {
		return nil
	}
	fileSrv := stdhttp.FileServer(stdhttp.FS(sub))
	indexBytes, _ := iofs.ReadFile(sub, "index.html")
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if r.Method != stdhttp.MethodGet && r.Method != stdhttp.MethodHead {
			fileSrv.ServeHTTP(w, r)
			return
		}
		clean := strings.TrimPrefix(stdpath.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			writeIndex(w, indexBytes)
			return
		}
		if _, err := iofs.Stat(sub, clean); err == nil {
			fileSrv.ServeHTTP(w, r)
			return
		}
		writeIndex(w, indexBytes)
	})
}

// writeIndex 写回 SPA 入口 HTML，无 index 时返回 404。
func writeIndex(w stdhttp.ResponseWriter, indexBytes []byte) {
	if len(indexBytes) == 0 {
		stdhttp.Error(w, "index.html not embedded", stdhttp.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexBytes)
}

// provideStaticServer 装配前端静态资源 HTTP 服务（可选，独立端口）。
//
// 任一 WebAddr / WebDir 为空时返回 nil；main.go 应判 nil 后跳过启停。
// 当 WebAddr 留空、WebDir 非空时：本函数返回 nil，但 ProvideHttpServer 仍会
// 把同一份静态 handler 挂到 kratos HTTP（:8080）的 NotFoundHandler 上 ——
// 即"前后端合并到 :8080 单端口"模式。
func provideStaticServer(cfg *conf.Config) *stdhttp.Server {
	if cfg == nil || strings.TrimSpace(cfg.Server.WebAddr) == "" ||
		strings.TrimSpace(cfg.Server.WebDir) == "" {
		return nil
	}
	h := BuildStaticHandler(cfg.Server.WebDir)
	if h == nil {
		return nil
	}
	mux := stdhttp.NewServeMux()
	mux.Handle("/", h)
	return &http.Server{
		Addr:              cfg.Server.WebAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
}
