// Copyright (c) Secr.
//
// openapi_adapter_audit.go — AuditService Adapter（审计日志列表查询）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/service"
)

type AuditServiceAdapter struct {
	openapipb.UnimplementedAuditServiceServer
	svc *service.AuditService
}

func NewAuditServiceAdapter(s *service.AuditService) *AuditServiceAdapter {
	return &AuditServiceAdapter{svc: s}
}

func (a *AuditServiceAdapter) List(ctx context.Context, in *openapipb.ListAuditReq) (*openapipb.ListAuditResp, error) {
	page, size := pageOf(in.Page)
	resp, err := a.svc.List(ctx, &service.ListAuditReq{
		Operator:   in.Operator,
		Action:     in.Action,
		TargetType: in.TargetType,
		TargetID:   in.TargetId,
		StartAt:    in.StartAt,
		EndAt:      in.EndAt,
		Page:       page,
		Size:       size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*openapipb.AuditRecord, 0, len(resp.List))
	for _, r := range resp.List {
		out = append(out, &openapipb.AuditRecord{
			Id:         r.ID,
			Operator:   r.Operator,
			Action:     r.Action,
			TargetType: r.TargetType,
			TargetId:   r.TargetID,
			Detail:     r.Detail,
			CreatedAt:  fmtTime(r.CreatedAt),
		})
	}
	return &openapipb.ListAuditResp{
		List:  out,
		Total: resp.Total,
		Page:  int32(resp.Page),
		Size:  int32(resp.Size),
	}, nil
}
