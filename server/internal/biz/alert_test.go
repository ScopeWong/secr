package biz

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockSender 用于测试：记录调用次数与最后一条 alert，支持注入错误
type mockSender struct {
	mu       sync.Mutex
	calls    int
	last     *Alert
	errToRet error
}

func (m *mockSender) Send(ctx context.Context, ch *data.AlertChannel, a *Alert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.last = a
	return m.errToRet
}

func (m *mockSender) Calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func newAlertTestUC(t *testing.T) (*AlertUsecase, *data.AlertChannelRepo, *data.AlertEventRepo, *mockSender, *mockSender) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	chRepo := data.NewAlertChannelRepo(d)
	evRepo := data.NewAlertEventRepo(d)
	rec := audit.New(data.NewAuditRepo(d))
	uc := NewAlertUsecase(chRepo, evRepo, rec, nil)

	smtpMock := &mockSender{}
	wecomMock := &mockSender{}
	uc.SetSender(data.AlertChannelSMTP, smtpMock)
	uc.SetSender(data.AlertChannelWeCom, wecomMock)
	return uc, chRepo, evRepo, smtpMock, wecomMock
}

// 准备一个启用的渠道
func enableChannel(t *testing.T, repo *data.AlertChannelRepo, name, typ, cfg string) *data.AlertChannel {
	t.Helper()
	c := &data.AlertChannel{
		Name: name, Type: typ, Enabled: true, Config: cfg,
	}
	require.NoError(t, repo.Create(context.Background(), c))
	return c
}

// TC-Alert-001: 创建 SMTP 渠道：合法 config 通过
func TestAlert_CreateChannel_SMTP_OK(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	c := &data.AlertChannel{
		Name: "smtp1", Type: data.AlertChannelSMTP, Enabled: true,
		Config: `{"host":"smtp.example.com","port":465,"from":"a@x.com","to":["b@y.com"]}`,
	}
	require.NoError(t, uc.CreateChannel(context.Background(), c, "alice"))
	assert.Greater(t, c.ID, int64(0))
}

// TC-Alert-002: 创建渠道 config 非法 → ErrAlertChannelInvalid
func TestAlert_CreateChannel_Invalid(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	bad := &data.AlertChannel{
		Name: "smtp_bad", Type: data.AlertChannelSMTP, Enabled: true,
		Config: `{"host":"","port":0}`,
	}
	assert.ErrorIs(t, uc.CreateChannel(context.Background(), bad, "alice"), ErrAlertChannelInvalid)

	wecomBad := &data.AlertChannel{
		Name: "wc_bad", Type: data.AlertChannelWeCom, Enabled: true,
		Config: `{"webhook_url":""}`,
	}
	assert.ErrorIs(t, uc.CreateChannel(context.Background(), wecomBad, "alice"), ErrAlertChannelInvalid)

	unknown := &data.AlertChannel{
		Name: "x", Type: "slack", Enabled: true, Config: `{}`,
	}
	assert.ErrorIs(t, uc.CreateChannel(context.Background(), unknown, "alice"), ErrAlertChannelInvalid)
}

// TC-Alert-003: 删除不存在 → not found
func TestAlert_DeleteChannel_NotFound(t *testing.T) {
	uc, _, _, _, _ := newAlertTestUC(t)
	assert.ErrorIs(t, uc.DeleteChannel(context.Background(), 9999, "alice"), ErrAlertChannelNotFound)
}

// TC-Alert-004: TestSend 经过 mock sender
func TestAlert_TestSend_DispatchByType(t *testing.T) {
	uc, chRepo, _, smtpMock, wecomMock := newAlertTestUC(t)
	cSMTP := enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	cWC := enableChannel(t, chRepo, "wc1", data.AlertChannelWeCom,
		`{"webhook_url":"http://example.com/wh"}`)

	require.NoError(t, uc.TestSend(context.Background(), cSMTP.ID))
	assert.Equal(t, 1, smtpMock.Calls())
	assert.Equal(t, 0, wecomMock.Calls())

	require.NoError(t, uc.TestSend(context.Background(), cWC.ID))
	assert.Equal(t, 1, wecomMock.Calls())
}

