package erros

import (
	"errors"

	"github.com/secr/server/internal/biz"
)

// IsAuthKeyError 把 biz 层 AuthKey 错误映射成 HTTP 状态码 + i18n key。
//
// 设计：与 IsClusterTaskError 对称，由 ErrToHTTP 在 default 分支兜底调用，
// 让各业务域错误表内聚到 erros 包内。
func IsAuthKeyError(err error) (status int, key string, ok bool) {
	switch {
	case errors.Is(err, biz.ErrAuthKeyNotFound):
		return 404, "auth_key.not_found", true
	case errors.Is(err, biz.ErrAuthKeyBadName):
		return 400, "auth_key.bad_name", true
	case errors.Is(err, biz.ErrAuthKeyBadScope):
		return 400, "auth_key.bad_scope", true
	case errors.Is(err, biz.ErrAuthKeyInvalid):
		return 401, "auth_key.invalid", true
	}
	return 0, "", false
}
