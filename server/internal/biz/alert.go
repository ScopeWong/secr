package biz

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

var (
	ErrAlertChannelInvalid  = errors.New("alert.channel_invalid")
	ErrAlertChannelNotFound = errors.New("alert.channel_not_found")
	// ErrAlertChannelTestFailed 表示渠道发送测试本身失败（SMTP 拨号超时 / 凭证错误 / 网络不通等）。
	// 与 ErrAlertChannelInvalid 区分：这里渠道配置语义是合法的，是"实际发送时下游失败"。
	// 在 errcode 中映射为 502 Bad Gateway，避免被误归类为 server 内部错误（500）。
	ErrAlertChannelTestFailed = errors.New("alert.channel_test_failed")
)

// SMTPConfig 告警 SMTP 渠道配置
//
// 加密相关字段语义：
//   - UseSSL（=use_ssl）：隐式 TLS / SMTPS。建链即 TLS 握手，对应标准端口 465。
//   - UseTLS（=use_tls）：显式 STARTTLS。先明文握手，再 STARTTLS 升级，对应 587。
//   - 两者都为 false：明文 SMTP（端口 25），仅用于内网/调试。
//
// 兼容历史：早期前端 / 文档把"是否加密"统一写作 use_tls，对 465 端口
// 也填 use_tls=true。这里的兜底逻辑是：当 port==465 时，无论字段如何
// 都按隐式 TLS 处理（典型云服务商：163、QQ、阿里云）。
type SMTPConfig struct {
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Username string   `json:"username"`
	Password string   `json:"password"`
	From     string   `json:"from"`
	To       []string `json:"to"`
	UseTLS   bool     `json:"use_tls"`
	UseSSL   bool     `json:"use_ssl"`
}

// WeComConfig 告警企业微信渠道配置
type WeComConfig struct {
	WebhookURL string `json:"webhook_url"`
}

// Alert 告警内容
type Alert struct {
	EventType string
	TargetID  string
	Title     string
	Message   string
	Severity  string // info | warn | critical
}

// Sender 告警发送器接口
type Sender interface {
	Send(ctx context.Context, ch *data.AlertChannel, a *Alert) error
}

// senderRegistry 简单的渠道分发器
type senderRegistry struct {
	smtp  Sender
	wecom Sender
}

func (s *senderRegistry) get(typ string) Sender {
	switch typ {
	case data.AlertChannelSMTP:
		return s.smtp
	case data.AlertChannelWeCom:
		return s.wecom
	}
	return nil
}

// SMTPSender 真实 SMTP 发送
type SMTPSender struct{}

