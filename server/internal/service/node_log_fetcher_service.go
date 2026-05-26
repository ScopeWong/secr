package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/secr/server/internal/data"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// NodeLogFileFetcherService 从 Agent WS 拉取一份完整的日志文件。
//
// 调用方负责选择目标 wsAddr / token（一般来自 Node.WSAddr + Policy.Agent.WS.WSSessionSecret）。
//
// 协议：发送 {type:"read_file", payload:{path, max_bytes}}，等待 file_data + file_eof。
// 任何 error 帧都视为失败。
type NodeLogFileFetcherService struct {
	gcRepo   *data.GlobalConfigRepo
	// MaxBytes 单文件最大字节数；0 时使用默认 16MB
	MaxBytes int64
	// Timeout 单次拉取的总超时；0 时使用 30s
	Timeout time.Duration
}

// Fetch 通过 Agent WS 拉取 path 文件内容。
//
//   - wsAddr 形如 "10.0.0.1:18081"
//   - path 是 Agent 节点上的绝对文件路径（受 Agent 端 ".." 校验保护）
func (f *NodeLogFileFetcherService) Fetch(ctx context.Context, wsAddr, path string) ([]byte, error) {
	if wsAddr == "" {
		return nil, errors.New("ws_addr is empty (agent has not reported ws address)")
	}
	if path == "" {
		return nil, errors.New("log path is empty (task may have completed before log path landing)")
	}
	timeout := f.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	maxBytes := f.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 16 * 1024 * 1024
	}

	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	url := fmt.Sprintf("ws://%s/ws?token=%s", wsAddr, f.gcRepo.GetWsToken())
	conn, _, err := websocket.Dial(dialCtx, url, &websocket.DialOptions{})
	if err != nil {
		return nil, fmt.Errorf("dial agent ws: %w", err)
	}
	defer conn.CloseNow()

	// 发送 read_file 指令
	payloadBytes, _ := json.Marshal(map[string]any{
		"path":      path,
		"max_bytes": maxBytes,
	})
	cmd := map[string]any{
		"type":    "read_file",
		"payload": json.RawMessage(payloadBytes),
	}
	if err := wsjson.Write(dialCtx, conn, cmd); err != nil {
		return nil, fmt.Errorf("send read_file: %w", err)
	}

	// 期望按顺序收到：file_data -> file_eof
	type wsMsg struct {
		Type string `json:"type"`
		Data string `json:"data,omitempty"`
		Size int64  `json:"size,omitempty"`
	}
	var fileBytes []byte
	for {
		var m wsMsg
		if err := wsjson.Read(dialCtx, conn, &m); err != nil {
			return nil, fmt.Errorf("read agent reply: %w", err)
		}
		switch m.Type {
		case "file_data":
			b, err := base64.StdEncoding.DecodeString(m.Data)
			if err != nil {
				return nil, fmt.Errorf("decode file_data: %w", err)
			}
			fileBytes = b
		case "file_eof":
			if fileBytes == nil {
				return nil, errors.New("agent returned file_eof without file_data")
			}
			_ = conn.Close(websocket.StatusNormalClosure, "done")
			return fileBytes, nil
		case "error":
			return nil, fmt.Errorf("agent error: %s", m.Data)
		default:
			// 忽略未知（如 stdout / pong）
		}
	}
}
