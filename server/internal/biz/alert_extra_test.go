package biz

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TC-Alert-011: UpdateChannel 合法变更（修改 config + enabled）
func TestAlert_UpdateChannel_OK(t *testing.T) {
	uc, chRepo, _, _, _ := newAlertTestUC(t)
	c := &data.AlertChannel{
		Name: "smtp1", Type: data.AlertChannelSMTP, Enabled: true,
		Config: `{"host":"h","port":25,"from":"a@x","to":["b@x"]}`,
	}
	require.NoError(t, uc.CreateChannel(context.Background(), c, "alice"))

	newCfg := `{"host":"h2","port":465,"from":"c@x","to":["d@x"],"use_tls":true}`
	require.NoError(t, uc.UpdateChannel(context.Background(), c.ID, map[string]any{
		"config":  newCfg,
		"enabled": false,
	}, "alice"))

	got, err := chRepo.FindByID(context.Background(), c.ID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, newCfg, got.Config)
	assert.False(t, got.Enabled)
}

// TC-Alert-012: UpdateChannel 写入非法 config → ErrAlertChannelInvalid
func TestAlert_UpdateChannel_InvalidConfig(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	c := &data.AlertChannel{
		Name: "smtp_u", Type: data.AlertChannelSMTP, Enabled: true,
		Config: `{"host":"h","port":25,"from":"a@x","to":["b@x"]}`,
	}
	require.NoError(t, uc.CreateChannel(context.Background(), c, "alice"))

	err := uc.UpdateChannel(context.Background(), c.ID, map[string]any{
		"config": `{"host":"","port":0}`,
	}, "alice")
	assert.ErrorIs(t, err, ErrAlertChannelInvalid)
}

// TC-Alert-013: UpdateChannel 空 fields → ErrInvalidParam；不存在 → not found
func TestAlert_UpdateChannel_EdgeCases(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	assert.ErrorIs(t, uc.UpdateChannel(context.Background(), 1, map[string]any{}, "alice"), ErrInvalidParam)
	assert.ErrorIs(t, uc.UpdateChannel(context.Background(), 9999,
		map[string]any{"enabled": false}, "alice"), ErrAlertChannelNotFound)
}

// TC-Alert-014: ListChannels 返回全部（含未启用）
func TestAlert_ListChannels(t *testing.T) {
	uc, chRepo, _, _, _ := newAlertTestUC(t)
	on := enableChannel(t, chRepo, "smtp_on", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	off := &data.AlertChannel{
		Name: "smtp_off", Type: data.AlertChannelSMTP, Enabled: false,
		Config: `{"host":"h","port":25,"from":"a@x","to":["b@x"]}`,
	}
	require.NoError(t, chRepo.Create(context.Background(), off))
	// gorm 的 default:true 会把零值 false 当成未设而落 true；
	// 必须显式 update 把 enabled 置 false 才能验证 ListEnabled 行为
	require.NoError(t, chRepo.Update(context.Background(), off.ID, map[string]any{"enabled": false}))

	all, err := uc.ListChannels(context.Background())
	require.NoError(t, err)
	assert.Len(t, all, 2)

	enabled, err := chRepo.ListEnabled(context.Background())
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, "smtp_on", enabled[0].Name)
	assert.Equal(t, on.ID, enabled[0].ID)
}

// TC-Alert-015: TestSend 不存在的渠道 → not found
func TestAlert_TestSend_NotFound(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	assert.ErrorIs(t, uc.TestSend(context.Background(), 9999), ErrAlertChannelNotFound)
}

// TC-Alert-016: Trigger 入参缺失 → ErrInvalidParam
func TestAlert_Trigger_InvalidParam(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	assert.ErrorIs(t, uc.Trigger(context.Background(), nil), ErrInvalidParam)
	assert.ErrorIs(t, uc.Trigger(context.Background(), &Alert{
		EventType: "", TargetID: "x",
	}), ErrInvalidParam)
}

