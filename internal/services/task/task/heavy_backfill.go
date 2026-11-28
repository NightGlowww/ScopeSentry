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
		heavy, ranAny := snapshotModuleActivity(s, snapshot)
		if !ranAny {
			// 一个模块都没跑过（秒失败/目标为空/快照缺失）：不参与分堆。
			// 写 false 会把这些「1 分钟就结束」的失败样本当成轻任务的基准，
			// 于是纯资产测绘任务被估成一分钟（2026-11-29 实测 light 中位 = 1 分钟）。
			continue
		}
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

// snapshotModuleActivity 从快照判断两件事：跑没跑重模块、有没有跑过任何模块。
//
// 第二个返回值是必须的：一个模块都没跑过的任务（秒失败、目标为空、快照缺失）
// 不能算「轻任务」，否则它们 1 分钟的墙钟会变成轻任务的基准中位数。
func snapshotModuleActivity(s *service, snapshot map[string]map[string]string) (heavy, ranAny bool) {
	if len(snapshot) == 0 {
		return false, false
	}
	for target, data := range snapshot {
		if len(data) == 0 {
			continue
		}
		row := s.createProgressResult(target)
		s.populateProgressFromRedis(row, data)
		// 先把所有目标都看一遍再下结论：A 目标只跑了资产测绘、B 目标跑了目录扫描时，
		// 这条任务仍然是重任务。
		if _, ok := pairMinutes(row.DirScan); ok {
			heavy = true
		}
		if _, ok := pairMinutes(row.VulnerabilityScan); ok {
			heavy = true
		}
		for _, m := range modulePairs(row) {
			if _, ok := pairMinutes(m.pair); ok {
				ranAny = true
				break
			}
		}
	}
	return heavy, ranAny
}

var _ = models.Task{}