// TC-Alert-005: Trigger：无渠道时 status=sent（留痕），不会发任何 sender
func TestAlert_Trigger_NoChannel(t *testing.T) {
	uc, _, evRepo, smtpMock, wecomMock := newAlertTestUC(t)
	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventTaskFailed, TargetID: "task-1",
		Title: "x", Message: "y",
	}))
	assert.Equal(t, 0, smtpMock.Calls())
	assert.Equal(t, 0, wecomMock.Calls())
	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{})
	require.Len(t, list, 1)
	assert.Equal(t, "sent", list[0].Status)
	assert.Equal(t, "warn", list[0].Severity) // 默认 severity
}

// TC-Alert-006: Trigger：发送命中所有启用渠道；status=sent
func TestAlert_Trigger_DispatchAll(t *testing.T) {
	uc, chRepo, evRepo, smtpMock, wecomMock := newAlertTestUC(t)
	enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	enableChannel(t, chRepo, "wc1", data.AlertChannelWeCom,
		`{"webhook_url":"http://example.com/wh"}`)

	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventNodeOffline, TargetID: "n1",
		Title: "node offline", Message: "n1 lost", Severity: "critical",
	}))
	assert.Equal(t, 1, smtpMock.Calls())
	assert.Equal(t, 1, wecomMock.Calls())

	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{})
	require.Len(t, list, 1)
	assert.Equal(t, "sent", list[0].Status)
	assert.NotEmpty(t, list[0].ChannelIDs)
}

// TC-Alert-007: 5 分钟内同 (event_type, target_id) 防抖
func TestAlert_Trigger_Dedup(t *testing.T) {
	uc, chRepo, evRepo, smtpMock, _ := newAlertTestUC(t)
	enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)

	a := &Alert{EventType: data.AlertEventTaskFailed, TargetID: "task-1", Title: "fail", Message: "x"}
	require.NoError(t, uc.Trigger(context.Background(), a))
	require.NoError(t, uc.Trigger(context.Background(), a))
	require.NoError(t, uc.Trigger(context.Background(), a))

	// sender 只命中 1 次（首次），后两次 suppressed
	assert.Equal(t, 1, smtpMock.Calls())

	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{})
	require.Len(t, list, 3)
	// 按 id DESC 返回；所以前两个是 suppressed
	assert.Equal(t, "suppressed", list[0].Status)
	assert.Equal(t, "suppressed", list[1].Status)
	assert.Equal(t, "sent", list[2].Status)
}

// TC-Alert-008: 缩短去重窗口 → 第二次能发送
func TestAlert_Trigger_DedupWindowShort(t *testing.T) {
	uc, chRepo, _, smtpMock, _ := newAlertTestUC(t)
	enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	uc.SetDedupWindow(1 * time.Millisecond)

	a := &Alert{EventType: data.AlertEventTaskTimeout, TargetID: "t1", Title: "to", Message: "m"}
	require.NoError(t, uc.Trigger(context.Background(), a))
	time.Sleep(5 * time.Millisecond)
	require.NoError(t, uc.Trigger(context.Background(), a))

	assert.Equal(t, 2, smtpMock.Calls())
}

// TC-Alert-009: sender 全失败 → 写一条 status=failed，并返回错误
func TestAlert_Trigger_AllSendersFail(t *testing.T) {
	uc, chRepo, evRepo, smtpMock, _ := newAlertTestUC(t)
	enableChannel(t, chRepo, "smtp1", data.AlertChannelSMTP,
		`{"host":"h","port":25,"from":"a@x","to":["b@x"]}`)
	smtpMock.errToRet = errors.New("boom")

	err := uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventNodeEnvMissing, TargetID: "n1", Title: "x", Message: "y",
	})
	assert.Error(t, err)
	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{})
	require.Len(t, list, 1)
	assert.Equal(t, "failed", list[0].Status)
}

// TC-Alert-010: ListEvents 按 event_type 筛选
func TestAlert_ListEvents_Filter(t *testing.T) {
	uc, _, evRepo, _, _ := newAlertTestUC(t)
	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventTaskFailed, TargetID: "a", Title: "1", Message: "1",
	}))
	require.NoError(t, uc.Trigger(context.Background(), &Alert{
		EventType: data.AlertEventNodeOffline, TargetID: "b", Title: "2", Message: "2",
	}))

	list, _, _ := evRepo.List(context.Background(), data.AlertEventFilter{
		EventType: data.AlertEventTaskFailed,
	})
	require.Len(t, list, 1)
	assert.Equal(t, "a", list[0].TargetID)
}
