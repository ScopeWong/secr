// Copyright (c) Secr.
//
// auth_console.go — 控制台会话 token 工具（HMAC-SHA256）。
//
// 历史背景：
//   - 旧版本通过 stdlib http handler RegisterConsoleAuthHandlers 提供
//     /api/v1/auth/login、/api/v1/auth/logout；
//   - 现已改由 proto 化的 AuthService（auth.proto + AuthServiceAdapter，
//     openapi_adapters_extra.go）承接，stdlib handler 已下线。
//
// 本文件只保留两个跨包复用的 token 工具：
//   - signSessionToken   AuthServiceAdapter.Login 使用，生成 token
//   - VerifySessionToken 给将来鉴权中间件使用，本地校验 token
//
// Token 格式：
//   - "<base64url(payload)>.<base64url(hmac_sha256(secret, payload))>"
//   - payload 形如 "admin|1700000000"（用户名 | 过期 unix 秒）
//   - secret 取 cfg.Auth.Console.SessionSecret，留空则拒绝签发 / 校验。

package openapisrv

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// signSessionToken 生成"<base64url(payload)>.<base64url(sig)>"格式 token。
//
// payload 形如 "admin|1700000000"。
// secret 为空时拒绝签发（避免无密钥场景下产生可伪造 token）。
func signSessionToken(secret, username string, expiresAt int64) (string, error) {
	if secret == "" {
		return "", errors.New("session secret is empty")
	}
	payload := fmt.Sprintf("%s|%d", username, expiresAt)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	sig := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifySessionToken 校验 token 合法性 + 过期；返回 username。
//
// 留作未来给鉴权中间件复用（当前 require_for_console 链路尚未接入）。
// 之所以放这里：与签发逻辑放一起，secret 与字段拼接保持一致。
func VerifySessionToken(secret, token string) (string, error) {
	if secret == "" {
		return "", errors.New("session secret is empty")
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return "", errors.New("invalid token format")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", fmt.Errorf("decode payload: %w", err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("decode sig: %w", err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payloadBytes)
	wantSig := mac.Sum(nil)
	if !hmac.Equal(gotSig, wantSig) {
		return "", errors.New("signature mismatch")
	}
	// payload: username|expires
	pl := string(payloadBytes)
	idx := strings.LastIndex(pl, "|")
	if idx <= 0 {
		return "", errors.New("invalid payload")
	}
	username := pl[:idx]
	expStr := pl[idx+1:]
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return "", fmt.Errorf("parse expires_at: %w", err)
	}
	if time.Now().Unix() >= exp {
		return "", errors.New("token expired")
	}
	return username, nil
}