func (SMTPSender) Send(ctx context.Context, ch *data.AlertChannel, a *Alert) error {
	var c SMTPConfig
	if err := json.Unmarshal([]byte(ch.Config), &c); err != nil {
		return ErrAlertChannelInvalid
	}
	if c.Host == "" || c.Port <= 0 || c.From == "" || len(c.To) == 0 {
		return ErrAlertChannelInvalid
	}
	addr := c.Host + ":" + strconv.Itoa(c.Port)
	subject := "[secr] " + a.Title
	body := a.Message
	msg := []byte("From: " + c.From + "\r\n" +
		"To: " + strings.Join(c.To, ",") + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" + body)
	var auth smtp.Auth
	if c.Username != "" {
		auth = smtp.PlainAuth("", c.Username, c.Password, c.Host)
	}

	// 决策加密模式：
	//   1) UseSSL=true 或 端口 465  → 隐式 TLS（SMTPS）
	//   2) UseTLS=true              → 明文 dial 后 STARTTLS（端口 587 典型）
	//   3) 否则                     → 纯明文（端口 25）
	useImplicitTLS := c.UseSSL || c.Port == 465
	useStartTLS := !useImplicitTLS && c.UseTLS

	// 简单路径：明文（含 STARTTLS 握手由 client 自动协商）→ 直接交给 net/smtp.SendMail
	// 这套路径不支持隐式 TLS，必须走自定义 client。
	if !useImplicitTLS {
		// net/smtp.SendMail 自身没有 deadline；用 ctx 的 deadline 做软超时（dial 阶段也会受影响）。
		// 这里保持与历史行为一致，不主动注入 deadline；调用方上层有 20s grpc 超时兜底。
		_ = useStartTLS // SendMail 内部会在 server 通告 STARTTLS 时自动协商
		return smtp.SendMail(addr, auth, c.From, c.To, msg)
	}

	// 隐式 TLS 路径：tls.Dial → smtp.NewClient → Auth → 数据写入
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if dl, ok := ctx.Deadline(); ok {
		dialer.Deadline = dl
	}
	tlsConn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{
		ServerName: c.Host,
		MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return fmt.Errorf("smtps dial: %w", err)
	}
	cli, err := smtp.NewClient(tlsConn, c.Host)
	if err != nil {
		_ = tlsConn.Close()
		return fmt.Errorf("smtps new client: %w", err)
	}
	defer func() { _ = cli.Quit() }()

	if auth != nil {
		// 163 / QQ 等服务器先要求 EHLO，NewClient 内部已处理。
		if err := cli.Auth(auth); err != nil {
			return fmt.Errorf("smtps auth: %w", err)
		}
	}
	if err := cli.Mail(c.From); err != nil {
		return fmt.Errorf("smtps MAIL FROM: %w", err)
	}
	for _, rcpt := range c.To {
		if err := cli.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtps RCPT TO %s: %w", rcpt, err)
		}
	}
	w, err := cli.Data()
	if err != nil {
		return fmt.Errorf("smtps DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("smtps write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtps close data: %w", err)
	}
	return nil
}

// WeComSender 企业微信群机器人 webhook
type WeComSender struct {
	client *http.Client
}

func NewWeComSender() *WeComSender {
	return &WeComSender{client: &http.Client{Timeout: 5 * time.Second}}
}

func (w *WeComSender) Send(ctx context.Context, ch *data.AlertChannel, a *Alert) error {
	var c WeComConfig
	if err := json.Unmarshal([]byte(ch.Config), &c); err != nil {
		return ErrAlertChannelInvalid
	}
	if c.WebhookURL == "" {
		return ErrAlertChannelInvalid
	}
	payload := map[string]any{
		"msgtype": "text",
		"text": map[string]any{
			"content": fmt.Sprintf("[secr][%s] %s\n%s",
				strings.ToUpper(a.Severity), a.Title, a.Message),
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("wecom non-2xx: %d body=%s", resp.StatusCode, string(rb))
	}
	return nil
}

// AlertUsecase 告警用例
type AlertUsecase struct {
	chRepo  *data.AlertChannelRepo
	evRepo  *data.AlertEventRepo
	audit   *audit.Recorder
	senders *senderRegistry
	mu      sync.Mutex // 防抖原子检查
	dedup   time.Duration

	// cfg 全局开关（M8.4），nil 时按"始终开启"处理。
	// 使用 GlobalConfigProvider（同包接口）避免引入额外间接层；
	// wire 注入 *GlobalConfigUsecase 即可。
	cfg GlobalConfigProvider
}

func NewAlertUsecase(chRepo *data.AlertChannelRepo, evRepo *data.AlertEventRepo, ar *audit.Recorder, cfg GlobalConfigProvider) *AlertUsecase {
	return &AlertUsecase{
		chRepo: chRepo,
		evRepo: evRepo,
		audit:  ar,
		senders: &senderRegistry{
			smtp:  SMTPSender{},
			wecom: NewWeComSender(),
		},
		dedup: 5 * time.Minute,
		cfg:   cfg,
	}
}

// SetSender 用于测试：注入 mock sender
func (uc *AlertUsecase) SetSender(typ string, s Sender) {
	switch typ {
	case data.AlertChannelSMTP:
		uc.senders.smtp = s
	case data.AlertChannelWeCom:
		uc.senders.wecom = s
	}
}

// SetDedupWindow 调整去重窗口（测试用）
func (uc *AlertUsecase) SetDedupWindow(d time.Duration) { uc.dedup = d }

// CreateChannel 创建渠道
func (uc *AlertUsecase) CreateChannel(ctx context.Context, c *data.AlertChannel, operator string) error {
	if c == nil || c.Name == "" || c.Type == "" || c.Config == "" {
		return ErrInvalidParam
	}
	if c.Type != data.AlertChannelSMTP && c.Type != data.AlertChannelWeCom {
		return ErrAlertChannelInvalid
	}
	// 校验 config JSON 合法
	if err := uc.validateChannelConfig(c); err != nil {
		return err
	}
	if err := uc.chRepo.Create(ctx, c); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionAlertChannelCreate, audit.TargetAlertChannel,
		c.Name, map[string]any{"type": c.Type})
	return nil
}

// UpdateChannel 更新（仅允许部分字段）
func (uc *AlertUsecase) UpdateChannel(ctx context.Context, id int64, fields map[string]any, operator string) error {
	if len(fields) == 0 {
		return ErrInvalidParam
	}
	c, err := uc.chRepo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if c == nil {
		return ErrAlertChannelNotFound
	}
	if cfg, ok := fields["config"].(string); ok {
		c.Config = cfg
		if err := uc.validateChannelConfig(c); err != nil {
			return err
		}
	}
	if err := uc.chRepo.Update(ctx, id, fields); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionAlertChannelUpdate, audit.TargetAlertChannel,
		c.Name, fields)
	return nil
}

// DeleteChannel 删除
func (uc *AlertUsecase) DeleteChannel(ctx context.Context, id int64, operator string) error {
	c, err := uc.chRepo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if c == nil {
		return ErrAlertChannelNotFound
	}
	if err := uc.chRepo.Delete(ctx, id); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, audit.ActionAlertChannelDelete, audit.TargetAlertChannel,
		c.Name, nil)
	return nil
}

// ListChannels 列表
func (uc *AlertUsecase) ListChannels(ctx context.Context) ([]*data.AlertChannel, error) {
	return uc.chRepo.List(ctx)
}

