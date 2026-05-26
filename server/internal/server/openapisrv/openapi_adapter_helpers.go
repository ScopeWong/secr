// Copyright (c) Secr.
//
// openapi_adapter_helpers.go — data.* / service.* 结构体到 openapipb.* 的字段映射函数集中收纳，
// 以及包内多个 adapter 共享的小工具（fmtTime / pageOf / operatorOf 等）。
//
// 实体级别的 *toProto 命名风格：dataXxxToProto / xxxItemToProto；
// 时间字段统一走 fmtTime / fmtTimePtr；
// 列表场景调用方负责 nil → 空 slice 兜底，本文件只做单个实体映射。
package openapisrv

import (
	"context"
	"fmt"
	"strconv"
	"time"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/server"
	"github.com/secr/server/internal/service"
)

// =================== 工具：time / page / operator ===================

// fmtTime 把 time.Time 转 RFC3339；零值返回空串（与旧 fallback 一致）。
func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// fmtTimePtr 把 *time.Time 转 RFC3339；nil / 零值返回空串。
func fmtTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return fmtTime(*t)
}

// pageOf 安全取 PageReq；nil 返回 (0,0)，由 service 走兜底默认。
func pageOf(p *openapipb.PageReq) (page int, size int) {
	if p == nil {
		return 0, 0
	}
	return int(p.Page), int(p.Size)
}

// operatorOf 透出 ctx 中操作者；包内复用，避免每个方法都依赖 server 包。
func operatorOf(ctx context.Context) string {
	return server.OperatorFromCtx(ctx)
}

// =================== Task ===================

// taskDataToProto 把 *data.Task → *openapipb.Task。
func taskDataToProto(t *data.Task) *openapipb.Task {
	if t == nil {
		return nil
	}
	return &openapipb.Task{
		Id:              t.ID,
		TaskId:          t.TaskID,
		NamespaceId:     t.NamespaceID,
		GroupId:         t.GroupID,
		Name:            t.Name,
		Cmd:             t.Cmd,
		CpuLimit:        t.CPULimit,
		MemLimitMb:      t.MemLimitMB,
		TimeoutSec:      t.TimeoutSec,
		TargetMode:      t.TargetMode,
		TargetNodeId:    t.TargetNodeID,
		State:           t.State,
		ScheduledNodeId: t.ScheduledNodeID,
		ExitCode:        t.ExitCode,
		Operator:        t.Operator,
		StartedAt:       fmtTimePtr(t.StartedAt),
		FinishedAt:      fmtTimePtr(t.FinishedAt),
		CallbackUrl:     t.CallbackURL,
		CallbackAuth:    t.CallbackAuth,
		CallbackCred:    t.CallbackCred,
		Metadata:        t.Metadata,
		CreatedAt:       fmtTime(t.CreatedAt),
		UpdatedAt:       fmtTime(t.UpdatedAt),
	}
}

// taskListItemToProto 把 service.TaskListItem → openapipb.Task；带 group_name。
func taskListItemToProto(item *service.TaskListItem) *openapipb.Task {
	if item == nil || item.Task == nil {
		return nil
	}
	p := taskDataToProto(item.Task)
	p.GroupName = item.GroupName
	return p
}

// taskRunToProto 把 *data.TaskRun → *openapipb.TaskRun。
func taskRunToProto(r *data.TaskRun) *openapipb.TaskRun {
	if r == nil {
		return nil
	}
	return &openapipb.TaskRun{
		Id:          r.ID,
		TaskId:      r.TaskID,
		NodeId:      r.NodeID,
		NamespaceId: r.NamespaceID,
		GroupId:     r.GroupID,
		Source:      r.Source,
		State:       r.State,
		ExitCode:    r.ExitCode,
		StdoutUrl:   r.StdoutURL,
		StderrUrl:   r.StderrURL,
		StdoutTail:  r.StdoutTail,
		StderrTail:  r.StderrTail,
		StartedAt:   fmtTimePtr(r.StartedAt),
		FinishedAt:  fmtTimePtr(r.FinishedAt),
		CreatedAt:   fmtTime(r.CreatedAt),
		UpdatedAt:   fmtTime(r.UpdatedAt),
	}
}

// =================== TaskGroup ===================

