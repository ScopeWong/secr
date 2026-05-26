package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// NodeRepo 节点仓储
type NodeRepo struct {
	db *gorm.DB
}

func NewNodeRepo(d *Data) *NodeRepo { return &NodeRepo{db: d.DB} }

// FindByNodeID 按 node_id 查找
func (r *NodeRepo) FindByNodeID(ctx context.Context, nodeID string) (*Node, error) {
	var n Node
	// 参数化查询，避免 SQL 注入
	err := r.db.WithContext(ctx).Where("node_id = ?", nodeID).First(&n).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// FindByIPLatest 按 IP 查找最近一次心跳的节点
// 用于 Agent 在丢失 state_file（node_id 为空）情况下重新注册时复用同 IP 的现有记录，
// 避免同一台机器在 nodes 表中堆积多条 node_id 不同的"僵尸"记录。
func (r *NodeRepo) FindByIPLatest(ctx context.Context, ip string) (*Node, error) {
	if ip == "" {
		return nil, nil
	}
	var n Node
	// 参数化查询，避免 SQL 注入
	err := r.db.WithContext(ctx).
		Where("ip = ?", ip).
		Order("last_heartbeat_at DESC").
		Order("id DESC").
		First(&n).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// FindByID 按主键
func (r *NodeRepo) FindByID(ctx context.Context, id int64) (*Node, error) {
	var n Node
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&n).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// Create 创建
func (r *NodeRepo) Create(ctx context.Context, n *Node) error {
	return r.db.WithContext(ctx).Create(n).Error
}

// Save 全量保存
func (r *NodeRepo) Save(ctx context.Context, n *Node) error {
	return r.db.WithContext(ctx).Save(n).Error
}

// UpdateHeartbeat 更新心跳与资源（原子）
func (r *NodeRepo) UpdateHeartbeat(ctx context.Context, nodeID string, fields map[string]any) error {
	fields["updated_at"] = time.Now()
	return r.db.WithContext(ctx).Model(&Node{}).
		Where("node_id = ?", nodeID).
		Updates(fields).Error
}

// UpdateStatus 更新状态
func (r *NodeRepo) UpdateStatus(ctx context.Context, id int64, status int32, reason string) error {
	return r.db.WithContext(ctx).Model(&Node{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":         status,
			"disable_reason": reason,
			"updated_at":     time.Now(),
		}).Error
}

// Delete 删除
func (r *NodeRepo) Delete(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&Node{}).Error
}

// ListFilter 列表筛选条件
type ListFilter struct {
	Status  *int32
	Keyword string // 匹配 ip / hostname / node_id
	Page    int
	Size    int
}

// List 分页列表
func (r *NodeRepo) List(ctx context.Context, f ListFilter) ([]*Node, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}

	q := r.db.WithContext(ctx).Model(&Node{})
	if f.Status != nil {
		q = q.Where("status = ?", *f.Status)
	}
	if f.Keyword != "" {
		// 参数化 LIKE，避免 SQL 注入
		kw := "%" + f.Keyword + "%"
		q = q.Where("ip LIKE ? OR hostname LIKE ? OR node_id LIKE ?", kw, kw, kw)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var list []*Node
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

// ListEnabled 列出当前启用的节点（调度池）
func (r *NodeRepo) ListEnabled(ctx context.Context) ([]*Node, error) {
	var list []*Node
	err := r.db.WithContext(ctx).
		Where("status = ?", NodeStatusEnabled).
		Order("id ASC").
		Find(&list).Error
	return list, err
}

// FindEnabledByNodeID 仅当 node_id 存在且为 enabled 才返回
func (r *NodeRepo) FindEnabledByNodeID(ctx context.Context, nodeID string) (*Node, error) {
	n, err := r.FindByNodeID(ctx, nodeID)
	if err != nil || n == nil {
		return n, err
	}
	if n.Status != NodeStatusEnabled {
		return nil, nil
	}
	return n, nil
}

// IncRunningTasks 原子增减节点上的运行任务数（用于计数提示）
func (r *NodeRepo) IncRunningTasks(ctx context.Context, nodeID string, delta int32) error {
	return r.db.WithContext(ctx).Model(&Node{}).
		Where("node_id = ?", nodeID).
		UpdateColumn("running_tasks", gorm.Expr("running_tasks + ?", delta)).Error
}

// MarkOfflineExpired 把心跳超时的节点置为离线（仅当前为 enabled）
// 返回受影响节点 列表（id+node_id），便于审计 / 告警
func (r *NodeRepo) MarkOfflineExpired(ctx context.Context, before time.Time) ([]*Node, error) {
	var nodes []*Node
	err := r.db.WithContext(ctx).
		Where("status = ? AND last_heartbeat_at < ?", NodeStatusEnabled, before).
		Find(&nodes).Error
	if err != nil || len(nodes) == 0 {
		return nodes, err
	}
	ids := make([]int64, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	err = r.db.WithContext(ctx).Model(&Node{}).
		Where("id IN ?", ids).
		Updates(map[string]any{
			"status":     NodeStatusOffline,
			"updated_at": time.Now(),
		}).Error
	return nodes, err
}

// UpdateWSAddr 心跳上报 WS 地址
func (r *NodeRepo) UpdateWSAddr(ctx context.Context, nodeID string, wsAddr string) error {
	fields := map[string]any{
		"ws_addr":    wsAddr,
		"updated_at": time.Now(),
	}
	return r.db.WithContext(ctx).Model(&Node{}).
		Where("node_id = ?", nodeID).
		Updates(fields).Error
}

// UpdateWS 开关节点的 WebSocket 功能
func (r *NodeRepo) UpdateWS(ctx context.Context, id int64, wsEnabled bool, wsAllowExec bool) error {
	return r.db.WithContext(ctx).Model(&Node{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"ws_enabled":     wsEnabled,
			"ws_allow_exec":  wsAllowExec,
			"updated_at":     time.Now(),
		}).Error
}

// AuditRepo 审计日志仓储
type AuditRepo struct {
	db *gorm.DB
}

func NewAuditRepo(d *Data) *AuditRepo { return &AuditRepo{db: d.DB} }

func (r *AuditRepo) Create(ctx context.Context, log *AuditLog) error {
	return r.db.WithContext(ctx).Create(log).Error
}

// AuditFilter 多维筛选
type AuditFilter struct {
	Operator   string
	Action     string
	TargetType string
	TargetID   string
	StartAt    time.Time // 含端
	EndAt      time.Time // 含端
	Page       int
	Size       int
}

// ListWithFilter 多维筛选分页
func (r *AuditRepo) ListWithFilter(ctx context.Context, f AuditFilter) ([]*AuditLog, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&AuditLog{})
	if f.Operator != "" {
		q = q.Where("operator = ?", f.Operator)
	}
	if f.Action != "" {
		q = q.Where("action = ?", f.Action)
	}
	if f.TargetType != "" {
		q = q.Where("target_type = ?", f.TargetType)
	}
	if f.TargetID != "" {
		q = q.Where("target_id = ?", f.TargetID)
	}
	if !f.StartAt.IsZero() {
		q = q.Where("created_at >= ?", f.StartAt)
	}
	if !f.EndAt.IsZero() {
		q = q.Where("created_at <= ?", f.EndAt)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*AuditLog
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

func (r *AuditRepo) List(ctx context.Context, page, size int) ([]*AuditLog, int64, error) {
	return r.ListWithFilter(ctx, AuditFilter{Page: page, Size: size})
}
