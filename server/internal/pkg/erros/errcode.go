package erros

import (
	"errors"

	"github.com/secr/server/internal/biz"
)

// ErrToHTTP 把业务错误映射到 HTTP 状态码 + i18n key
func ErrToHTTP(err error) (int, string) {
	switch {
	case errors.Is(err, biz.ErrInvalidParam):
		return 400, biz.ErrInvalidParam.Error()
	case errors.Is(err, biz.ErrNodeNotFound):
		return 404, biz.ErrNodeNotFound.Error()
	case errors.Is(err, biz.ErrNodeAlreadyDisabled):
		return 409, biz.ErrNodeAlreadyDisabled.Error()
	case errors.Is(err, biz.ErrNodeAlreadyEnabled):
		return 409, biz.ErrNodeAlreadyEnabled.Error()
	case errors.Is(err, biz.ErrDisableReasonRequired):
		return 400, biz.ErrDisableReasonRequired.Error()
	case errors.Is(err, biz.ErrNodeHasRunningTasks):
		return 409, biz.ErrNodeHasRunningTasks.Error()
	case errors.Is(err, biz.ErrTaskNotFound):
		return 404, biz.ErrTaskNotFound.Error()
	case errors.Is(err, biz.ErrTaskInvalidState):
		return 409, biz.ErrTaskInvalidState.Error()
	case errors.Is(err, biz.ErrTaskNoAvailableNode):
		return 409, biz.ErrTaskNoAvailableNode.Error()
	case errors.Is(err, biz.ErrTaskTargetNodeBad):
		return 400, biz.ErrTaskTargetNodeBad.Error()
	case errors.Is(err, biz.ErrTaskCmdRequired):
		return 400, biz.ErrTaskCmdRequired.Error()
	case errors.Is(err, biz.ErrTaskNameRequired):
		return 400, biz.ErrTaskNameRequired.Error()
	case errors.Is(err, biz.ErrTaskCallbackBad):
		return 400, biz.ErrTaskCallbackBad.Error()
	case errors.Is(err, biz.ErrTaskNamespaceReq):
		return 400, biz.ErrTaskNamespaceReq.Error()
	case errors.Is(err, biz.ErrTaskMetadataBad):
		return 400, biz.ErrTaskMetadataBad.Error()
	case errors.Is(err, biz.ErrTaskMetadataTooLong):
		return 400, biz.ErrTaskMetadataTooLong.Error()
	case errors.Is(err, biz.ErrConfigThresholdConflict):
		return 400, biz.ErrConfigThresholdConflict.Error()
	case errors.Is(err, biz.ErrConfigInvalid):
		return 400, biz.ErrConfigInvalid.Error()
	case errors.Is(err, biz.ErrAlertChannelInvalid):
		return 400, biz.ErrAlertChannelInvalid.Error()
	case errors.Is(err, biz.ErrAlertChannelNotFound):
		return 404, biz.ErrAlertChannelNotFound.Error()
	case errors.Is(err, biz.ErrAlertChannelTestFailed):
		// 下游 SMTP / Webhook 发送失败，应映射为 502 Bad Gateway，
		// 而不是落到默认 500（common.internal_error），避免运维误以为 server 自身崩溃。
		return 502, biz.ErrAlertChannelTestFailed.Error()
	case errors.Is(err, biz.ErrNamespaceNotFound):
		return 404, biz.ErrNamespaceNotFound.Error()
	case errors.Is(err, biz.ErrNamespaceDuplicate):
		return 409, biz.ErrNamespaceDuplicate.Error()
	case errors.Is(err, biz.ErrNamespaceNameInvalid):
		return 400, biz.ErrNamespaceNameInvalid.Error()
	case errors.Is(err, biz.ErrNamespaceHasJobs):
		return 409, biz.ErrNamespaceHasJobs.Error()
	case errors.Is(err, biz.ErrNamespaceBindNodeNotEnabled):
		return 400, biz.ErrNamespaceBindNodeNotEnabled.Error()
	case errors.Is(err, biz.ErrTaskGroupNotFound):
		return 404, biz.ErrTaskGroupNotFound.Error()
	case errors.Is(err, biz.ErrTaskGroupNameRequired):
		return 400, biz.ErrTaskGroupNameRequired.Error()
	case errors.Is(err, biz.ErrTaskGroupInvalidState):
		return 409, biz.ErrTaskGroupInvalidState.Error()
	case errors.Is(err, biz.ErrTaskGroupEmpty):
		return 400, biz.ErrTaskGroupEmpty.Error()
	default:
		// AuthKey 错误（步骤 3）
		if status, key, ok := IsAuthKeyError(err); ok {
			return status, key
		}
		// ClusterTask 错误（步骤 5/6）
		if status, key, ok := IsClusterTaskError(err); ok {
			return status, key
		}
		return 500, "common.internal_error"
	}
}