// TC-Alert-017: Trigger 多渠道部分成功 — 一通一失败 → status=sent，仅记录成功 ID
func TestAlert_Trigger_PartialSuccess(t *testing.T) {
	uc, chRepo, evRepo, smtpMock, wecomMock := newAlertTestUC(t)
	cSMTP := enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	_ = enableChannel(t, chRepo, "wc1", data.AlertChannelWeCom,
		`{"webhook_url":"http://example.com/wh"}`)

	// smtp 成功，wecom 失败
	wecomMock.errToRet = errors.New("wecom down")

	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventTaskFailed, TargetID: "t-partial",
		Title: "x", Message: "y",
	}))
	assert.Equal(t, 1, smtpMock.Calls())
	assert.Equal(t, 1, wecomMock.Calls())

	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{TargetID: "t-partial"})
	require.Len(t, list, 1)
	assert.Equal(t, "sent", list[0].Status)
	assert.Equal(t, strconv.FormatInt(cSMTP.ID, 10), list[0].ChannelIDs)
}

// TC-Alert-018: Trigger 跳过未注册类型渠道（未来类型预留）
func TestAlert_Trigger_SkipUnknownSenderType(t *testing.T) {
	uc, chRepo, evRepo, smtpMock, _ := newAlertTestUC(t)
	enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	// 直接写一条不在 senderRegistry 注册的类型 —— 但 CreateChannel 会拒；这里走 repo 直插
	bypass := &data.AlertChannel{
		Name: "slack", Type: "slack", Enabled: true, Config: `{}`,
	}
	require.NoError(t, chRepo.Create(context.Background(), bypass))

	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventNodeOffline, TargetID: "n-skip",
		Title: "x", Message: "y",
	}))
	assert.Equal(t, 1, smtpMock.Calls()) // 仅 SMTP 命中，未知类型被跳过
	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{TargetID: "n-skip"})
	require.Len(t, list, 1)
	assert.Equal(t, "sent", list[0].Status)
}

// TC-Alert-019: 模板替换集成 —— Alert.Title/Message 内含 $var 由调用方预渲染
// 此处验证 sender 收到的 Alert 内容与传入一致（不会被 senderRegistry 改写）
func TestAlert_Trigger_PreservesRenderedTitleMessage(t *testing.T) {
	uc, chRepo, _, smtpMock, _ := newAlertTestUC(t)
	enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)

	rendered := renderTemplate("Task failed: $name region=${region}",
		`{"name":"backup-db","region":"sh"}`)
	assert.Equal(t, "Task failed: backup-db region=sh", rendered)

	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventTaskFailed, TargetID: "t-render",
		Title: rendered, Message: "ok",
	}))
	require.NotNil(t, smtpMock.last)
	assert.Equal(t, rendered, smtpMock.last.Title)
}

// TC-Alert-020: WeComSender 通过 httptest 真实发送 — 2xx 成功
func TestAlert_WeComSender_HTTP_OK(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		b := make([]byte, 1024)
		n, _ := r.Body.Read(b)
		gotBody = b[:n]
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	sender := NewWeComSender()
	cfg, _ := json.Marshal(WeComConfig{WebhookURL: srv.URL})
	ch := &data.AlertChannel{Type: data.AlertChannelWeCom, Config: string(cfg)}
	err := sender.Send(context.Background(), ch, &Alert{
		Title: "t", Message: "m", Severity: "critical",
	})
	require.NoError(t, err)
	assert.Contains(t, string(gotBody), "CRITICAL")
	assert.Contains(t, string(gotBody), "[secr]")
}

// TC-Alert-021: WeComSender 非 2xx 返回错误
func TestAlert_WeComSender_HTTP_Non2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errmsg":"boom"}`))
	}))
	defer srv.Close()

	sender := NewWeComSender()
	cfg, _ := json.Marshal(WeComConfig{WebhookURL: srv.URL})
	ch := &data.AlertChannel{Type: data.AlertChannelWeCom, Config: string(cfg)}
	err := sender.Send(context.Background(), ch, &Alert{Title: "t", Message: "m"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "wecom non-2xx")
}

