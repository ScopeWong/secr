// Copyright (c) Secr.
//
// openapi_adapter_auth.go — AuthService Adapter（控制台账号密码登录 / 登出）。
//
// 设计与 auth_console.go 的 stdlib 实现一致：
//   - 时间安全比较账号 / 密码；
//   - 使用 signSessionToken 生成 token（HMAC-SHA256），TTL 来自 cfg.Auth.Console.SessionTTLSeconds；
//   - Logout 是无状态接口，仅记审计返回 ok。

package openapisrv

import (
	"context"
	"crypto/subtle"
	"strings"
	"time"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/server"
	"go.uber.org/zap"
)

type AuthServiceAdapter struct {
	openapipb.UnimplementedAuthServiceServer
	cfg    *conf.Config
	logger *zap.Logger
}

func NewAuthServiceAdapter(cfg *conf.Config, logger *zap.Logger) *AuthServiceAdapter {
	return &AuthServiceAdapter{cfg: cfg, logger: logger}
}

func (a *AuthServiceAdapter) Login(_ context.Context, in *openapipb.LoginReq) (*openapipb.LoginResp, error) {
	username := strings.TrimSpace(in.Username)
	password := in.Password
	if username == "" || password == "" {
		return nil, server.ErrUnauthorized("auth.credential_required")
	}

	cc := a.cfg.Auth.Console
	if cc.Password == "" {
		a.logger.Warn("console login rejected: password not configured")
		return nil, server.ErrUnavailable("auth.not_configured")
	}

	expectedUser := cc.Username
	if expectedUser == "" {
		expectedUser = "admin"
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(expectedUser)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(cc.Password)) == 1
	if !(userOK && passOK) {
		a.logger.Info("console login failed", zap.String("username", username))
		return nil, server.ErrUnauthorized("auth.invalid_credential")
	}

	ttl := cc.SessionTTLSeconds
	if ttl <= 0 {
		ttl = 12 * 3600
	}
	expiresAt := time.Now().Unix() + int64(ttl)
	token, err := signSessionToken(cc.SessionSecret, username, expiresAt)
	if err != nil {
		a.logger.Error("console login: sign token failed", zap.Error(err))
		return nil, err
	}

	a.logger.Info("console login ok", zap.String("username", username), zap.Int64("expires_at", expiresAt))
	return &openapipb.LoginResp{
		Token:     token,
		Username:  username,
		ExpiresAt: expiresAt,
	}, nil
}

func (a *AuthServiceAdapter) Logout(ctx context.Context, _ *openapipb.Empty) (*openapipb.OK, error) {
	a.logger.Info("console logout", zap.String("operator", operatorOf(ctx)))
	return &openapipb.OK{Ok: true}, nil
}
