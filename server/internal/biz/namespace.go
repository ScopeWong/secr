package biz

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/secr/server/internal/biz/audit"
	"github.com/secr/server/internal/data"
)

// 业务错误
var (
	ErrNamespaceNotFound           = errors.New("namespace.not_found")
	ErrNamespaceDuplicate          = errors.New("namespace.duplicate")
	ErrNamespaceNameInvalid        = errors.New("namespace.name_invalid")
	ErrNamespaceHasJobs            = errors.New("namespace.has_jobs")
	ErrNamespaceBindNodeNotEnabled = errors.New("namespace.bind_node_not_enabled")
)

// audit action / target
const (
	ActionNamespaceCreate = "namespace_create"
	ActionNamespaceUpdate = "namespace_update"
	ActionNamespaceDelete = "namespace_delete"
	ActionNamespaceBind   = "namespace_bind_nodes"
	TargetNamespace       = "namespace"
)

// 名称合法性：仅 [a-zA-Z0-9_-]，长度 1~64
var namespaceNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// NamespaceUsecase 命名空间用例
type NamespaceUsecase struct {
	repo     *data.NamespaceRepo
	nodeRepo *data.NodeRepo
	taskRepo *data.TaskRepo
	audit    *audit.Recorder
}

// NewNamespaceUsecase 构造
func NewNamespaceUsecase(repo *data.NamespaceRepo, nodeRepo *data.NodeRepo, taskRepo *data.TaskRepo, ar *audit.Recorder) *NamespaceUsecase {
	return &NamespaceUsecase{repo: repo, nodeRepo: nodeRepo, taskRepo: taskRepo, audit: ar}
}

// CreateNamespaceReq 创建参数
type CreateNamespaceReq struct {
	Name        string
	Description string
	Operator    string
}

// Create 创建命名空间
func (uc *NamespaceUsecase) Create(ctx context.Context, req *CreateNamespaceReq) (*data.Namespace, error) {
	if req == nil {
		return nil, ErrInvalidParam
	}
	name := strings.TrimSpace(req.Name)
	if !namespaceNamePattern.MatchString(name) {
		return nil, ErrNamespaceNameInvalid
	}
	ns := &data.Namespace{
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		CreatedBy:   req.Operator,
	}
	if err := uc.repo.Create(ctx, ns); err != nil {
		if errors.Is(err, data.ErrNamespaceDuplicate) {
			return nil, ErrNamespaceDuplicate
		}
		return nil, err
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionNamespaceCreate, TargetNamespace, ns.Name,
		map[string]any{"description": ns.Description})
	return ns, nil
}

// UpdateNamespaceReq 更新参数（仅 description）
type UpdateNamespaceReq struct {
	ID          int64
	Description string
	Name        string // 新名称；为空表示不改名
	Operator    string
}

// Update 更新命名空间描述，并在 Name 非空时同步改名。
//
// 改名约束：
//   - 名称格式须满足 namespaceNamePattern（^[a-zA-Z0-9_-]{1,64}$）；
//   - 新名称不得与其它命名空间重名（与自身同名视为未改名，直接放行）。
func (uc *NamespaceUsecase) Update(ctx context.Context, req *UpdateNamespaceReq) error {
	ns, err := uc.repo.FindByID(ctx, req.ID)
	if err != nil {
		return err
	}
	if ns == nil {
		return ErrNamespaceNotFound
	}

	fields := map[string]any{
		"description": strings.TrimSpace(req.Description),
	}

	newName := strings.TrimSpace(req.Name)
	// 仅当传入了新名称且与当前名称不同才触发改名校验
	if newName != "" && newName != ns.Name {
		if !namespaceNamePattern.MatchString(newName) {
			return ErrNamespaceNameInvalid
		}
		// 重名校验：新名称若已被其它命名空间占用则拒绝
		exist, err := uc.repo.FindByName(ctx, newName)
		if err != nil {
			return err
		}
		if exist != nil && exist.ID != req.ID {
			return ErrNamespaceDuplicate
		}
		fields["name"] = newName
	}

	if err := uc.repo.Update(ctx, req.ID, fields); err != nil {
		return err
	}
	auditDetail := map[string]any{"description": req.Description}
	if _, ok := fields["name"]; ok {
		auditDetail["name"] = newName
		auditDetail["old_name"] = ns.Name
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionNamespaceUpdate, TargetNamespace, ns.Name, auditDetail)
	return nil
}

