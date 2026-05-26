package ws

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.uber.org/zap"
)

// 默认单次 read_file 最大字节数（16MB）。任务日志通常远小于此值；
// 即使超过，也优先按上限返回 error 提示调用方分片读取（未来扩展）。
const defaultReadFileMaxBytes int64 = 16 * 1024 * 1024

// handleReadFile 一次性读取整个文件并以 base64 编码返回。
//
// 安全性：
//   - 拒绝任何路径包含 ".." 的请求（路径穿越保护）。
//   - 不展开 symlink；调用方应保证 path 是受控目录下的文件。
//
// 流程：
//   1. open + stat
//   2. 文件大小超过上限 -> 立即写 error 并返回
//   3. ReadAll -> base64 -> 单帧 file_data
//   4. 写 file_eof（带 size）后返回
func handleReadFile(ctx context.Context, conn *websocket.Conn, payload ReadFilePayload, log *zap.Logger) {
	cleanPath := filepath.Clean(payload.Path)
	if strings.Contains(cleanPath, "..") {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "path traversal not allowed"})
		return
	}
	maxBytes := payload.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultReadFileMaxBytes
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "open file failed: " + err.Error()})
		return
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "stat failed: " + err.Error()})
		return
	}
	if stat.Size() > maxBytes {
		_ = wsjson.Write(ctx, conn, WSOutput{
			Type: "error",
			Data: "file too large; please increase max_bytes or use chunked download",
		})
		return
	}

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "read failed: " + err.Error()})
		return
	}
	if int64(len(data)) > maxBytes {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "file too large"})
		return
	}

	encoded := base64.StdEncoding.EncodeToString(data)
	if err := wsjson.Write(ctx, conn, WSOutput{Type: "file_data", Data: encoded, Size: int64(len(data))}); err != nil {
		log.Debug("ws write file_data failed", zap.Error(err))
		return
	}
	_ = wsjson.Write(ctx, conn, WSOutput{Type: "file_eof", Size: int64(len(data))})
}
