package eta

import "sort"

// MinSampleMinutes 单个样本能不能当基准的下限（分钟）。
//
// 低于 2 分钟的「任务」不是扫描工作：注册即完成、目标为空秒失败，以及我们自己造的冒烟夹具
// （2026-11-29 线上实测：jp-owned-smoke / jp-owned-tailnet / jp-ctrl-* 四条都是 1 分钟）。
// 把这些样本放进中位数，会让「6 条纯资产测绘任务」被估成 6 分钟 —— 和用均值把队列估成
// 两天是同一个错误的两个方向：一个是把长任务当基准，一个是把夹具当基准。
const MinSampleMinutes = 2

// MinSamples 一堆样本至少几条才算「可以作为该类基准」。
//
// 1 条的中位数就是那条样本本身，是轶事不是分布。这时数可以照用（否则整类没数），
// 但必须标记为不可信，界面要说「样本不足」，不能把它当实测值展示。
const MinSamples = 2

// Measure 一堆历史样本的取值与可信度。
type Measure struct {
	Minutes float64 // 可用样本的中位数（0 = 没有可用样本）
	Samples int     // 落在 [MinSampleMinutes, maxMin] 内的样本数
	Trusted bool    // Samples >= MinSamples
}

// MeasureSamples 过滤后取中位，并报告这堆样本够不够当基准。
//
// 两次踩坑（2026-11-29 线上）：
//  1. 用均值：被「暂停过夜 / 发布打断后自动重投」的样本拉爆，5 条任务估成 36 小时；
//  2. 只用中位数：被冒烟夹具（各 1 分钟）拉到底，6 条任务估成 6 分钟。
//
// 所以先剔除短于 MinSampleMinutes 的样本（不是扫描工作），超出 maxMin 的也不要（多半在暂停）；
// 剩下的取中位，并回报条数与可信度，让调用方决定这个数字能不能当实测值展示。
func MeasureSamples(samples []float64, minMin, maxMin float64) Measure {
	if minMin < MinSampleMinutes {
		minMin = MinSampleMinutes
	}
	if maxMin <= minMin {
		maxMin = 1440
	}
	kept := make([]float64, 0, len(samples))
	for _, v := range samples {
		if v < minMin || v > maxMin {
			continue
		}
		kept = append(kept, v)
	}
	if len(kept) == 0 {
		return Measure{}
	}
	sort.Float64s(kept)
	mid := len(kept) / 2
	m := kept[mid]
	if len(kept)%2 == 0 {
		m = (kept[mid-1] + kept[mid]) / 2
	}
	return Measure{Minutes: m, Samples: len(kept), Trusted: len(kept) >= MinSamples}
}

// EstimateMinutes 只要数字时的薄封装（口径与 MeasureSamples 完全一致）。
func EstimateMinutes(samples []float64, minMin, maxMin float64) float64 {
	return MeasureSamples(samples, minMin, maxMin).Minutes
}

// QueueEstimate 队列 ETA 的完整结果：总量 + 三堆样本各自的口径。
//
// 只回一个整数不够：界面要说清「这个数是怎么算的、样本够不够」，
// 而不是拿到数字再去猜它是实测还是兜底。
type QueueEstimate struct {
	Minutes      int
	Heavy        Measure
	Light        Measure
	Fallback     Measure
	HeavyCount   int
	LightCount   int
	UnknownCount int
	// LowConfidence 参与累加的某一堆没样本或样本不足：数字只能当量级看。
	LowConfidence bool
}

// EstimateQueue 按队列里每条任务自己的重量累加，而不是「位次 × 全局中位耗时」。
//
// 为什么必须分开（2026-11-29 线上）：队列 6 条、其中 0 条要跑 nuclei，界面报「~2.1 天」——
// 因为乘数用的是全部已完成任务的中位（603 分钟/条），而那批中位里混着单条十几小时的
// nuclei 任务。三个样本池：
//
//	heavy —— 跑过 VulnerabilityScan / DirScan 的历史任务（下发时打在任务文档上）；
//	light —— 没跑过重模块的历史任务；
//	fallback —— 还没标记轻重的历史任务（老数据），只在某一类没有样本时兜底。
//
// 某一类没有可用样本就用 fallback 的中位数顶上（退而求其次好过不给数），并标 LowConfidence；
// 全都没有则 Minutes=0，调用方显示「未知」而不是猜一个。
// 计数式签名：节点页的 queueLen 来自 LLEN（实时），而构成来自 30 秒快照，
// 两者短暂相差一条是常态。用计数传进来，调用方可以把「快照里没看到的那几条」
// 明确算成 unknown（按兜底中位计），而不是让 ETA 少算一条。
func EstimateQueue(heavyCount, lightCount, unknownCount int, heavy, light, fallback []float64, minMin, maxMin float64) QueueEstimate {
	out := QueueEstimate{HeavyCount: heavyCount, LightCount: lightCount, UnknownCount: unknownCount}
	out.Heavy = MeasureSamples(heavy, minMin, maxMin)
	out.Light = MeasureSamples(light, minMin, maxMin)
	out.Fallback = MeasureSamples(fallback, minMin, maxMin)
	if heavyCount+lightCount+unknownCount <= 0 {
		return out
	}
	heavyMin := out.Heavy.Minutes
	lightMin := out.Light.Minutes
	if heavyMin == 0 {
		heavyMin = out.Fallback.Minutes
		if heavyCount > 0 {
			out.LowConfidence = true
		}
	}
	if lightMin == 0 {
		lightMin = out.Fallback.Minutes
		if lightCount > 0 {
			out.LowConfidence = true
		}
	}
	if heavyCount > 0 && !out.Heavy.Trusted {
		out.LowConfidence = true
	}
	if lightCount > 0 && !out.Light.Trusted {
		out.LowConfidence = true
	}
	total := float64(heavyCount)*heavyMin + float64(lightCount)*lightMin + float64(unknownCount)*out.Fallback.Minutes
	if total <= 0 {
		return out
	}
	out.Minutes = int(total + 0.5)
	return out
}

// QueueMinutes 只要数字时的薄封装（节点页与任务列表共用同一口径）。
func QueueMinutes(heavyCount, lightCount, unknownCount int, heavy, light, fallback []float64, minMin, maxMin float64) int {
	return EstimateQueue(heavyCount, lightCount, unknownCount, heavy, light, fallback, minMin, maxMin).Minutes
}
