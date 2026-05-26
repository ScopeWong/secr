// Copyright (c) Secr.
//
// openapi_adapter_config.go — ConfigService Adapter（全局配置 Get/Update）。

package openapisrv

import (
	"context"

	openapipb "github.com/secr/server/api/gen/openapi/v1"
	"github.com/secr/server/internal/service"
)

// ConfigServiceAdapter 全局配置 Get/Update。
type ConfigServiceAdapter struct {
	openapipb.UnimplementedConfigServiceServer
	svc *service.ConfigService
}

func NewConfigServiceAdapter(s *service.ConfigService) *ConfigServiceAdapter {
	return &ConfigServiceAdapter{svc: s}
}

func configDtoToProto(d *service.GlobalConfigDTO) *openapipb.GlobalConfig {
	if d == nil {
		return nil
	}
	cmds := d.EnvCheckCmds
	if cmds == nil {
		cmds = []string{}
	}
	return &openapipb.GlobalConfig{
		ReportInterval:          d.ReportInterval,
		NodeDisableAfterSeconds: d.NodeDisableAfterSeconds,
		ResourceThresholdType:   d.ResourceThresholdType,
		MaxResourcePct:          d.MaxResourcePct,
		MinResourceRemainPct:    d.MinResourceRemainPct,
		HeartbeatPriorityPct:    d.HeartbeatPriorityPct,
		MaxWsPerNode:            d.MaxWSPerNode,
		LogDir:                  d.LogDir,
		EnvCheckCmds:            cmds,
		TaskMetadataMaxBytes:    d.TaskMetadataMaxBytes,

		OssEnabled:   d.OSSEnabled,
		OssProvider:  d.OSSProvider,
		OssEndpoint:  d.OSSEndpoint,
		OssRegion:    d.OSSRegion,
		OssBucket:    d.OSSBucket,
		OssAccessKey: d.OSSAccessKey,
		OssSecretKey: d.OSSSecretKey,
		OssPrefix:    d.OSSPrefix,
		OssUseSsl:    d.OSSUseSSL,

		AgentWsPort:          d.AgentWSPort,
		AgentWsSessionSecret: d.AgentWSSessionSecret,
		AgentWsUseSsl:        d.AgentWSUseSSL,
		AgentWsCertPem:       d.AgentWSCertPEM,
		AgentWsKeyPem:        d.AgentWSKeyPEM,

		TaskMetadataPathTemplate: d.TaskMetadataPathTemplate,

		DefaultCallbackMaxRetryNum:     d.DefaultCallbackMaxRetryNum,
		DefaultCallbackRetryIntervalMs: d.DefaultCallbackRetryIntervalMs,

		AuditEnabled: d.AuditEnabled,
		AlertEnabled: d.AlertEnabled,
	}
}

func (a *ConfigServiceAdapter) Get(ctx context.Context, _ *openapipb.Empty) (*openapipb.GlobalConfig, error) {
	d, err := a.svc.Get(ctx)
	if err != nil {
		return nil, err
	}
	return configDtoToProto(d), nil
}

func (a *ConfigServiceAdapter) Update(ctx context.Context, in *openapipb.GlobalConfig) (*openapipb.OK, error) {
	cmds := in.EnvCheckCmds
	if cmds == nil {
		cmds = []string{}
	}
	if err := a.svc.Update(ctx, &service.UpdateConfigReq{
		ReportInterval:          in.ReportInterval,
		NodeDisableAfterSeconds: in.NodeDisableAfterSeconds,
		ResourceThresholdType:   in.ResourceThresholdType,
		MaxResourcePct:          in.MaxResourcePct,
		MinResourceRemainPct:    in.MinResourceRemainPct,
		HeartbeatPriorityPct:    in.HeartbeatPriorityPct,
		MaxWSPerNode:            in.MaxWsPerNode,
		LogDir:                  in.LogDir,
		EnvCheckCmds:            cmds,
		TaskMetadataMaxBytes:    in.TaskMetadataMaxBytes,

		OSSEnabled:   in.OssEnabled,
		OSSProvider:  in.OssProvider,
		OSSEndpoint:  in.OssEndpoint,
		OSSRegion:    in.OssRegion,
		OSSBucket:    in.OssBucket,
		OSSAccessKey: in.OssAccessKey,
		OSSSecretKey: in.OssSecretKey,
		OSSPrefix:    in.OssPrefix,
		OSSUseSSL:    in.OssUseSsl,

		AgentWSPort:          in.AgentWsPort,
		AgentWSSessionSecret: in.AgentWsSessionSecret,
		AgentWSUseSSL:        in.AgentWsUseSsl,
		AgentWSCertPEM:       in.AgentWsCertPem,
		AgentWSKeyPEM:        in.AgentWsKeyPem,

		TaskMetadataPathTemplate: in.TaskMetadataPathTemplate,

		DefaultCallbackMaxRetryNum:     in.DefaultCallbackMaxRetryNum,
		DefaultCallbackRetryIntervalMs: in.DefaultCallbackRetryIntervalMs,

		AuditEnabled: in.AuditEnabled,
		AlertEnabled: in.AlertEnabled,

		Operator: operatorOf(ctx),
	}); err != nil {
		return nil, err
	}
	return &openapipb.OK{Ok: true}, nil
}
