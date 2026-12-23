package service

import (
	"context"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// NamespaceService 控制台/OpenAPI 命名空间能力
type NamespaceService struct {
	uc *biz.NamespaceUsecase
}

func NewNamespaceService(uc *biz.NamespaceUsecase) *NamespaceService {
	return &NamespaceService{uc: uc}
}

// CreateNamespaceReq 创建参数
type CreateNamespaceReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Operator    string `json:"-"`
}

func (s *NamespaceService) Create(ctx context.Context, req *CreateNamespaceReq) (*data.Namespace, error) {
	return s.uc.Create(ctx, &biz.CreateNamespaceReq{
		Name: req.Name, Description: req.Description, Operator: req.Operator,
	})
}

// UpdateNamespaceReq 更新参数（Name 非空时改名）
type UpdateNamespaceReq struct {
	ID          int64  `json:"-"`
	Description string `json:"description"`
	Name        string `json:"name"`
	Operator    string `json:"-"`
}

func (s *NamespaceService) Update(ctx context.Context, req *UpdateNamespaceReq) error {
	return s.uc.Update(ctx, &biz.UpdateNamespaceReq{
		ID: req.ID, Description: req.Description, Name: req.Name, Operator: req.Operator,
	})
}

// Delete 删除命名空间
func (s *NamespaceService) Delete(ctx context.Context, id int64, operator string) error {
	return s.uc.Delete(ctx, id, operator)
}

// Get 详情（含绑定节点）
func (s *NamespaceService) Get(ctx context.Context, id int64) (*biz.NamespaceDetail, error) {
	return s.uc.Get(ctx, id)
}

// ListNamespacesReq 列表请求
type ListNamespacesReq struct {
	Keyword string
	Page    int
	Size    int
}

// ListNamespacesResp 列表响应
type ListNamespacesResp struct {
	List  []*data.Namespace `json:"list"`
	Total int64             `json:"total"`
	Page  int               `json:"page"`
	Size  int               `json:"size"`
}

func (s *NamespaceService) List(ctx context.Context, req *ListNamespacesReq) (*ListNamespacesResp, error) {
	list, total, err := s.uc.List(ctx, data.NamespaceFilter{
		Keyword: req.Keyword, Page: req.Page, Size: req.Size,
	})
	if err != nil {
		return nil, err
	}
	return &ListNamespacesResp{List: list, Total: total, Page: req.Page, Size: req.Size}, nil
}

// BindNodesReq 绑定节点请求
type BindNodesReq struct {
	ID       int64   `json:"-"`
	NodeIDs  []int64 `json:"node_ids"`
	Operator string  `json:"-"`
}

func (s *NamespaceService) BindNodes(ctx context.Context, req *BindNodesReq) error {
	return s.uc.BindNodes(ctx, &biz.BindNodesReq{
		NamespaceID: req.ID, NodeIDs: req.NodeIDs, Operator: req.Operator,
	})
}
