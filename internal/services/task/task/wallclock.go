package task

import (
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/models"
)

// wallClock 把「墙钟多久」和「真正扫了多久」分开算。
//
// 纯函数，不碰 Redis/Mongo：输入是任务的两个时间字符串、当前时刻、以及当前页目标的
// 扫描跨度之和。口径说明写在 models.TaskWallClock 上。
//
// 两个刻意的选择：
//   - startedAt 缺失时退回 creatTime（历史任务），那段含排队等待，属于上限；
//   - 时间解析失败或倒挂时返回全 0（界面不显示），而不是算出一个负数让人误解。
func wallClock(startRaw, endRaw string, now time.Time, scanMinutes float64, totalTargets, coveredTargets int, paused bool) models.TaskWallClock {
	out := models.TaskWallClock{ScanMinutes: round1(scanMinutes), Paused: paused}
	start, err := time.ParseInLocation(progressTimeLayout, startRaw, time.Local)
	if err != nil {
		return out
	}
	end := now
	if endRaw != "" {
		if parsed, perr := time.ParseInLocation(progressTimeLayout, endRaw, time.Local); perr == nil {
			end = parsed
		}
	}
	if !end.After(start) {
		return out
	}
	out.WallMinutes = round1(end.Sub(start).Minutes())
	// 当前页没覆盖全部目标时，扫描时间只是样本：给出 IdleMinutes 会误导
	// （看着像「89% 的时间在空转」，实际只是没统计到别的目标）。
	if coveredTargets < totalTargets || totalTargets <= 0 {
		out.Sampled = true
		return out
	}
	idle := out.WallMinutes - out.ScanMinutes
	if idle < 0 {
		idle = 0
	}
	out.IdleMinutes = round1(idle)
	return out
}
