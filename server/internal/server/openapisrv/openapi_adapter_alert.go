// Copyright (c) Secr.
//
// openapi_adapter_alert.go — AlertService Adapter（含告警渠道、事件、回调日志）。
//
// 设计：
//   - operator 一律从 ctx 取（server.OperatorFromCtx），不再写死 "system"；
//   - JSON 字段名与 data.AlertChannel / AlertEvent / CallbackLog 严格对齐
//     （前端 types.ts AlertChannel.type / AlertEvent.severity 等）；
//   - ListCallbacksByTask 入参是任务数字主键 id，先 Get(int64) 拿 task_id
//     再委托 CallbackLogRepo.ListByTask(taskID) — 等价旧 fallback 行为。

package openapisrv

import (
	"context"
	"encoding/json"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

// AlertServiceAdapter 实现 openapipb.AlertServiceServer。
//
// 依赖：
//   - svc:      *service.AlertService（渠道 / 事件）
//   - callback: *service.CallbackLogService（回调日志）
//   - tasks:    *service.ConsoleTaskService（id → task_id 翻译）
type AlertServiceAdapter struct {
	openapipb.UnimplementedAlertServiceServer
	svc      *service.AlertService
	callback *service.CallbackLogService
	tasks    *service.ConsoleTaskService
}

// NewAlertServiceAdapter 构造 AlertService adapter。
func NewAlertServiceAdapter(
	svc *service.AlertService,
	callback *service.CallbackLogService,
	tasks *service.ConsoleTaskService,
) *AlertServiceAdapter {
	return &AlertServiceAdapter{svc: svc, callback: callback, tasks: tasks}
}

// =================== Channel ===================

// alertChannelToProto 把 data.AlertChannel（含 JSON 字符串 Config）转成
// proto AlertChannel：config 字段按 c.Type 装入 oneof（Smtp / Wecombot）。
//
// 注意：Wecombot.HookUrl 与存储 JSON 中的 webhook_url 对应（仅 proto 字段名变更）。
func alertChannelToProto(c *data.AlertChannel) *openapipb.AlertChannel {
	if c == nil {
		return nil
	}
	out := &openapipb.AlertChannel{
		Id:        c.ID,
		Name:      c.Name,
		Type:      c.Type,
		Enabled:   c.Enabled,
		CreatedAt: fmtTime(c.CreatedAt),
		UpdatedAt: fmtTime(c.UpdatedAt),
	}
	if c.Config == "" {
		return out
	}
	switch c.Type {
	case data.AlertChannelSMTP:
		var x struct {
			Host     string   `json:"host"`
			Port     int32    `json:"port"`
			Username string   `json:"username"`
			Password string   `json:"password"`
			From     string   `json:"from"`
			To       []string `json:"to"`
			UseTLS   bool     `json:"use_tls"`
			UseSSL   bool     `json:"use_ssl"`
		}
		_ = json.Unmarshal([]byte(c.Config), &x)
		out.Config = &openapipb.AlertConfig{
			Config: &openapipb.AlertConfig_Smtp{
				Smtp: &openapipb.Smtp{
					Host:     x.Host,
					Port:     x.Port,
					Username: x.Username,
					Password: x.Password,
					From:     x.From,
					To:       x.To,
					UseTls:   x.UseTLS,
					UseSsl:   x.UseSSL,
				},
			},
		}
	case data.AlertChannelWeCom:
		var x struct {
			WebhookURL string `json:"webhook_url"`
		}
		_ = json.Unmarshal([]byte(c.Config), &x)
		out.Config = &openapipb.AlertConfig{
			Config: &openapipb.AlertConfig_Wecombot{
				Wecombot: &openapipb.Wecombot{HookUrl: x.WebhookURL},
			},
		}
	}
	return out
}

// configJSONFromProto 从 proto oneof config 拼出存储用 JSON 字符串。
//
// 字段名与 biz.SMTPConfig / WecomConfig 严格对齐（snake_case，企微仍用 webhook_url）。
//
// 返回 nil 表示「不更新 config」（用于仅切启停等场景，前端只回传 enabled，
// type 与 config 都缺省）；service 层 `len(Config) == 0` 时跳过 config 列。
func configJSONFromProto(in *openapipb.AlertChannel) []byte {
	if in == nil {
		return nil
	}
	cfg := in.GetConfig()
	if cfg == nil {
		// 没带 config 视为不更新（与之前 type=="" 语义保持一致）。
		return nil
	}
	switch in.Type {
	case data.AlertChannelSMTP:
		s := cfg.GetSmtp()
		if s == nil {
			s = &openapipb.Smtp{}
		}
		b, _ := json.Marshal(map[string]any{
			"host":     s.Host,
			"port":     int(s.Port),
			"username": s.Username,
			"password": s.Password,
			"from":     s.From,
			"to":       s.To,
			"use_tls":  s.UseTls,
			"use_ssl":  s.UseSsl,
		})
		return b
	case data.AlertChannelWeCom:
		w := cfg.GetWecombot()
		if w == nil {
			w = &openapipb.Wecombot{}
		}
		b, _ := json.Marshal(map[string]any{
			"webhook_url": w.HookUrl,
		})
		return b
	}
	// type 缺省 / 未知：不更新 config。
	return nil
}

func (a *AlertServiceAdapter) ListChannels(ctx context.Context, _ *openapipb.Empty) (*openapipb.AlertChannelList, error) {
	channels, err := a.svc.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*openapipb.AlertChannel, 0, len(channels))
	for _, c := range channels {
		list = append(list, alertChannelToProto(c))
	}
	return &openapipb.AlertChannelList{
		List:  list,
		Total: int64(len(list)),
	}, nil
}

