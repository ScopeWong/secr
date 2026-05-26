package biz

import (
	"context"
	"testing"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/conf"
	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newConfigTestUC(t *testing.T) *GlobalConfigUsecase {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	repo := data.NewGlobalConfigRepo(d)
	rec := audit.New(data.NewAuditRepo(d))
	cfg := &conf.Config{}
	cfg.Policy.Cluster.DefaultReportInterval = 5
	cfg.Policy.Cluster.NodeDisableAfterSeconds = 60
	cfg.Policy.Agent.DefaultEnvCheckCmds = []string{"which docker", "which python3"}
	return NewGlobalConfigUsecase(repo, rec, cfg)
}

// TC-Config-001: 未写入时 Get 返回默认值
func TestConfig_Get_Default(t *testing.T) {
	uc := newConfigTestUC(t)
	snap, err := uc.Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int32(5), snap.ReportInterval)
	assert.Equal(t, int32(60), snap.NodeDisableAfterSeconds)
	assert.Equal(t, []string{"which docker", "which python3"}, snap.EnvCheckCmds)
}

// TC-Config-002: Update 成功后 Get 命中持久化值
func TestConfig_Update_Then_Get(t *testing.T) {
	uc := newConfigTestUC(t)
	require.NoError(t, uc.Update(context.Background(), &data.GlobalConfig{
		ReportInterval:          10,
		NodeDisableAfterSeconds: 120,
		MaxResourcePct:          80,
		LogDir:                  "/var/log/secr",
		EnvCheckCmds:            "which java\nwhich go\n  \nwhich node",
	}, "alice"))

	snap, err := uc.Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int32(10), snap.ReportInterval)
	assert.Equal(t, int32(120), snap.NodeDisableAfterSeconds)
	assert.Equal(t, int32(80), snap.MaxResourcePct)
	assert.Equal(t, int32(0), snap.MinResourceRemainPct)
	assert.Equal(t, "/var/log/secr", snap.LogDir)
	assert.Equal(t, []string{"which java", "which go", "which node"}, snap.EnvCheckCmds)
}

// TC-Config-003: max/min 互斥
func TestConfig_Update_ThresholdConflict(t *testing.T) {
	uc := newConfigTestUC(t)
	err := uc.Update(context.Background(), &data.GlobalConfig{
		MaxResourcePct: 80, MinResourceRemainPct: 20,
	}, "alice")
	assert.ErrorIs(t, err, ErrConfigThresholdConflict)
}

// TC-Config-004: 范围校验（0-100）
func TestConfig_Update_RangeInvalid(t *testing.T) {
	uc := newConfigTestUC(t)
	err := uc.Update(context.Background(), &data.GlobalConfig{MaxResourcePct: 150}, "alice")
	assert.ErrorIs(t, err, ErrConfigInvalid)

	err = uc.Update(context.Background(), &data.GlobalConfig{MinResourceRemainPct: -1}, "alice")
	assert.ErrorIs(t, err, ErrConfigInvalid)

	err = uc.Update(context.Background(), &data.GlobalConfig{ReportInterval: -5}, "alice")
	assert.ErrorIs(t, err, ErrConfigInvalid)
}

// TC-Config-005: 空入参
func TestConfig_Update_NilInput(t *testing.T) {
	uc := newConfigTestUC(t)
	assert.ErrorIs(t, uc.Update(context.Background(), nil, "alice"), ErrInvalidParam)
}

// TC-Config-006: 仅写 Min 不冲突
func TestConfig_Update_OnlyMin(t *testing.T) {
	uc := newConfigTestUC(t)
	require.NoError(t, uc.Update(context.Background(), &data.GlobalConfig{
		MinResourceRemainPct: 30,
	}, "alice"))
	snap, _ := uc.Get(context.Background())
	assert.Equal(t, int32(30), snap.MinResourceRemainPct)
	assert.Equal(t, int32(0), snap.MaxResourcePct)
}

// TC-Config-007: SeedIfAbsent 首次启动时应写入 yaml 默认值
func TestConfig_Seed_FirstBoot(t *testing.T) {
	uc := newConfigTestUC(t)
	seeded, err := uc.SeedIfAbsent(context.Background(), &data.GlobalConfig{
		ReportInterval:       15,
		MaxWSPerNode:         64,
		LogDir:               "/var/log/secr",
		AgentWSPort:          18081,
		AgentWSSessionSecret: "seed-secret",
		OSSEnabled:           true,
		OSSProvider:          "minio",
		OSSBucket:            "logs",
	})
	require.NoError(t, err)
	assert.True(t, seeded, "首次启动应 seed 一行")

	snap, err := uc.Get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int32(15), snap.ReportInterval)
	assert.Equal(t, int32(64), snap.MaxWSPerNode)
	assert.Equal(t, "/var/log/secr", snap.LogDir)
	assert.Equal(t, int32(18081), snap.AgentWSPort)
	assert.Equal(t, "seed-secret", snap.AgentWSSessionSecret)
	assert.True(t, snap.OSSEnabled)
	assert.Equal(t, "minio", snap.OSSProvider)
	assert.Equal(t, "logs", snap.OSSBucket)
}

// TC-Config-008: SeedIfAbsent 已存在 -> 跳过，不覆盖运维改过的值
func TestConfig_Seed_SkipWhenExists(t *testing.T) {
	uc := newConfigTestUC(t)
	// 先模拟运维通过控制台改过：MaxWSPerNode=99，LogDir=/custom
	require.NoError(t, uc.Update(context.Background(), &data.GlobalConfig{
		MaxWSPerNode: 99,
		LogDir:       "/custom",
	}, "alice"))

	seeded, err := uc.SeedIfAbsent(context.Background(), &data.GlobalConfig{
		MaxWSPerNode: 8,         // 试图覆盖
		LogDir:       "/yaml",   // 试图覆盖
	})
	require.NoError(t, err)
	assert.False(t, seeded, "已存在不应再次 seed")

	// 实际仍为运维设的值，未被 yaml 覆盖
	snap, _ := uc.Get(context.Background())
	assert.Equal(t, int32(99), snap.MaxWSPerNode)
	assert.Equal(t, "/custom", snap.LogDir)
}

// TC-Config-009: SeedIfAbsent defaults 为 nil -> noop
func TestConfig_Seed_NilDefaults(t *testing.T) {
	uc := newConfigTestUC(t)
	seeded, err := uc.SeedIfAbsent(context.Background(), nil)
	require.NoError(t, err)
	assert.False(t, seeded)
}
