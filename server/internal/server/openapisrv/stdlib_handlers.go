// Copyright (c) Secr.
//
// stdlib_handlers.go — 那些 protoc-gen-go-http 不擅长（或不支持）的 HTTP 端点。
//
// kratos 的 HTTP transport 本质上还是 net/http；通过 *khttp.Server.HandleFunc / Handle
// 可以直接挂载任意 stdlib handler。这里集中注册：
//
//   - GET /api/v1/nodes/{id}/ws            WebSocket 反向代理（前端 ↔ Server ↔ Agent）
//   - GET /api/v1/runs/{id}/log/download   流式下载 task_run 的 stdout/stderr
//   - GET /api/v1/docs/proto.zip           proto 文件清单的 zip 包下载
//
// 为什么不放到 proto：
//   - WebSocket 必须返回 101 Switching Protocols，kratos 默认 codec 链会摧毁劫持后的 conn；
//   - 日志下载是任意字节流（可能数百 MB），强行套 proto 反序列化会先 buffer 整段；
//   - zip 下载同理（二进制 + Content-Disposition）。
//
// 这些 handler 不挂 kratos 的 ErrorEncoder，错误直接 http.Error。
//
// 注意：路径参数从 URL Path 中手工解析（{id} 由 kratos 路由匹配后通过 mux.Vars 取不到，
// 因为 stdlib handler 没走 kratos router）—— 所以这里采用 strings 匹配 + 手工 strconv 解析。

package openapisrv

import (
	"archive/zip"
	"io"
	stdhttp "net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/service"
	"go.uber.org/zap"
)

// RegisterStdlibHandlers 把上述三个 stdlib handler 挂到 kratos *khttp.Server。
//
// 必须在 NewOpenApiRegister 之后调用 —— 但顺序其实不重要，kratos 的 mux 接受
// "更精确"的路径优先匹配；当前这些路径与 proto 注册的路径不冲突。
func RegisterStdlibHandlers(
	httpSrv *khttp.Server,
	cfg *conf.Config,
	logger *zap.Logger,
	wsProxy *service.WSProxyService,
	runLog *service.RunLogService,
) {
	// ---- 1) /api/v1/nodes/{id}/ws — WebSocket 反向代理 ----
	//
	// 历史实现用 httpSrv.HandleFunc("/api/v1/nodes/", ...) 注册"前缀路径"，
	// 但 kratos 的 HandleFunc 实质走 gorilla/mux 的精确路径，路径不带占位符时
	// 不会匹配 /api/v1/nodes/2/ws —— 请求会 fallthrough 到 NotFoundHandler
	// （SPA fallback）返回 200 + index.html，导致 WS 升级永远失败。
	//
	// 这里改用 mux 的路径模板 {id:[0-9]+}，精确匹配 /api/v1/nodes/{id}/ws，
	// 不与同前缀的 list/get/enable/disable/ws_toggle/running_tasks 路由冲突。
	httpSrv.HandleFunc("/api/v1/nodes/{id:[0-9]+}/ws", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		path := r.URL.Path
		mid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/nodes/"), "/ws")
		id, err := strconv.ParseInt(mid, 10, 64)
		if err != nil || id <= 0 {
			stdhttp.Error(w, "invalid node id", stdhttp.StatusBadRequest)
			return
		}
		wsProxy.ServeWS(w, r, id)
	})

	// ---- 2) /api/v1/runs/{id}/log/download — 流式日志下载 ----
	//
	// 当前只完成解析阶段：返回 ws_addr + file_path 作为 hint，并用 503 + JSON 提示
	// 前端走 WebSocket 的 read_file 协议直接从 Agent 拉取文件。等后续真有"server 直拉
	// agent 文件流"诉求时再补完整 ws→http 转译。
	httpSrv.HandleFunc("/api/v1/runs/{id:[0-9]+}/log/download", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		path := r.URL.Path
		mid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/runs/"), "/log/download")
		runID, err := strconv.ParseInt(mid, 10, 64)
		if err != nil || runID <= 0 {
			stdhttp.Error(w, "invalid run id", stdhttp.StatusBadRequest)
			return
		}
		stream := r.URL.Query().Get("stream")
		if stream == "" {
			stream = "stdout"
		}
		info, err := runLog.GetRunForLog(r.Context(), runID, stream)
		if err != nil {
			stdhttp.Error(w, err.Error(), stdhttp.StatusNotFound)
			return
		}
		// hint：直接以 text/plain 返回文件位置 + 提示
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Log-Stream", info.Stream)
		w.Header().Set("X-Log-File", info.FilePath)
		w.Header().Set("X-Log-Node", info.NodeID)
		w.WriteHeader(stdhttp.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "log streaming over HTTP is not implemented yet; use WebSocket /api/v1/nodes/{id}/ws with read_file or tail command. ws_addr="+info.WSAddr+" path="+info.FilePath)
	})

	// ---- 3) /api/v1/docs/proto.zip — proto 文件 zip 下载 ----
	httpSrv.HandleFunc("/api/v1/docs/proto.zip", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		root := docsProtoRoot(cfg)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="proto.zip"`)
		zw := zip.NewWriter(w)
		defer func() { _ = zw.Close() }()

		err := filepath.Walk(root, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if info.IsDir() {
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(p), ".proto") {
				return nil
			}
			rel, relErr := filepath.Rel(root, p)
			if relErr != nil {
				rel = filepath.Base(p)
			}
			rel = filepath.ToSlash(rel)
			f, openErr := os.Open(p)
			if openErr != nil {
				return openErr
			}
			defer func() { _ = f.Close() }()
			zfh, zfErr := zw.Create(rel)
			if zfErr != nil {
				return zfErr
			}
			_, copyErr := io.Copy(zfh, f)
			return copyErr
		})
		if err != nil {
			logger.Warn("docs proto.zip walk failed", zap.String("root", root), zap.Error(err))
			// header 可能已发，无法回滚到 500；尽量截断
			return
		}
	})
}
