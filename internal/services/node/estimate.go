package node

import (
	"math"
	"strconv"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/utils/eta"
)

// estTaskMinutes 保留薄封装：节点页与任务列表必须用同一个估算口径（见 utils/eta）。
func estTaskMinutes(samples []float64, minMin, maxMin float64) float64 {
	return eta.EstimateMinutes(samples, minMin, maxMin)
}

// effectiveConcurrentSlots 计算节点当前有效任务并发度：
// 优先使用节点实际在跑任务数 len(rts)，为空时退回解析心跳里的 nodeData.Running，保底为 1。
func effectiveConcurrentSlots(runtimeCount int, runningStr string) int {
	if runtimeCount > 0 {
		return runtimeCount
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(runningStr), 64); err == nil {
		if slots := int(math.Round(v)); slots > 1 {
			return slots
		}
	}
	return 1
}

// scaleQueueEtaMinutes 按有效并发槽位折算队列总 ETA（单任务均耗字段保持单条口径不缩放）。
// rawMinutes > 0 时折算结果至少保留 1 分钟，避免短队列被四舍五入成 0（「未知」）。
func scaleQueueEtaMinutes(rawMinutes, slots int) int {
	if rawMinutes <= 0 {
		return 0
	}
	if slots <= 1 {
		return rawMinutes
	}
	scaled := int(math.Round(float64(rawMinutes) / float64(slots)))
	if scaled < 1 {
		return 1
	}
	return scaled
}
