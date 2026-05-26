package service

import (
	"context"

	"github.com/secr/server/internal/biz"
	"github.com/secr/server/internal/data"
)

// ClusterTaskService 集群任务管理（主动安装 Agent + 后续日志上传）
type ClusterTaskService struct {
	uc *biz.ClusterTaskUsecase
}

func NewClusterTaskService(uc *biz.ClusterTaskUsecase) *ClusterTaskService {
	return &ClusterTaskService{uc: uc}
}

// InstallAgentReq 提交"安装 Agent"任务参数
//
// 注意：agent.yaml 文本由 server 在执行阶段从"全局配置 → Agent 配置"组装，
// 不再接受调用方传入的 agent_config 字段，保证集群所有 agent 的配置一致。
type InstallAgentReq struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	InstallDir string `json:"install_dir,omitempty"`
	Operator   string `json:"-"`
}

// InstallAgentResp 提交后返回任务 ID
type InstallAgentResp struct {
	TaskID int64 `json:"task_id"`
}

// SubmitInstallAgent 异步提交安装任务
func (s *ClusterTaskService) SubmitInstallAgent(ctx context.Context, req *InstallAgentReq) (*InstallAgentResp, error) {
	id, err := s.uc.SubmitInstallAgent(ctx, &biz.InstallAgentTarget{
		Host:       req.Host,
		Port:       req.Port,
		User:       req.User,
		Password:   req.Password,
		PrivateKey: req.PrivateKey,
		InstallDir: req.InstallDir,
	}, req.Operator)
	if err != nil {
		return nil, err
	}
	return &InstallAgentResp{TaskID: id}, nil
}

// ListClusterTasksReq 列表过滤
type ListClusterTasksReq struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Page   int    `json:"page"`
	Size   int    `json:"size"`
}

// ListClusterTasksResp 列表响应
type ListClusterTasksResp struct {
	List  []*data.ClusterTask `json:"list"`
	Total int64               `json:"total"`
	Page  int                 `json:"page"`
	Size  int                 `json:"size"`
}

// List 列出集群任务
func (s *ClusterTaskService) List(ctx context.Context, req *ListClusterTasksReq) (*ListClusterTasksResp, error) {
	list, total, err := s.uc.List(ctx, req.Kind, req.Status, req.Page, req.Size)
	if err != nil {
		return nil, err
	}
	return &ListClusterTasksResp{
		List: list, Total: total, Page: req.Page, Size: req.Size,
	}, nil
}

// Get 单条详情（含累积日志）
func (s *ClusterTaskService) Get(ctx context.Context, id int64) (*data.ClusterTask, error) {
	return s.uc.Get(ctx, id)
}
