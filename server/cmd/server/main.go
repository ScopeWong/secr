package main

import (
	"context"
	"flag"
	stdhttp "net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/data"
	"github.com/secr/server/internal/pkg/i18n"
	"go.uber.org/zap"
)

var configPath = flag.String("config", "configs/server.yaml", "config file path")

// main 入口职责（PR2 wire 化后大幅瘦身）：
//
//  1. 解析 flag / 加载 *conf.Config
//  2. 初始化基础对象：zap logger、*data.Data、i18n bundle、ensure sqlite dir
//  3. 调 initApp(...)（wire 生成）一次性装配 repos→biz→service→server→kratos→sweeper→App
//  4. 启动静态文件子进程（非 kratos）+ sweeper goroutine
//  5. app.Run()
//
// 装配链已迁移至 cmd/server/{wire.go, providers.go, wire_gen.go}；
// biz/service/server 各自定义了 ProviderSet。
func main() {
	flag.Parse()
	log, _ := zap.NewProduction()
	defer log.Sync()

	cfg, err := conf.Load(*configPath)
	if err != nil {
		log.Fatal("load config failed", zap.Error(err))
	}

	if cfg.Data.Database.Driver == "sqlite" || cfg.Data.Database.Driver == "" {
		if dir := filepath.Dir(cfg.Data.Database.Source); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
	}

	d, err := data.New(cfg)
	if err != nil {
		log.Fatal("init data failed", zap.Error(err))
	}

	bundle, err := i18n.New(cfg.Server.I18nDefault)
	if err != nil {
		log.Fatal("init i18n failed", zap.Error(err))
	}

	app, cleanup, err := initApp(cfg, log, bundle, d)
	if err != nil {
		log.Fatal("wire initApp failed", zap.Error(err))
	}
	defer cleanup()

	// 全局配置 seed / backfill：
	//   1) SeedIfAbsent : 首次部署 → 把 yaml policy.cluster/policy.agent.* 默认值写入 global_configs.id=1
	//   2) EnsureCallbackDefaults : 旧版本部署 → 仅对原值为 0 的 Callback 默认重试两字段做回填
	// 两者均不覆盖已存在的非零值，遵守"控制台改过的配置不被 yaml 回滚"原则。
	seedCtx, seedCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if seeded, err := app.GCUC.SeedIfAbsent(seedCtx, buildSeedGlobalConfig(cfg)); err != nil {
		log.Error("seed global config failed", zap.Error(err))
	} else if seeded {
		log.Info("seed global config: inserted yaml defaults into global_configs.id=1")
	}
	if changed, err := app.GCUC.EnsureCallbackDefaults(
		seedCtx,
		int32(cfg.Policy.Cluster.DefaultCallbackMaxRetryNum),
		int32(cfg.Policy.Cluster.DefaultCallbackRetryIntervalMs),
	); err != nil {
		log.Error("ensure callback defaults failed", zap.Error(err))
	} else if changed {
		log.Info("backfill callback defaults into existing global_configs.id=1",
			zap.Int("default_callback_max_retry_num", cfg.Policy.Cluster.DefaultCallbackMaxRetryNum),
			zap.Int("default_callback_retry_interval_ms", cfg.Policy.Cluster.DefaultCallbackRetryIntervalMs),
		)
	}
	seedCancel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go app.Sweeper.Start(ctx)

	if staticSrv != nil {
		go func() {
			log.Info("static http server starting", zap.String("addr", cfg.Server.WebAddr), zap.String("dir", cfg.Server.WebDir))
			if err := staticSrv.ListenAndServe(); err != nil && err != stdhttp.ErrServerClosed {
				log.Error("static http server exit", zap.Error(err))
			}
		}()
	}

	log.Info("kratos app starting",
		zap.String("http_addr", cfg.Server.HTTPAddr),
		zap.String("grpc_addr", cfg.Server.GRPCAddr))
	if err := app.Kratos.Run(); err != nil {
		log.Error("kratos app exit", zap.Error(err))
	}

	if staticSrv != nil {
		shutdownCtx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		_ = staticSrv.Shutdown(shutdownCtx)
	}
}