// TC-Alert-022: WeComSender 非法 JSON → ErrAlertChannelInvalid
func TestAlert_WeComSender_InvalidConfig(t *testing.T) {
	sender := NewWeComSender()
	ch := &data.AlertChannel{Type: data.AlertChannelWeCom, Config: `not-json`}
	err := sender.Send(context.Background(), ch, &Alert{Title: "t", Message: "m"})
	assert.ErrorIs(t, err, ErrAlertChannelInvalid)

	ch2 := &data.AlertChannel{Type: data.AlertChannelWeCom, Config: `{"webhook_url":""}`}
	err = sender.Send(context.Background(), ch2, &Alert{Title: "t", Message: "m"})
	assert.ErrorIs(t, err, ErrAlertChannelInvalid)
}

// TC-Alert-023: SMTPSender 非法 config 校验
func TestAlert_SMTPSender_InvalidConfig(t *testing.T) {
	s := SMTPSender{}
	ch := &data.AlertChannel{Type: data.AlertChannelSMTP, Config: `not-json`}
	err := s.Send(context.Background(), ch, &Alert{Title: "t", Message: "m"})
	assert.ErrorIs(t, err, ErrAlertChannelInvalid)

	ch2 := &data.AlertChannel{Type: data.AlertChannelSMTP, Config: `{"host":"","port":25,"from":"a@x","to":["b@x"]}`}
	err = s.Send(context.Background(), ch2, &Alert{Title: "t", Message: "m"})
	assert.ErrorIs(t, err, ErrAlertChannelInvalid)
}

// TC-Alert-024: 真实 SMTP 集成测试 —— 通过 SECR_SMTP_LIVE=1 环境变量门控
// 配置来源于 SECR_SMTP_* 系列环境变量；CI 默认 skip
//
// 使用方式（占位符自行替换；真实凭据请放 `<repo_root>/scripts/test_env/163_smtp.txt`，该文件不入仓）：
//
//	SECR_SMTP_LIVE=1 \
//	SECR_SMTP_HOST=smtp.163.com SECR_SMTP_PORT=25 \
//	SECR_SMTP_USER='<smtp_user>@163.com' SECR_SMTP_PASS='<smtp_auth_code>' \
//	SECR_SMTP_FROM='<smtp_user>@163.com' SECR_SMTP_TO='<smtp_user>@163.com' \
//	go test ./internal/biz/ -run TestAlert_SMTP_Live -v
func TestAlert_SMTP_Live(t *testing.T) {
	if os.Getenv("SECR_SMTP_LIVE") != "1" {
		t.Skip("set SECR_SMTP_LIVE=1 to enable real SMTP delivery test")
	}
	host := os.Getenv("SECR_SMTP_HOST")
	portStr := os.Getenv("SECR_SMTP_PORT")
	user := os.Getenv("SECR_SMTP_USER")
	pass := os.Getenv("SECR_SMTP_PASS")
	from := os.Getenv("SECR_SMTP_FROM")
	toCSV := os.Getenv("SECR_SMTP_TO")
	require.NotEmpty(t, host, "SECR_SMTP_HOST required")
	require.NotEmpty(t, portStr, "SECR_SMTP_PORT required")
	require.NotEmpty(t, from, "SECR_SMTP_FROM required")
	require.NotEmpty(t, toCSV, "SECR_SMTP_TO required")
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	cfg := SMTPConfig{
		Host:     host,
		Port:     port,
		Username: user,
		Password: pass,
		From:     from,
		To:       splitCSV(toCSV),
	}
	cb, _ := json.Marshal(cfg)
	ch := &data.AlertChannel{Type: data.AlertChannelSMTP, Config: string(cb)}

	sender := SMTPSender{}
	err = sender.Send(context.Background(), ch, &Alert{
		Title:    "secr live test " + time.Now().Format(time.RFC3339),
		Message:  "this is an integration test from secr alert subsystem",
		Severity: "info",
	})
	require.NoError(t, err, "real SMTP send must succeed")
}

// splitCSV 简单 CSV 切分
func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// 静态断言：确保 smtp 包导入未被移除（go build 依赖）
var _ = smtp.PlainAuth
