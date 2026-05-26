package ws

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.uber.org/zap"
)

// handleTerminal 执行命令并实时回传输出（原 handleExec）
func handleTerminal(ctx context.Context, conn *websocket.Conn, payload TerminalPayload, log *zap.Logger) {
	if payload.Cmd == "" {
		wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "empty command"})
		return
	}

	cmd := exec.CommandContext(ctx, "sh", "-c", payload.Cmd)

	// 设置终端大小环境变量
	if payload.Cols > 0 {
		cmd.Env = append(os.Environ(), fmt.Sprintf("COLUMNS=%d", payload.Cols))
	}
	if payload.Rows > 0 {
		cmd.Env = append(cmd.Env, fmt.Sprintf("LINES=%d", payload.Rows))
	}

	// 进程组，便于 kill
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "stdout pipe failed: " + err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "stderr pipe failed: " + err.Error()})
		return
	}

	if err := cmd.Start(); err != nil {
		wsjson.Write(ctx, conn, WSOutput{Type: "error", Data: "start command failed: " + err.Error()})
		return
	}

	// 实时读取 stdout
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if err := wsjson.Write(ctx, conn, WSOutput{Type: "stdout", Data: scanner.Text()}); err != nil {
				return
			}
		}
	}()

	// 实时读取 stderr
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if err := wsjson.Write(ctx, conn, WSOutput{Type: "stderr", Data: scanner.Text()}); err != nil {
				return
			}
		}
	}()

	// 等待命令完成
	err = cmd.Wait()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	wsjson.Write(ctx, conn, WSOutput{Type: "exit", ExitCode: exitCode})
}
