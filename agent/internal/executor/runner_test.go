package executor

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRunWritesAndCleansPIDFile(t *testing.T) {
	base := t.TempDir()
	pidDir := filepath.Join(base, "pids")
	logDir := filepath.Join(base, "logs")

	// 用一个短暂运行的子进程，保证 PID 文件在运行期间可读
	res := Run(context.Background(), &TaskSpec{
		TaskID: "task-1",
		RunID:  1,
		Cmd:    "sleep 0.2",
		LogDir: logDir,
		PIDDir: pidDir,
		OnStarted: func(pid int32) {
			path := filepath.Join(pidDir, "task-1.pid")
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				b, err := os.ReadFile(path)
				if err == nil {
					if strings.TrimSpace(string(b)) != strconv.Itoa(int(pid)) {
						t.Errorf("pid file content = %q, want %d", string(b), pid)
					}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Errorf("pid file %s not written", path)
		},
	})
	if res.State != StateSucceeded {
		t.Fatalf("state = %s, stderr = %s", res.State, res.StderrTail)
	}
	if res.StdoutPath == "" || res.StderrPath == "" {
		t.Fatal("expected stdout/stderr log paths")
	}
	if _, err := os.Stat(filepath.Join(pidDir, "task-1.pid")); !os.IsNotExist(err) {
		t.Fatalf("pid file should be removed after task exit, stat err = %v", err)
	}
}
