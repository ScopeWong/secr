package ws

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.uber.org/zap"
)

// 默认单次 log_upload 最大字节数（256MB）。日志文件通常远小于此值；
// 超过时直接拒绝，避免 agent 内存被一次性大文件吃光。
const defaultLogUploadMaxBytes int64 = 256 * 1024 * 1024

// 默认 presigned URL 有效期。
const defaultPresignExpiry = time.Hour

// OSSSnapshot 上传日志所需的"瞬时" OSS 配置 + 节点身份。
//
// 字段语义与 server.GlobalConfig.oss_* 对齐；NodeID 来自 agent 注册返回值，
// 用于在 object key 里区分不同节点的日志。
type OSSSnapshot struct {
	Enabled   bool
	Provider  string
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	Prefix    string
	UseSSL    bool
	NodeID    string
}

// OSSConfigProvider 由上层（agent main 中的 runtimeState）实现，
// 让 ws handler 在每次上传时都拿到"心跳下发后的最新值"。
type OSSConfigProvider interface {
	OSSSnapshot() OSSSnapshot
}

// handleLogUpload 把节点本地日志文件上传到对象存储，并把 presigned GET URL 通过
// log_upload_done 输出帧返回给前端。
//
// 安全：
//   - 拒绝路径包含 ".." 的请求；
//   - 拒绝 Enabled=false 或关键 OSS 字段缺失的请求；
//   - 文件大小超过 MaxBytes（默认 256MB）直接报错；
//   - 不展开 symlink；调用方应保证 path 是受控目录下的文件。
//
// object key 规则：
//
//	[<prefix>/]<node_id>/<basename>-<unix_nano>.log
//
// 加上 unix_nano 后缀避免同名覆盖，便于按节点 + 时间回溯。
func handleLogUpload(ctx context.Context, conn *websocket.Conn, payload LogUploadPayload, ossp OSSConfigProvider, log *zap.Logger) {
	writeErr := func(msg string) {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "log_upload_error", Data: msg})
	}

	if ossp == nil {
		writeErr("oss provider not configured")
		return
	}
	snap := ossp.OSSSnapshot()
	if !snap.Enabled {
		writeErr("oss disabled by server config")
		return
	}
	if snap.Endpoint == "" || snap.Bucket == "" || snap.AccessKey == "" || snap.SecretKey == "" {
		writeErr("oss config incomplete (need endpoint/bucket/access_key/secret_key)")
		return
	}

	cleanPath := filepath.Clean(payload.Path)
	if strings.Contains(cleanPath, "..") {
		writeErr("path traversal not allowed")
		return
	}
	if !filepath.IsAbs(cleanPath) {
		writeErr("path must be absolute")
		return
	}

	maxBytes := payload.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultLogUploadMaxBytes
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		writeErr("open file failed: " + err.Error())
		return
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		writeErr("stat failed: " + err.Error())
		return
	}
	if stat.IsDir() {
		writeErr("path is a directory, not a file")
		return
	}
	if stat.Size() > maxBytes {
		writeErr(fmt.Sprintf("file too large: %d bytes (limit %d)", stat.Size(), maxBytes))
		return
	}

	endpoint := stripScheme(snap.Endpoint)
	cli, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(snap.AccessKey, snap.SecretKey, ""),
		Secure: snap.UseSSL,
		Region: snap.Region,
	})
	if err != nil {
		writeErr("oss client init failed: " + err.Error())
		return
	}

	objectKey := buildObjectKey(snap.Prefix, snap.NodeID, cleanPath)

	putCtx, cancelPut := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPut()
	_, err = cli.PutObject(putCtx, snap.Bucket, objectKey, f, stat.Size(), minio.PutObjectOptions{
		ContentType: "text/plain; charset=utf-8",
	})
	if err != nil {
		writeErr("put object failed: " + err.Error())
		return
	}

	presignCtx, cancelPre := context.WithTimeout(ctx, 10*time.Second)
	defer cancelPre()
	presigned, err := cli.PresignedGetObject(presignCtx, snap.Bucket, objectKey, defaultPresignExpiry, url.Values{})
	if err != nil {
		// 上传成功但 presign 失败：返回不带签名的"间接信息"，让调用方至少知道 key
		log.Warn("presign failed",
			zap.String("bucket", snap.Bucket),
			zap.String("key", objectKey),
			zap.Error(err),
		)
		_ = wsjson.Write(ctx, conn, WSOutput{
			Type: "log_upload_error",
			Data: "uploaded but presign failed: " + err.Error() + "; key=" + objectKey,
		})
		return
	}

	log.Info("log upload ok",
		zap.String("path", cleanPath),
		zap.String("bucket", snap.Bucket),
		zap.String("key", objectKey),
		zap.Int64("size", stat.Size()),
	)
	_ = wsjson.Write(ctx, conn, WSOutput{
		Type: "log_upload_done",
		Data: presigned.String(),
		Size: stat.Size(),
	})
}

// stripScheme 把 "http://x" / "https://x" 前缀剥掉，minio SDK 仅接受 host[:port]
func stripScheme(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	return strings.TrimRight(s, "/")
}

// buildObjectKey 拼装 object key：
//
//	[<prefix>/]<node_id>/<basename>-<unix_nano>.log
//
// prefix / node_id 任一为空时优雅降级；文件名兜底为 "agent.log"。
func buildObjectKey(prefix, nodeID, fullPath string) string {
	base := filepath.Base(fullPath)
	if base == "" || base == "." || base == "/" {
		base = "agent.log"
	}
	ts := time.Now().UnixNano()
	name := fmt.Sprintf("%s-%d.log", strings.TrimSuffix(base, filepath.Ext(base)), ts)

	parts := make([]string, 0, 3)
	if p := strings.Trim(strings.TrimSpace(prefix), "/"); p != "" {
		parts = append(parts, p)
	}
	if nid := strings.TrimSpace(nodeID); nid != "" {
		parts = append(parts, nid)
	}
	parts = append(parts, name)
	return path.Join(parts...)
}