// buildSeedGlobalConfig 把 server.yaml 中 policy.cluster / policy.agent.{*, ws, oss}
// 默认值映射为 GlobalConfig 单例。
//
// 仅用于首次部署时 seed 到 DB；调用方需配合 GlobalConfigUsecase.SeedIfAbsent，
// 确保已存在的配置不会被 yaml 默认值回滚覆盖。
//
// 字段映射规则：
//   - report_interval 复用 policy.cluster.default_report_interval
//   - node_disable_after_seconds 复用 policy.cluster.node_disable_after_seconds
//   - env_check_cmds 由 []string 用 "\n" 拼接，匹配 GlobalConfig.EnvCheckCmds 的存储格式
//   - resource_threshold_type 取自 policy.cluster.default_resource_threadhold_type（兼容旧 yaml 拼写），
//     空值 / 非 max|min 时按数值反推（min_resource_remain_pct>0 视为 "min"，否则 "max"）
//   - default_callback_max_retry_num / default_callback_retry_interval_ms 来自 policy.cluster；
//     conf.applyDefaults 已确保零值被回填为代码硬编码兜底（2 / 5000），seed 后 DB 即拥有有效值，
//     CallbackDispatcher / CallbackHookDispatcher 在 Snapshot 缺失或字段为 0 时仍会继续回退到
//     biz.DefaultCallback* 常量，保持双重保险。
//   - 其它 oss / agent_ws_* / max_resource_pct 等字段直接复制
func buildSeedGlobalConfig(cfg *conf.Config) *data.GlobalConfig {
	if cfg == nil {
		return nil
	}
	cl := cfg.Policy.Cluster
	ag := cfg.Policy.Agent
	envCmds := ""
	if len(ag.DefaultEnvCheckCmds) > 0 {
		envCmds = strings.Join(ag.DefaultEnvCheckCmds, "\n")
	}
	// 归一化 ResourceThresholdType：仅接受 max | min；其它值按数值反推
	thrType := strings.ToLower(strings.TrimSpace(cl.DefaultResourceThresholdType))
	if thrType != "max" && thrType != "min" {
		if cl.DefaultMinResourceRemainPct > 0 {
			thrType = "min"
		} else {
			thrType = "max"
		}
	}
	return &data.GlobalConfig{
		ReportInterval:          int32(cl.DefaultReportInterval),
		NodeDisableAfterSeconds: int32(cl.NodeDisableAfterSeconds),
		ResourceThresholdType:   thrType,
		MaxResourcePct:          int32(cl.DefaultMaxResourcePct),
		MinResourceRemainPct:    int32(cl.DefaultMinResourceRemainPct),
		HeartbeatPriorityPct:    int32(cl.DefaultHeartbeatPriorityPct),
		MaxWSPerNode:            int32(ag.WS.DefaultMaxWSPerNode),
		LogDir:                  ag.DefaultLogDir,
		EnvCheckCmds:            envCmds,
		TaskMetadataMaxBytes:    int32(ag.DefaultTaskMetadataMaxBytes),
		TaskMetadataPathTemplate: ag.DefaultTaskMetadataPathTemplate,

		OSSEnabled:   ag.OSS.Enabled,
		OSSProvider:  ag.OSS.Provider,
		OSSEndpoint:  ag.OSS.Endpoint,
		OSSRegion:    ag.OSS.Region,
		OSSBucket:    ag.OSS.Bucket,
		OSSAccessKey: ag.OSS.AccessKey,
		OSSSecretKey: ag.OSS.SecretKey,
		OSSPrefix:    ag.OSS.Prefix,
		OSSUseSSL:    ag.OSS.UseSSL,

		AgentWSPort:          int32(ag.WS.WSPort),
		AgentWSSessionSecret: ag.WS.WSSessionSecret,
		AgentWSUseSSL:        ag.WS.WSUseSSL,
		AgentWSCertPEM:       ag.WS.WSCertPEM,
		AgentWSKeyPEM:        ag.WS.WSKeyPEM,

		// Callback 默认重试策略（M11）：seed 到 DB 单例，控制台后续修改不被覆盖。
		DefaultCallbackMaxRetryNum:     int32(cl.DefaultCallbackMaxRetryNum),
		DefaultCallbackRetryIntervalMs: int32(cl.DefaultCallbackRetryIntervalMs),
	}
}
