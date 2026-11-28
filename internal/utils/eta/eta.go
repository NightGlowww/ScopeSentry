package eta

import "sort"

// EstimateMinutes 从历史样本估「一个任务大概跑多久」（分钟）。
//
// 纯函数：节点页的「队列还要等多久」和任务列表的「排队预计等待」必须用同一套口径，
// 否则同一时刻两个页面会给出互相矛盾的数字。
//
// 两次踩坑（2026-11-29 线上）：
//  1. 用均值：被「暂停过夜 / 发布打断后自动重投」的样本拉爆，5 条任务估成 36 小时；
//  2. 只用中位数：被大量「注册即完成」的秒级任务拉到 1 分钟，5 条任务估成 5 分钟。
//
// 所以两端都要截：下限 1 分钟（注册即完成也要算数），上限 24 小时（更长的多半是暂停/等待）。
// 过滤后取中位数；没有可用样本返回 0（调用方显示未知，不猜）。
func EstimateMinutes(samples []float64, minMin, maxMin float64) float64 {
	if minMin <= 0 {
		minMin = 1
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
		return 0
	}
	sort.Float64s(kept)
	mid := len(kept) / 2
	if len(kept)%2 == 1 {
		return kept[mid]
	}
	return (kept[mid-1] + kept[mid]) / 2
}

// QueueMinutes 按队列里每条任务自己的重量累加，而不是「位次 × 全局中位耗时」。
//
// 为什么必须分开（2026-11-29 线上）：队列 6 条、其中 0 条要跑 nuclei，界面报「~2.1 天」——
// 因为乘数用的是全部已完成任务的中位（603 分钟/条），而那批中位里混着单条十几小时的
// nuclei 任务。没有 nuclei 的排队任务通常几分钟到几十分钟，把两者按同一个数字乘，
// 得到的是上限，读起来却是「还要等两天」。
//
// 三个样本池：
//
//	heavy —— 跑过 VulnerabilityScan / DirScan 的历史任务（下发时打在任务文档上）；
//	light —— 没跑过重模块的历史任务；
//	fallback —— 还没标记轻重的历史任务（老数据），只在某一类没有样本时兜底。
//
// 某一类没有样本就用 fallback 的中位数顶上（退而求其次好过不给数）；
// 全都没有则返回 0，调用方显示「未知」而不是猜一个。
// 计数式签名：节点页的 queueLen 来自 LLEN（实时），而构成来自 30 秒快照，
// 两者短暂相差一条是常态。用计数传进来，调用方可以把「快照里没看到的那几条」
// 明确算成 unknown（按兜底中位计），而不是让 ETA 少算一条。
func QueueMinutes(heavyCount, lightCount, unknownCount int, heavy, light, fallback []float64, minMin, maxMin float64) int {
	if heavyCount+lightCount+unknownCount <= 0 {
		return 0
	}
	heavyMin := EstimateMinutes(heavy, minMin, maxMin)
	lightMin := EstimateMinutes(light, minMin, maxMin)
	fallbackMin := EstimateMinutes(fallback, minMin, maxMin)
	if heavyMin == 0 {
		heavyMin = fallbackMin
	}
	if lightMin == 0 {
		lightMin = fallbackMin
	}
	total := float64(heavyCount)*heavyMin + float64(lightCount)*lightMin + float64(unknownCount)*fallbackMin
	if total <= 0 {
		return 0
	}
	return int(total + 0.5)
}