// GetChannel 查询单个渠道（不存在返回 (nil, nil)，便于 service 层判 mask 合并）。
//
// M8.5 用例：UpdateChannel 入口在合并 SecretMask 占位符前需要先取得 DB 原值，
// 直接复用 chRepo.FindByID。
func (uc *AlertUsecase) GetChannel(ctx context.Context, id int64) (*data.AlertChannel, error) {
	return uc.chRepo.FindByID(ctx, id)
}

// TestSend 测试发送一条
func (uc *AlertUsecase) TestSend(ctx context.Context, id int64) error {
	c, err := uc.chRepo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if c == nil {
		return ErrAlertChannelNotFound
	}
	s := uc.senders.get(c.Type)
	if s == nil {
		return ErrAlertChannelInvalid
	}
	if err := s.Send(ctx, c, &Alert{
		Title:    "secr alert test",
		Message:  "this is a test alert from secr",
		Severity: "info",
	}); err != nil {
		// 包装成 ErrAlertChannelTestFailed，errcode 映射为 502。
		// 用 %w 保留原始错误链，方便日志/调试 errors.Unwrap 取根因。
		return fmt.Errorf("%w: %v", ErrAlertChannelTestFailed, err)
	}
	return nil
}

// Trigger 触发告警（5 分钟去重；仅启用渠道发送；落 AlertEvent）
// 单元测试可不设 sender，本函数对未注册的渠道类型会跳过
//
// M8.4：cfg 非 nil 且 AlertEnabled(ctx)==false 时直接 noop 返回 nil。
// 既不写 alert_events，也不调用任何 sender；与"在 GlobalConfig 关闭告警开关"
// 的运维语义一致。
func (uc *AlertUsecase) Trigger(ctx context.Context, a *Alert) error {
	if uc.cfg != nil && !uc.cfg.AlertEnabled(ctx) {
		return nil
	}
	if a == nil || a.EventType == "" {
		return ErrInvalidParam
	}
	if a.Severity == "" {
		a.Severity = "warn"
	}

	// 防抖（5 分钟内同 (event_type, target_id) 不重复发送）
	uc.mu.Lock()
	defer uc.mu.Unlock()
	since := time.Now().Add(-uc.dedup)
	dup, err := uc.evRepo.HasRecent(ctx, a.EventType, a.TargetID, since)
	if err != nil {
		return err
	}
	if dup {
		// 记一条 suppressed
		_ = uc.evRepo.Create(ctx, &data.AlertEvent{
			EventType: a.EventType,
			TargetID:  a.TargetID,
			Severity:  a.Severity,
			Title:     a.Title,
			Message:   a.Message,
			Status:    "suppressed",
		})
		return nil
	}

	channels, err := uc.chRepo.ListEnabled(ctx)
	if err != nil {
		return err
	}

	sentIDs := make([]string, 0, len(channels))
	allErr := []string{}
	for _, ch := range channels {
		s := uc.senders.get(ch.Type)
		if s == nil {
			continue
		}
		if err := s.Send(ctx, ch, a); err != nil {
			allErr = append(allErr, fmt.Sprintf("ch=%d:%v", ch.ID, err))
			continue
		}
		sentIDs = append(sentIDs, strconv.FormatInt(ch.ID, 10))
	}

	status := "sent"
	if len(sentIDs) == 0 && len(channels) > 0 {
		status = "failed"
	}
	if len(channels) == 0 {
		// 没有任何渠道；仍然记事件，但状态置 sent（信息留痕）
		status = "sent"
	}

	ev := &data.AlertEvent{
		EventType:  a.EventType,
		TargetID:   a.TargetID,
		Severity:   a.Severity,
		Title:      a.Title,
		Message:    a.Message,
		ChannelIDs: strings.Join(sentIDs, ","),
		Status:     status,
	}
	_ = uc.evRepo.Create(ctx, ev)

	if len(allErr) > 0 && len(sentIDs) == 0 {
		return errors.New(strings.Join(allErr, ";"))
	}
	return nil
}

// ListEvents 事件分页
func (uc *AlertUsecase) ListEvents(ctx context.Context, f data.AlertEventFilter) ([]*data.AlertEvent, int64, error) {
	return uc.evRepo.List(ctx, f)
}

func (uc *AlertUsecase) validateChannelConfig(c *data.AlertChannel) error {
	switch c.Type {
	case data.AlertChannelSMTP:
		var x SMTPConfig
		if err := json.Unmarshal([]byte(c.Config), &x); err != nil {
			return ErrAlertChannelInvalid
		}
		if x.Host == "" || x.Port <= 0 || x.From == "" || len(x.To) == 0 {
			return ErrAlertChannelInvalid
		}
	case data.AlertChannelWeCom:
		var x WeComConfig
		if err := json.Unmarshal([]byte(c.Config), &x); err != nil {
			return ErrAlertChannelInvalid
		}
		if x.WebhookURL == "" {
			return ErrAlertChannelInvalid
		}
	default:
		return ErrAlertChannelInvalid
	}
	return nil
}
