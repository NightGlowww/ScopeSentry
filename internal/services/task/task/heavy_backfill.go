package task

import (
	"context"

	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"go.uber.org/zap"
)

// BackfillHeavyModules 给历史任务补 heavyModules 标记（幂等，只补没有这个字段的）。
//
// 为什么要回填：排队 ETA 按「重任务 / 轻任务」两堆样本取中位，而这个字段是 2026-11-29
// 才在下发时写入的。不回填的话，最近 20 条已完成任务全是 unknown，ETA 只能退回全量中位 ——
// 也就是「6 条纯资产测绘任务被 nuclei 的中位乘出 2.1 天」那个老问题会一直存在。
//
// 判定用完成任务时落库的进度快照（TaskProgressSnapshot）：里面每条目标都带各模块的
// [开始, 结束]，有合法区间的 DirScan / VulnerabilityScan 就说明这条任务确实跑过重模块。
// 这比「按模板猜」可靠：模板事后改过，快照不会变。
func (s *service) BackfillHeavyModules(ctx context.Context, limit int64) (scanned, marked int, err error) {
	ids, lerr := s.taskRepo.ListFinishedTaskIDsMissingHeavyModules(ctx, limit)
	if lerr != nil {
		return 0, 0, lerr
	}
	for _, id := range ids {
		snapshot, serr := s.taskRepo.GetProgressSnapshot(ctx, id)
		if serr != nil {
			// 单条读失败跳过：回填是附带动作，不能把启动流程拖住
			continue
		}
		scanned++
		heavy := snapshotRanHeavyModules(s, snapshot)
		if werr := s.taskRepo.SetHeavyModules(ctx, id, heavy); werr != nil {
			logger.Warn("backfill heavyModules failed", zap.String("task", id), zap.Error(werr))
			continue
		}
		if heavy {
			marked++
		}
	}
	if scanned > 0 {
		logger.Info("heavyModules backfill done",
			zap.Int("scanned", scanned), zap.Int("heavy", marked))
	}
	return scanned, marked, nil
}

// snapshotRanHeavyModules 快照里是否有跑过重模块（nuclei / 目录扫描）。
// 空快照（完成时没落库）一律判 false：宁可算轻任务，也别把重任务的中位拉到轻堆里。
func snapshotRanHeavyModules(s *service, snapshot map[string]map[string]string) bool {
	if len(snapshot) == 0 {
		return false
	}
	for target, data := range snapshot {
		if len(data) == 0 {
			continue
		}
		row := s.createProgressResult(target)
		s.populateProgressFromRedis(row, data)
		if _, ok := pairMinutes(row.DirScan); ok {
			return true
		}
		if _, ok := pairMinutes(row.VulnerabilityScan); ok {
			return true
		}
	}
	return false
}

var _ = models.Task{}
