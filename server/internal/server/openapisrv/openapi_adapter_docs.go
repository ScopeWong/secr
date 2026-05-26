// Copyright (c) Secr.
//
// openapi_adapter_docs.go — DocsService Adapter（proto 文件清单）。
//
// 实现尽量轻量：直接扫描 cfg.Server.ProtoDir（默认 ./server/api）下的 .proto 文件。
// 为了避免循环依赖 cmd/server/docs 包，这里独立实现简单遍历。

package openapisrv

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/conf"
	"go.uber.org/zap"
)

type DocsServiceAdapter struct {
	openapipb.UnimplementedDocsServiceServer
	cfg    *conf.Config
	logger *zap.Logger
}

func NewDocsServiceAdapter(cfg *conf.Config, logger *zap.Logger) *DocsServiceAdapter {
	return &DocsServiceAdapter{cfg: cfg, logger: logger}
}

func (a *DocsServiceAdapter) ListProtoFiles(_ context.Context, _ *openapipb.Empty) (*openapipb.ListProtoFilesResp, error) {
	root := docsProtoRoot(a.cfg)
	files, available := collectProtoFiles(root)
	out := make([]*openapipb.ProtoFile, 0, len(files))
	for _, f := range files {
		out = append(out, &openapipb.ProtoFile{Path: f.Path, Size: f.Size})
	}
	return &openapipb.ListProtoFilesResp{
		List:        out,
		Total:       int32(len(out)),
		Root:        root,
		Available:   available,
		DownloadUrl: "/api/v1/docs/proto.zip",
	}, nil
}

// docsProtoRoot 计算 proto 文件根目录。
//
// 当前 conf.Config 没有 ProtoDir 配置（也不需要让运维去配，proto 路径与代码仓库结构强绑定），
// 直接用工作目录下的 server/api 即可；启动目录不在仓库根时会失败，由 available=false 兜底。
func docsProtoRoot(_ *conf.Config) string {
	// 优先走 server/api（cwd=仓库根）；其次试 ./api（cwd=server/）；都不存在则原样返回，
	// collectProtoFiles 会因 walk 失败把 available 置为 false。
	candidates := []string{"server/api", "api"}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return "server/api"
}

// protoFileEntry collectProtoFiles 的内部条目。
type protoFileEntry struct {
	Path string
	Size int64
}

// collectProtoFiles 简单扫描 root 下所有 .proto 文件，返回相对路径 + 大小。
//
// 内部使用 filepath.Walk —— 只在 DocsServiceAdapter 调用期执行；
// 对单台 server 进程而言成本忽略不计。失败时返回空列表 + available=false。
func collectProtoFiles(root string) ([]protoFileEntry, bool) {
	out := make([]protoFileEntry, 0, 16)
	walkErr := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(p), ".proto") {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			rel = p
		}
		// 统一斜杠，避免 Windows 反斜杠泄漏到前端。
		rel = filepath.ToSlash(rel)
		out = append(out, protoFileEntry{Path: rel, Size: info.Size()})
		return nil
	})
	return out, walkErr == nil
}
