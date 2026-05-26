package erros

import (
	"errors"

	"github.com/secr/server/internal/biz"
)

// IsClusterTaskError 把 biz 层 ClusterTask 错误映射成 HTTP 状态码 + i18n key
func IsClusterTaskError(err error) (status int, key string, ok bool) {
	switch {
	case errors.Is(err, biz.ErrClusterTaskInvalid):
		return 400, "cluster_task.invalid", true
	case errors.Is(err, biz.ErrClusterTaskNotFound):
		return 404, "cluster_task.not_found", true
	case errors.Is(err, biz.ErrClusterTaskKind):
		return 400, "cluster_task.kind_unsupported", true
	case errors.Is(err, biz.ErrInstallAgentSSHFail):
		return 500, "cluster_task.install_ssh_failed", true
	}
	return 0, "", false
}
