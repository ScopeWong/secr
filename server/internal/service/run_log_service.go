// run_log_service.go：把 task_run 翻译成 "Agent WS 地址 + 日志文件绝对路径"，
// 供 server 端"下载日志"和"提交日志上传 OSS"两个 handler 共用。
package service

import (
	"context"
	"errors"

	"github.com/secr/server/internal/data"
)

// RunLogInfo 解析后的 Run 元数据；具备发往 Agent 的全部信息
type RunLogInfo struct {
	NodeID   string `json:"node_id"`
	WSAddr   string `json:"ws_addr"`
	FilePath string `json:"file_path"`
	Stream   string `json:"stream"`
}

// RunLogService 集中处理 "given a run_id + stream, locate the agent log file"
//
// 因为 ConsoleService 不持有 TaskRunRepo / NodeRepo，把它单独拎出来更干净。
type RunLogService struct {
	runs  *data.TaskRunRepo
	nodes *data.NodeRepo
}

// NewRunLogService 构造
func NewRunLogService(runs *data.TaskRunRepo, nodes *data.NodeRepo) *RunLogService {
	return &RunLogService{runs: runs, nodes: nodes}
}

// 错误（保持简单字符串，由 cluster_task_errors.go 之类映射）
var (
	ErrRunNotFound      = errors.New("task_run.not_found")
	ErrRunNoLog         = errors.New("task_run.no_log")
	ErrRunNodeNotFound  = errors.New("task_run.node_not_found")
	ErrRunStreamInvalid = errors.New("task_run.stream_invalid")
)

// GetRunForLog 根据 run_id + stream(stdout|stderr) 解析 Agent 日志位置。
//
// stream 默认 stdout。读取流程：
//  1. TaskRunRepo 拿 run；no run → ErrRunNotFound
//  2. 取 stdout_url / stderr_url（含义：Agent 节点上的绝对文件路径），为空 → ErrRunNoLog
//  3. NodeRepo.FindByNodeID(run.NodeID) 拿 ws_addr，为空 → ErrRunNodeNotFound
func (s *RunLogService) GetRunForLog(ctx context.Context, runID int64, stream string) (*RunLogInfo, error) {
	if stream == "" {
		stream = "stdout"
	}
	if stream != "stdout" && stream != "stderr" {
		return nil, ErrRunStreamInvalid
	}

	// 找 run；TaskRunRepo 没暴露 FindByID，复用 ListWithFilter / 直接走 DB
	run, err := s.runs.FindByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, ErrRunNotFound
	}

	var path string
	if stream == "stdout" {
		path = run.StdoutURL
	} else {
		path = run.StderrURL
	}
	if path == "" {
		return nil, ErrRunNoLog
	}

	node, err := s.nodes.FindByNodeID(ctx, run.NodeID)
	if err != nil {
		return nil, err
	}
	if node == nil || node.WSAddr == "" {
		return nil, ErrRunNodeNotFound
	}

	return &RunLogInfo{
		NodeID:   run.NodeID,
		WSAddr:   node.WSAddr,
		FilePath: path,
		Stream:   stream,
	}, nil
}
