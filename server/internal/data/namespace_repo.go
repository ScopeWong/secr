package data

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// Namespace 命名空间表
type Namespace struct {
	ID          int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string    `gorm:"type:varchar(64);uniqueIndex;not null" json:"name"`
	Description string    `gorm:"type:varchar(255)" json:"description"`
	CreatedBy   string    `gorm:"type:varchar(64)" json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// NamespaceNode 命名空间-节点绑定表（联合主键）
type NamespaceNode struct {
	NamespaceID int64     `gorm:"primaryKey" json:"namespace_id"`
	NodeID      int64     `gorm:"primaryKey" json:"node_id"`
	CreatedAt   time.Time `json:"created_at"`
}

// TableName 定制表名
func (NamespaceNode) TableName() string { return "namespace_nodes" }

// NamespaceRepo 命名空间仓储
type NamespaceRepo struct {
	db *gorm.DB
}

func NewNamespaceRepo(d *Data) *NamespaceRepo { return &NamespaceRepo{db: d.DB} }

// Create 创建（重名返回 ErrNamespaceDuplicate）
func (r *NamespaceRepo) Create(ctx context.Context, ns *Namespace) error {
	// 先查重
	var cnt int64
	// 参数化查询，避免 SQL 注入
	if err := r.db.WithContext(ctx).Model(&Namespace{}).
		Where("name = ?", ns.Name).Count(&cnt).Error; err != nil {
		return err
	}
	if cnt > 0 {
		return ErrNamespaceDuplicate
	}
	return r.db.WithContext(ctx).Create(ns).Error
}

// FindByID 主键查找
func (r *NamespaceRepo) FindByID(ctx context.Context, id int64) (*Namespace, error) {
	var ns Namespace
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&ns).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ns, nil
}

// FindByName 按名查找
func (r *NamespaceRepo) FindByName(ctx context.Context, name string) (*Namespace, error) {
	var ns Namespace
	err := r.db.WithContext(ctx).Where("name = ?", name).First(&ns).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ns, nil
}

// Update 更新（仅描述）
func (r *NamespaceRepo) Update(ctx context.Context, id int64, fields map[string]any) error {
	fields["updated_at"] = time.Now()
	return r.db.WithContext(ctx).Model(&Namespace{}).
		Where("id = ?", id).Updates(fields).Error
}

// NamespaceFilter 列表筛选
type NamespaceFilter struct {
	Keyword string
	Page    int
	Size    int
}

// List 分页列表
func (r *NamespaceRepo) List(ctx context.Context, f NamespaceFilter) ([]*Namespace, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size <= 0 || f.Size > 200 {
		f.Size = 20
	}
	q := r.db.WithContext(ctx).Model(&Namespace{})
	if f.Keyword != "" {
		// 参数化 LIKE，避免 SQL 注入
		kw := "%" + f.Keyword + "%"
		q = q.Where("name LIKE ? OR description LIKE ?", kw, kw)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*Namespace
	err := q.Order("id DESC").
		Offset((f.Page - 1) * f.Size).
		Limit(f.Size).
		Find(&list).Error
	return list, total, err
}

// DeleteByID 删除命名空间
func (r *NamespaceRepo) DeleteByID(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&Namespace{}).Error
}

// ===================== Bindings =====================

// ReplaceBindings 全量替换命名空间下绑定的节点 IDs
func (r *NamespaceRepo) ReplaceBindings(ctx context.Context, namespaceID int64, nodeIDs []int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 清空原绑定
		if err := tx.Where("namespace_id = ?", namespaceID).Delete(&NamespaceNode{}).Error; err != nil {
			return err
		}
		if len(nodeIDs) == 0 {
			return nil
		}
		now := time.Now()
		bindings := make([]NamespaceNode, 0, len(nodeIDs))
		for _, nid := range nodeIDs {
			bindings = append(bindings, NamespaceNode{NamespaceID: namespaceID, NodeID: nid, CreatedAt: now})
		}
		return tx.Create(&bindings).Error
	})
}

// ListBindingNodeIDs 列出某命名空间绑定的 node 主键 ids
func (r *NamespaceRepo) ListBindingNodeIDs(ctx context.Context, namespaceID int64) ([]int64, error) {
	var ids []int64
	err := r.db.WithContext(ctx).Model(&NamespaceNode{}).
		Where("namespace_id = ?", namespaceID).
		Pluck("node_id", &ids).Error
	return ids, err
}

// ListNodes 列出绑定的节点对象
func (r *NamespaceRepo) ListNodes(ctx context.Context, namespaceID int64) ([]*Node, error) {
	ids, err := r.ListBindingNodeIDs(ctx, namespaceID)
	if err != nil || len(ids) == 0 {
		return []*Node{}, err
	}
	var list []*Node
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Order("id DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// CountByNodeID 给定 node 主键，统计已绑定的命名空间数量（用于删除节点前的关联校验）
func (r *NamespaceRepo) CountByNodeID(ctx context.Context, nodeID int64) (int64, error) {
	var cnt int64
	err := r.db.WithContext(ctx).Model(&NamespaceNode{}).
		Where("node_id = ?", nodeID).Count(&cnt).Error
	return cnt, err
}

// ===================== Errors =====================

// ErrNamespaceDuplicate 命名空间名重复
var ErrNamespaceDuplicate = errors.New("namespace.duplicate")