// dataTaskGroupToProto 把 *data.TaskGroup → *openapipb.TaskGroup。
func dataTaskGroupToProto(g *data.TaskGroup) *openapipb.TaskGroup {
	if g == nil {
		return nil
	}
	return &openapipb.TaskGroup{
		Id:          g.ID,
		GroupId:     g.GroupID,
		Name:        g.Name,
		Description: g.Description,
		NamespaceId: g.NamespaceID,
		State:       g.State,
		Operator:    g.Operator,
		CpuLimit:    g.CPULimit,
		MemLimitMb:  g.MemLimitMB,
		SubmittedAt: fmtTimePtr(g.SubmittedAt),
		FinishedAt:  fmtTimePtr(g.FinishedAt),
		CreatedAt:   fmtTime(g.CreatedAt),
		UpdatedAt:   fmtTime(g.UpdatedAt),
	}
}

// taskGroupToProto 列表场景使用，等价于 dataTaskGroupToProto（保留独立命名便于调用点对齐）。
func taskGroupToProto(g *data.TaskGroup) *openapipb.TaskGroup {
	return dataTaskGroupToProto(g)
}

// =================== ClusterTask ===================

// dataClusterTaskToProtoTyped 把 *data.ClusterTask → *openapipb.ClusterTask。
func dataClusterTaskToProtoTyped(t *data.ClusterTask) *openapipb.ClusterTask {
	if t == nil {
		return nil
	}
	return &openapipb.ClusterTask{
		Id:        t.ID,
		Kind:      t.Kind,
		Status:    t.Status,
		Progress:  t.Progress,
		Target:    t.Target,
		Log:       t.Log,
		Result:    t.Result,
		Operator:  t.Operator,
		CreatedAt: fmtTime(t.CreatedAt),
		UpdatedAt: fmtTime(t.UpdatedAt),
	}
}

// =================== Instance ===================

// instanceItemToProto 把 service.InstanceItem → *openapipb.Instance。
func instanceItemToProto(item *service.InstanceItem) *openapipb.Instance {
	if item == nil || item.TaskRun == nil {
		return nil
	}
	r := item.TaskRun
	return &openapipb.Instance{
		Id:            r.ID,
		TaskId:        r.TaskID,
		NodeId:        r.NodeID,
		NamespaceId:   r.NamespaceID,
		GroupId:       r.GroupID,
		Source:        r.Source,
		State:         r.State,
		ExitCode:      r.ExitCode,
		StdoutUrl:     r.StdoutURL,
		StderrUrl:     r.StderrURL,
		StdoutTail:    r.StdoutTail,
		StderrTail:    r.StderrTail,
		StartedAt:     fmtTimePtr(r.StartedAt),
		FinishedAt:    fmtTimePtr(r.FinishedAt),
		CreatedAt:     fmtTime(r.CreatedAt),
		UpdatedAt:     fmtTime(r.UpdatedAt),
		TaskName:      item.TaskName,
		GroupName:     item.GroupName,
		GroupBizId:    item.GroupBizID,
		NamespaceName: item.NamespaceName,
	}
}

// =================== 通用：string / DSN ===================

// parseInt64 把字符串解析为 int64；空串或非法返回错误（调用方自行决定是否兜底）。
func parseInt64(s string) (int64, error) { return strconv.ParseInt(s, 10, 64) }

// buildMySQLDSN 把 proto CallbackMySQL 结构化字段拼成 go-sql-driver/mysql DSN
// 格式："user:pass@tcp(host:port)/database?parseTime=true&loc=Local"。
// host/port 缺省时分别用 "127.0.0.1" / 3306；password 内含 @ 等特殊字符由调用方负责
// 自行 URL-encode（前端通常先 encode 后传入）。
func buildMySQLDSN(m *openapipb.CallbackMySQL) string {
	if m == nil {
		return ""
	}
	host := m.GetHost()
	if host == "" {
		host = "127.0.0.1"
	}
	port := int(m.GetPort())
	if port <= 0 {
		port = 3306
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?parseTime=true&loc=Local",
		m.GetUsername(), m.GetPassword(), host, port, m.GetDatabase())
}

// =================== CallbackHook（M11） ===================

// callbackHookToProto 把 *data.CallbackHook → *openapipb.CallbackHook；
// config_json 同步返回原文，前端按 type 自行 parse 即可。
func callbackHookToProto(h *data.CallbackHook) *openapipb.CallbackHook {
	if h == nil {
		return nil
	}
	return &openapipb.CallbackHook{
		Id:                       h.ID,
		Name:                     h.Name,
		Type:                     h.Type,
		ConfigJson:               h.ConfigJSON,
		Hash:                     h.Hash,
		CreatedAt:                fmtTime(h.CreatedAt),
		UpdatedAt:                fmtTime(h.UpdatedAt),
		MaxRetryNum:              h.MaxRetryNum,
		RetryIntervalMillisecond: h.RetryIntervalMillisecond,
	}
}
