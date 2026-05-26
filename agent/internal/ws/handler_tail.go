package ws

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.uber.org/zap"
)

// handleTail 实时追踪日志文件
//
// 起始位置规则（FromLine 优先）：
//  1. payload.FromLine > 0     -> 从文件第 N 行开始打印（tail -n +N），随后 follow
//  2. payload.LastLines > 0    -> 打印末尾 N 行（tail -n N），随后 follow
//  3. 二者均为 0               -> 默认读取末尾约 4KB（兼容旧行为），随后 follow
func handleTail(ctx context.Context, conn *websocket.Conn, payload TailPayload, log *zap.Logger) {
	// 安全校验：防止路径穿越
	cleanPath := filepath.Clean(payload.Path)
	if strings.Contains(cleanPath, "..") {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "path traversal not allowed"})
		return
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "open file failed: " + err.Error()})
		return
	}
	defer f.Close()

	// 1) 初始内容读取
	if payload.FromLine > 0 {
		// 从第 N 行开始打印
		if err := tailFromLine(ctx, conn, f, payload.FromLine); err != nil {
			return
		}
	} else if payload.LastLines > 0 {
		// 打印末尾 N 行
		if err := tailLastLines(ctx, conn, f, cleanPath, payload.LastLines); err != nil {
			return
		}
	} else {
		// 默认：末尾 4KB
		stat, _ := f.Stat()
		if stat != nil && stat.Size() > 4096 {
			_, _ = f.Seek(-4096, io.SeekEnd)
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if err := wsjson.Write(ctx, conn, WSOutput{Type: "tail_data", Data: scanner.Text()}); err != nil {
				return
			}
		}
	}

	// 2) follow 新内容
	offset, _ := f.Seek(0, io.SeekEnd)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		time.Sleep(1 * time.Second)

		fi, err := os.Stat(cleanPath)
		if err != nil {
			// 文件可能被轮转删除
			_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "file stat failed: " + err.Error()})
			return
		}

		if fi.Size() < offset {
			// 文件被截断，从头读取
			offset = 0
		}

		if fi.Size() > offset {
			f2, err := os.Open(cleanPath)
			if err != nil {
				continue
			}
			_, _ = f2.Seek(offset, io.SeekStart)
			sc := bufio.NewScanner(f2)
			sc.Buffer(make([]byte, 0, 64*1024), 64*1024)
			for sc.Scan() {
				select {
				case <-ctx.Done():
					f2.Close()
					return
				default:
				}
				if err := wsjson.Write(ctx, conn, WSOutput{Type: "tail_data", Data: sc.Text()}); err != nil {
					f2.Close()
					return
				}
			}
			newOffset, _ := f2.Seek(0, io.SeekCurrent)
			offset = newOffset
			f2.Close()
		}
	}
}

// tailFromLine 从文件第 N 行开始顺序读取并发送（行号从 1 开始）。
// 读取完后文件指针停留在 EOF，便于后续 follow。
func tailFromLine(ctx context.Context, conn *websocket.Conn, f *os.File, fromLine int) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "seek start failed: " + err.Error()})
		return err
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
	lineNo := 0
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		lineNo++
		if lineNo < fromLine {
			continue
		}
		if err := wsjson.Write(ctx, conn, WSOutput{Type: "tail_data", Data: scanner.Text()}); err != nil {
			return err
		}
	}
	return nil
}

// tailLastLines 打印文件末尾 N 行（类似 tail -n N）。
// 实现：从文件末尾向前按块扫描换行符，定位到第 N 行边界后顺序读取并发送。
func tailLastLines(ctx context.Context, conn *websocket.Conn, f *os.File, path string, n int) error {
	stat, err := f.Stat()
	if err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "stat failed: " + err.Error()})
		return err
	}
	size := stat.Size()
	if size == 0 {
		return nil
	}

	const blockSize int64 = 4096
	var (
		offset    = size
		lineCount = 0
		buf       = make([]byte, blockSize)
	)

	// 从尾向头扫描换行符；当统计到 n+1 个 '\n' 时，说明已经跨越 n 行的起始边界
	for offset > 0 {
		readSize := blockSize
		if offset < blockSize {
			readSize = offset
		}
		offset -= readSize
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "seek failed: " + err.Error()})
			return err
		}
		read, err := io.ReadFull(f, buf[:readSize])
		if err != nil && err != io.ErrUnexpectedEOF {
			_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "read failed: " + err.Error()})
			return err
		}
		// 从块尾部向前扫描
		for i := read - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				lineCount++
				if lineCount > n {
					// 行起始位置 = 当前偏移 + i + 1
					startOffset := offset + int64(i) + 1
					return readAndSendFrom(ctx, conn, path, startOffset)
				}
			}
		}
	}
	// 文件不足 n 行，从头读取全部
	return readAndSendFrom(ctx, conn, path, 0)
}

// readAndSendFrom 从指定偏移读取剩余内容并按行发送。
func readAndSendFrom(ctx context.Context, conn *websocket.Conn, path string, startOffset int64) error {
	rf, err := os.Open(path)
	if err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "reopen failed: " + err.Error()})
		return err
	}
	defer rf.Close()
	if _, err := rf.Seek(startOffset, io.SeekStart); err != nil {
		_ = wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "seek failed: " + err.Error()})
		return err
	}
	scanner := bufio.NewScanner(rf)
	scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := wsjson.Write(ctx, conn, WSOutput{Type: "tail_data", Data: scanner.Text()}); err != nil {
			return err
		}
	}
	return nil
}