// CreateChannel 入参为平铺字段；适配器按 type 重新拼装 JSON config，再下发到 service。
func (a *AlertServiceAdapter) CreateChannel(ctx context.Context, in *openapipb.AlertChannel) (*openapipb.AlertChannel, error) {
	c, err := a.svc.CreateChannel(ctx, &service.AlertChannelReq{
		Name:     in.Name,
		Type:     in.Type,
		Enabled:  in.Enabled,
		Config:   configJSONFromProto(in),
		Operator: operatorOf(ctx),
	})
	if err != nil {
		return nil, err
	}
	return alertChannelToProto(c), nil
}

func (a *AlertServiceAdapter) UpdateChannel(ctx context.Context, in *openapipb.AlertChannel) (*openapipb.OK, error) {
	// 全量替换语义：name / enabled / config 都跟随入参。
	name := in.Name
	enabled := in.Enabled
	if err := a.svc.UpdateChannel(ctx, &service.UpdateChannelReq{
		ID:       in.Id,
		Name:     &name,
		Enabled:  &enabled,
		Config:   configJSONFromProto(in),
		Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *AlertServiceAdapter) DeleteChannel(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.DeleteChannel(ctx, in.Id, operatorOf(ctx)); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

func (a *AlertServiceAdapter) TestChannel(ctx context.Context, in *openapipb.GetByIDReq) (*openapipb.OK, error) {
	if err := a.svc.TestSend(ctx, in.Id); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}

// =================== Event ===================

func (a *AlertServiceAdapter) ListEvents(ctx context.Context, in *openapipb.ListAlertEventsReq) (*openapipb.AlertEventList, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.ListEvents(ctx, &service.ListAlertEventsReq{
		EventType: in.EventType,
		TargetID:  in.TargetId,
		Page:      page,
		Size:      size,
	})
	if err != nil {
		return nil, err
	}
	list := make([]*openapipb.AlertEvent, 0, len(resp.List))
	for _, e := range resp.List {
		list = append(list, &openapipb.AlertEvent{
			Id:         e.ID,
			EventType:  e.EventType,
			TargetId:   e.TargetID,
			Severity:   e.Severity,
			Title:      e.Title,
			Message:    e.Message,
			ChannelIds: e.ChannelIDs,
			Status:     e.Status,
			CreatedAt:  fmtTime(e.CreatedAt),
		})
	}
	return &openapipb.AlertEventList{
		List:  list,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}

// =================== Callback Log ===================

// ListCallbacksByTask 入参 id 是任务数字主键；
// CallbackLogRepo.ListByTask 接受字符串 task_id，所以先 Get(int64) 翻译。
func (a *AlertServiceAdapter) ListCallbacksByTask(ctx context.Context, in *openapipb.ListCallbacksByTaskReq) (*openapipb.ListCallbacksResp, error) {
	t, err := a.tasks.Get(ctx, in.Id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, server.ErrNotFound("task.not_found")
	}
	logs, err := a.callback.ListByTask(ctx, t.TaskID)
	if err != nil {
		return nil, err
	}
	list := make([]*openapipb.CallbackLog, 0, len(logs))
	for _, l := range logs {
		list = append(list, &openapipb.CallbackLog{
			Id:         l.ID,
			TaskId:     l.TaskID,
			Url:        l.URL,
			Status:     l.Status,
			Attempts:   l.Attempts,
			HttpStatus: l.HTTPStatus,
			RespBody:   l.RespBody,
			Error:      l.Error,
			CreatedAt:  fmtTime(l.CreatedAt),
		})
	}
	return &openapipb.ListCallbacksResp{List: list, Total: int64(len(list))}, nil
}