// Delete 删除（拒绝有关联任务的命名空间）
func (uc *NamespaceUsecase) Delete(ctx context.Context, id int64, operator string) error {
	ns, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if ns == nil {
		return ErrNamespaceNotFound
	}
	// 任务关联校验：如果该命名空间下还有任务，禁止删除
	if uc.taskRepo != nil {
		cnt, err := uc.taskRepo.CountByNamespaceID(ctx, id)
		if err != nil {
			return err
		}
		if cnt > 0 {
			return ErrNamespaceHasJobs
		}
	}
	// 清空绑定 + 删除
	if err := uc.repo.ReplaceBindings(ctx, id, nil); err != nil {
		return err
	}
	if err := uc.repo.DeleteByID(ctx, id); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, operator, ActionNamespaceDelete, TargetNamespace, ns.Name, nil)
	return nil
}

// Get 详情（带绑定节点）
type NamespaceDetail struct {
	*data.Namespace
	Nodes []*data.Node `json:"nodes"`
}

// Get 详情
func (uc *NamespaceUsecase) Get(ctx context.Context, id int64) (*NamespaceDetail, error) {
	ns, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if ns == nil {
		return nil, ErrNamespaceNotFound
	}
	nodes, err := uc.repo.ListNodes(ctx, id)
	if err != nil {
		return nil, err
	}
	return &NamespaceDetail{Namespace: ns, Nodes: nodes}, nil
}

// List 列表
func (uc *NamespaceUsecase) List(ctx context.Context, f data.NamespaceFilter) ([]*data.Namespace, int64, error) {
	return uc.repo.List(ctx, f)
}

// BindNodesReq 绑定节点参数
type BindNodesReq struct {
	NamespaceID int64
	NodeIDs     []int64
	Operator    string
}

// BindNodes 全量替换绑定（仅启用的节点可被绑定）
func (uc *NamespaceUsecase) BindNodes(ctx context.Context, req *BindNodesReq) error {
	ns, err := uc.repo.FindByID(ctx, req.NamespaceID)
	if err != nil {
		return err
	}
	if ns == nil {
		return ErrNamespaceNotFound
	}
	// 校验每个节点存在且启用
	for _, nid := range req.NodeIDs {
		n, err := uc.nodeRepo.FindByID(ctx, nid)
		if err != nil {
			return err
		}
		if n == nil {
			return ErrNamespaceBindNodeNotEnabled
		}
		if n.Status != data.NodeStatusEnabled {
			return ErrNamespaceBindNodeNotEnabled
		}
	}
	if err := uc.repo.ReplaceBindings(ctx, req.NamespaceID, req.NodeIDs); err != nil {
		return err
	}
	_ = uc.audit.Record(ctx, req.Operator, ActionNamespaceBind, TargetNamespace, ns.Name,
		map[string]any{"node_ids": req.NodeIDs})
	return nil
}

// =============================================================================
// NamespaceBindingProvider 实现
// =============================================================================

// BindingNodeIDs 实现 biz.NamespaceBindingProvider：返回命名空间绑定的节点主键 ID 列表。
//   - exists=false 表示命名空间不存在，调用方应转 ErrNamespaceNotFound；
//   - exists=true 时 ids 可能为空（命名空间存在但未绑定任何节点）。
func (uc *NamespaceUsecase) BindingNodeIDs(ctx context.Context, namespaceID int64) ([]int64, bool, error) {
	ns, err := uc.repo.FindByID(ctx, namespaceID)
	if err != nil {
		return nil, false, err
	}
	if ns == nil {
		return nil, false, nil
	}
	ids, err := uc.repo.ListBindingNodeIDs(ctx, namespaceID)
	return ids, true, err
}

// 编译期断言：NamespaceUsecase 满足 NamespaceBindingProvider 接口。
var _ NamespaceBindingProvider = (*NamespaceUsecase)(nil)
