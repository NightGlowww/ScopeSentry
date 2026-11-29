package eta

import "testing"

// 队列里轻重混排：各按自己的中位数累加，而不是统一乘一个数字。
func TestQueueMinutesSplitsByWeight(t *testing.T) {
	heavy := []float64{600, 720, 660} // 中位 660
	light := []float64{8, 10, 12}     // 中位 10
	if got := QueueMinutes(1, 2, 0, heavy, light, nil, 1, 1440); got != 680 {
		t.Fatalf("660 + 10 + 10 = 680, got %d", got)
	}
}

// 某类没有样本时退回老样本的中位，而不是把这一条算成 0 分钟。
func TestQueueMinutesFallsBackWhenClassHasNoSample(t *testing.T) {
	fallback := []float64{100, 100, 100}
	if got := QueueMinutes(0, 2, 0, nil, nil, fallback, 1, 1440); got != 200 {
		t.Fatalf("100 x 2 = 200, got %d", got)
	}
}

// 轻重都有样本时，fallback 不许掺进已知轻重的那些条目（否则就退化成「位次 × 全局中位」）。
func TestQueueMinutesFallbackOnlyAppliesToUnknown(t *testing.T) {
	got := QueueMinutes(1, 1, 1, []float64{100}, []float64{5}, []float64{900}, 1, 1440)
	if got != 1005 {
		t.Fatalf("100 + 5 + 900(unknown) = 1005, got %d", got)
	}
}

// 快照比 LLEN 少一条时，那一条按 unknown 计：宁可保守也别少算。
func TestQueueMinutesCountsUnknownFromSnapshotLag(t *testing.T) {
	// 5 条队列、快照只认出 4 条（全轻），样本：轻 10 分钟、兜底 100 分钟
	got := QueueMinutes(0, 4, 1, nil, []float64{10}, []float64{100}, 1, 1440)
	if got != 140 {
		t.Fatalf("4 x 10 + 1 x 100 = 140, got %d", got)
	}
}

func TestQueueMinutesEmptyQueueOrNoSamples(t *testing.T) {
	if got := QueueMinutes(0, 0, 0, []float64{10}, []float64{10}, nil, 1, 1440); got != 0 {
		t.Fatalf("empty queue -> 0, got %d", got)
	}
	if got := QueueMinutes(1, 0, 0, nil, nil, nil, 1, 1440); got != 0 {
		t.Fatalf("no samples -> 0 (unknown), got %d", got)
	}
}
// 夹具不是扫描工作：1 分钟的样本必须被剔除，否则「6 条资产测绘」会被估成 6 分钟。
func TestMeasureDropsSmokeFixtures(t *testing.T) {
	m := MeasureSamples([]float64{1, 1}, 1, 1440)
	if m.Samples != 0 || m.Minutes != 0 || m.Trusted {
		t.Fatalf("1-minute fixtures must not count, got %+v", m)
	}
}

// 只有 1 条样本时数字照用（否则整类没数），但必须标记不可信。
func TestMeasureMarksSingleSampleUntrusted(t *testing.T) {
	m := MeasureSamples([]float64{5}, 1, 1440)
	if m.Samples != 1 || m.Minutes != 5 || m.Trusted {
		t.Fatalf("single sample: minutes kept, trust false, got %+v", m)
	}
}

// 轻任务池全是夹具时：退回兜底中位，并且明确标低可信 —— 不把 1 分钟当实测基准。
func TestEstimateQueueFlagsDegenerateLightBucket(t *testing.T) {
	e := EstimateQueue(0, 2, 0, nil, []float64{1, 1}, []float64{600, 700}, 1, 1440)
	if e.Light.Samples != 0 {
		t.Fatalf("light bucket must be empty after floor, got %d", e.Light.Samples)
	}
	if e.Minutes != 1300 {
		t.Fatalf("2 x 650 fallback = 1300, got %d", e.Minutes)
	}
	if !e.LowConfidence {
		t.Fatal("degenerate light bucket must set LowConfidence")
	}
}

// 两堆都有真实样本时不许标低可信（否则页面永远挂着「样本不足」）。
func TestEstimateQueueTrustedWhenBothBucketsHaveSamples(t *testing.T) {
	e := EstimateQueue(1, 1, 0, []float64{600, 700}, []float64{10, 12}, nil, 1, 1440)
	if e.Minutes != 661 {
		t.Fatalf("650 + 11 = 661, got %d", e.Minutes)
	}
	if e.LowConfidence {
		t.Fatal("trusted buckets must not be flagged")
	}
	if e.Heavy.Samples != 2 || e.Light.Samples != 2 {
		t.Fatalf("sample counts must be reported, got heavy=%d light=%d", e.Heavy.Samples, e.Light.Samples)
	}
}

// 下限必须一路生效到 QueueMinutes（节点页与任务列表共用这个出口）。
func TestQueueMinutesIgnoresMinuteSamples(t *testing.T) {
	if got := QueueMinutes(0, 2, 0, nil, []float64{1, 1}, []float64{300}, 1, 1440); got != 600 {
		t.Fatalf("2 x 300 fallback = 600, got %d", got)
	}
}

