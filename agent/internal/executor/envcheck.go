package executor

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// RunEnvChecks 对 Server 下发的命令逐条执行，返回缺失项
// 命令以 sh -c 方式执行，超时 3s
// 命令期望非零退出表示缺失
func RunEnvChecks(cmds []string) []string {
	var missing []string
	for _, c := range cmds {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := exec.CommandContext(ctx, "sh", "-c", c).Run()
		cancel()
		if err != nil {
			// 取命令的尾部 token 作为缺失标识
			parts := strings.Fields(c)
			tag := c
			if len(parts) > 0 {
				tag = parts[len(parts)-1]
			}
			missing = append(missing, tag)
		}
	}
	return missing
}
