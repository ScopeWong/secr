package data

import (
	"fmt"

	"github.com/glebarez/sqlite"
	"github.com/secr/server/internal/conf"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Data 持有 *gorm.DB
type Data struct {
	DB *gorm.DB
}

// allModels 所有需要 AutoMigrate 的模型
func allModels() []any {
	return []any{
		&Node{}, &AuditLog{}, &Task{}, &TaskRun{},
		&GlobalConfig{}, &AlertChannel{}, &AlertEvent{}, &CallbackLog{},
		&Namespace{}, &NamespaceNode{},
		&TaskGroup{},
		&AuthKey{},
		&ClusterTask{},
		&CallbackHook{}, &TaskCallbackBinding{},
	}
}

// New 根据 driver 初始化数据库（含自动迁移）
func New(c *conf.Config) (*Data, error) {
	db, err := openDB(c.Data.Database.Driver, c.Data.Database.Source)
	if err != nil {
		return nil, err
	}
	if err := renameLegacyTables(db); err != nil {
		return nil, fmt.Errorf("rename legacy tables: %w", err)
	}
	if err := db.AutoMigrate(allModels()...); err != nil {
		return nil, fmt.Errorf("auto migrate: %w", err)
	}
	return &Data{DB: db}, nil
}

// NewForTest 创建一个内存 sqlite，用于单测（每次调用独立 DB，避免测试间相互污染）
func NewForTest() (*Data, error) {
	db, err := openDB("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(allModels()...); err != nil {
		return nil, err
	}
	return &Data{DB: db}, nil
}

// renameLegacyTables 处理历史表名 → 新表名的幂等迁移。
//
// 当前涉及：
//   - task_callback_hooks → callback_hook（M11.1：去掉 Task 前缀，统一单数命名）
//
// 仅当旧表存在且新表不存在时执行 RENAME；任何一方"状态已正确"都直接跳过，
// 因此对全新部署和已迁移的实例都是零成本 no-op。
func renameLegacyTables(db *gorm.DB) error {
	mig := db.Migrator()
	legacyToNew := map[string]string{
		"task_callback_hooks": "callback_hook",
	}
	for legacy, target := range legacyToNew {
		if !mig.HasTable(legacy) {
			continue
		}
		if mig.HasTable(target) {
			// 极端情况下：新旧表同时存在（如手动建过 target），保留旧表数据需手工处理。
			// 这里保守跳过，避免误覆盖。
			continue
		}
		if err := mig.RenameTable(legacy, target); err != nil {
			return fmt.Errorf("rename %s -> %s: %w", legacy, target, err)
		}
	}
	return nil
}

func openDB(driver, source string) (*gorm.DB, error) {
	cfg := &gorm.Config{Logger: logger.Default.LogMode(logger.Error)}
	switch driver {
	case "sqlite", "":
		return gorm.Open(sqlite.Open(source), cfg)
	case "mysql":
		return gorm.Open(mysql.Open(source), cfg)
	default:
		return nil, fmt.Errorf("unsupported db driver: %s", driver)
	}
}
