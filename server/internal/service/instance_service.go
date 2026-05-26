package service

import (
	"context"

	"github.com/secr/server/internal/data"
)

// InstanceItem 提交实例的列表项（带富信息：任务名、组名、命名空间名）
type InstanceItem struct {
	*data.TaskRun
	TaskName      string `json:"task_name,omitempty"`
	GroupName     string `json:"group_name,omitempty"`
	GroupBizID    string `json:"group_biz_id,omitempty"`
	NamespaceName string `json:"namespace_name,omitempty"`
}

// InstanceService 提交实例
type InstanceService struct {
	runs   *data.TaskRunRepo
	tasks  *data.TaskRepo
	groups *data.TaskGroupRepo
	nsRepo *data.NamespaceRepo
}

func NewInstanceService(runs *data.TaskRunRepo, tasks *data.TaskRepo,
	groups *data.TaskGroupRepo, nsRepo *data.NamespaceRepo) *InstanceService {
	return &InstanceService{runs: runs, tasks: tasks, groups: groups, nsRepo: nsRepo}
}

// ListInstancesReq 列表请求
type ListInstancesReq struct {
	State       string
	Source      string // task | group
	NodeID      string
	NamespaceID *int64
	GroupID     *int64
	Keyword     string // task_id 模糊
	Page        int
	Size        int
}

// ListInstancesResp 列表响应
type ListInstancesResp struct {
	List  []*InstanceItem `json:"list"`
	Total int64           `json:"total"`
	Page  int             `json:"page"`
	Size  int             `json:"size"`
}

// List 列表（联结任务名、组名、命名空间名）
func (s *InstanceService) List(ctx context.Context, req *ListInstancesReq) (*ListInstancesResp, error) {
	runs, total, err := s.runs.ListWithFilter(ctx, data.TaskRunFilter{
		State: req.State, Source: req.Source, NodeID: req.NodeID,
		NamespaceID: req.NamespaceID, GroupID: req.GroupID, Keyword: req.Keyword,
		Page: req.Page, Size: req.Size,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*InstanceItem, 0, len(runs))

	// 批量解析名称：去重再查（小数据量用 map 缓存即可，避免 N+1）
	taskNameCache := map[string]string{}
	groupCache := map[int64]*data.TaskGroup{}
	nsCache := map[int64]*data.Namespace{}

	for _, r := range runs {
		item := &InstanceItem{TaskRun: r}

		if r.TaskID != "" {
			if v, ok := taskNameCache[r.TaskID]; ok {
				item.TaskName = v
			} else {
				if t, _ := s.tasks.FindByTaskID(ctx, r.TaskID); t != nil {
					taskNameCache[r.TaskID] = t.Name
					item.TaskName = t.Name
				} else {
					taskNameCache[r.TaskID] = ""
				}
			}
		}
		if r.GroupID > 0 {
			if g, ok := groupCache[r.GroupID]; ok && g != nil {
				item.GroupName = g.Name
				item.GroupBizID = g.GroupID
			} else if !ok {
				if g, _ := s.groups.FindByID(ctx, r.GroupID); g != nil {
					groupCache[r.GroupID] = g
					item.GroupName = g.Name
					item.GroupBizID = g.GroupID
				} else {
					groupCache[r.GroupID] = nil
				}
			}
		}
		if r.NamespaceID > 0 {
			if ns, ok := nsCache[r.NamespaceID]; ok && ns != nil {
				item.NamespaceName = ns.Name
			} else if !ok {
				if ns, _ := s.nsRepo.FindByID(ctx, r.NamespaceID); ns != nil {
					nsCache[r.NamespaceID] = ns
					item.NamespaceName = ns.Name
				} else {
					nsCache[r.NamespaceID] = nil
				}
			}
		}
		out = append(out, item)
	}

	return &ListInstancesResp{List: out, Total: total, Page: req.Page, Size: req.Size}, nil
}
