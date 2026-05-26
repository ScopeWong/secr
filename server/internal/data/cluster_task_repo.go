package data

import (
	"context"
	"time"
)

// ClusterTask 集群级任务（步骤 6）：
//   - kind=install_agent：远程 SSH 安装 agent
//
// 历史说明：早期还有 kind=upload_log（server 拉日志写 OSS），现已改为
// 由 Agent 自身经 WS 指令 `log_upload` 直接上传，server 不再持有 OSS 客户端。
//
// Status 单调演进：pending → running → success | failed
const (
	ClusterTaskKindInstallAgent = "install_agent"

	ClusterTaskStatusPending = "pending"
	ClusterTaskStatusRunning = "running"
	ClusterTaskStatusSuccess = "success"
	ClusterTaskStatusFailed  = "failed"
)

// ClusterTask 表
type ClusterTask struct {
	ID        int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Kind      string    `gorm:"type:varchar(32);not null;index" json:"kind"`
	Status    string    `gorm:"type:varchar(16);not null;index;default:'pending'" json:"status"`
	Progress  int32     `gorm:"default:0" json:"progress"` // 0~100
	Target    string    `gorm:"type:text" json:"target"`   // JSON：host/port/user 等
	Log       string    `gorm:"type:text" json:"log"`      // 累积日志，行序
	Result    string    `gorm:"type:text" json:"result"`   // 任务最终产物（如 presigned URL）
	Operator  string    `gorm:"type:varchar(64);index" json:"operator"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ClusterTaskRepo 仓储接口
type ClusterTaskRepo interface {
	Create(ctx context.Context, t *ClusterTask) error
	FindByID(ctx context.Context, id int64) (*ClusterTask, error)
	List(ctx context.Context, kind, status string, page, size int) ([]*ClusterTask, int64, error)
	UpdateStatus(ctx context.Context, id int64, status string, progress int32) error
	AppendLog(ctx context.Context, id int64, line string) error
	SetResult(ctx context.Context, id int64, result string) error
}

type clusterTaskRepo struct{ d *Data }

// NewClusterTaskRepo 构造
func NewClusterTaskRepo(d *Data) ClusterTaskRepo { return &clusterTaskRepo{d: d} }

func (r *clusterTaskRepo) Create(ctx context.Context, t *ClusterTask) error {
	return r.d.DB.WithContext(ctx).Create(t).Error
}

func (r *clusterTaskRepo) FindByID(ctx context.Context, id int64) (*ClusterTask, error) {
	var out ClusterTask
	if err := r.d.DB.WithContext(ctx).First(&out, id).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *clusterTaskRepo) List(ctx context.Context, kind, status string, page, size int) ([]*ClusterTask, int64, error) {
	if page < 1 {
		page = 1
	}
	if size <= 0 || size > 200 {
		size = 20
	}
	q := r.d.DB.WithContext(ctx).Model(&ClusterTask{})
	if kind != "" {
		q = q.Where("kind = ?", kind)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*ClusterTask
	if err := q.Order("id DESC").
		Limit(size).Offset((page - 1) * size).
		Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func (r *clusterTaskRepo) UpdateStatus(ctx context.Context, id int64, status string, progress int32) error {
	return r.d.DB.WithContext(ctx).
		Model(&ClusterTask{}).Where("id = ?", id).
		Updates(map[string]any{
			"status":     status,
			"progress":   progress,
			"updated_at": time.Now(),
		}).Error
}

func (r *clusterTaskRepo) AppendLog(ctx context.Context, id int64, line string) error {
	// 用 SQL 表达式追加，避免读-改-写竞态。
	// 不同方言对字符串拼接函数不一致：
	//   sqlite/mysql 都支持 CONCAT(...)；为简单起见仍用 ||(sqlite)/CONCAT(mysql)
	// 这里走"读-改-写 + 长度截断"，量不大且单写者足以承受。
	t, err := r.FindByID(ctx, id)
	if err != nil {
		return err
	}
	const maxLogBytes = 64 * 1024
	newLog := t.Log + line + "\n"
	if len(newLog) > maxLogBytes {
		// 截掉前面，保留末尾
		newLog = "...(truncated)\n" + newLog[len(newLog)-maxLogBytes:]
	}
	return r.d.DB.WithContext(ctx).
		Model(&ClusterTask{}).Where("id = ?", id).
		Updates(map[string]any{
			"log":        newLog,
			"updated_at": time.Now(),
		}).Error
}

func (r *clusterTaskRepo) SetResult(ctx context.Context, id int64, result string) error {
	return r.d.DB.WithContext(ctx).
		Model(&ClusterTask{}).Where("id = ?", id).
		Update("result", result).Error
}
