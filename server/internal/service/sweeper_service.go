package service

import (
	"context"
	"time"

	"github.com/secr/server/internal/biz"
	"go.uber.org/zap"
)

// SweeperNodeService 周期性把心跳过期的节点置 offline，并对每个新 offline 的节点调用
// task 回收钩子（把仍 scheduled 的任务推到 failed/dispatch_failed 终态，触发告警/回调）。
//
// 装配模式：node + task 两个 usecase 都直接注入构造，不再用 SetOnNodeOffline 副作用。
// taskUC 为 nil 时仅做"节点状态置离线"，跳过任务回收。
type SweeperNodeService struct {
	uc       *biz.NodeUsecase
	taskUC   *biz.TaskUsecase
	disable  time.Duration
	interval time.Duration
	log      *zap.Logger
}

// NewSweeperNodeService 构造。disableAfterSec ≤ 0 时兜底 60s。taskUC 为 nil 时跳过任务回收。
func NewSweeperNodeService(uc *biz.NodeUsecase, taskUC *biz.TaskUsecase, disableAfterSec int, log *zap.Logger) *SweeperNodeService {
	if disableAfterSec <= 0 {
		disableAfterSec = 60
	}
	return &SweeperNodeService{
		uc:       uc,
		taskUC:   taskUC,
		disable:  time.Duration(disableAfterSec) * time.Second,
		interval: 5 * time.Second,
		log:      log,
	}
}

// Start 开启循环（context 取消即退出）
func (s *SweeperNodeService) Start(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			nodes, err := s.uc.SweepOffline(ctx, s.disable)
			if err != nil {
				s.log.Warn("sweep offline failed", zap.Error(err))
				continue
			}
			if len(nodes) == 0 {
				continue
			}
			s.log.Info("sweep offline marked", zap.Int("count", len(nodes)))
			if s.taskUC == nil {
				continue
			}
			for _, n := range nodes {
				if n == nil || n.NodeID == "" {
					continue
				}
				if _, err := s.taskUC.MarkDispatchFailedForNode(ctx, n.NodeID, "node_offline:"+n.NodeID); err != nil {
					s.log.Warn("mark dispatch failed for offline node failed",
						zap.String("node_id", n.NodeID), zap.Error(err))
				}
			}
		}
	}
}
