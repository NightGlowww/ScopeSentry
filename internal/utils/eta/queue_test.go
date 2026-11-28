package eta

import "testing"

// 队列里轻重混排：各按自己的中位数累加，而不是统一乘一个数字。
func TestQueueMinutesSplitsByWeight(t *testing.T) {
	heavy := []float64{600, 720, 660} // 中位 660
	light := []float64{8, 10, 12}     // 中位 10
	got := QueueMinutes([]bool{true, false, false}, heavy, light, nil, 1, 1440)
	if got != 680 {
		t.Fatalf("660 + 10 + 10 = 680, got %d", got)
	}
}

// 某类没有样本时退回老样本的中位，而不是把这一条算成 0 分钟。
func TestQueueMinutesFallsBackWhenClassHasNoSample(t *testing.T) {
	fallback := []float64{100, 100, 100}
	got := QueueMinutes([]bool{false, false}, nil, nil, fallback, 1, 1440)
	if got != 200 {
		t.Fatalf("100 x 2 = 200, got %d", got)
	}
}

// 轻重都有样本时，fallback 不许掺进来（否则就退化成「位次 × 全局中位」）。
func TestQueueMinutesIgnoresFallbackWhenBothClassesHaveSamples(t *testing.T) {
	got := QueueMinutes([]bool{true, false}, []float64{100}, []float64{5}, []float64{900}, 1, 1440)
	if got != 105 {
		t.Fatalf("100 + 5 = 105, got %d", got)
	}
}

func TestQueueMinutesEmptyQueueOrNoSamples(t *testing.T) {
	if got := QueueMinutes(nil, []float64{10}, []float64{10}, nil, 1, 1440); got != 0 {
		t.Fatalf("empty queue -> 0, got %d", got)
	}
	if got := QueueMinutes([]bool{true}, nil, nil, nil, 1, 1440); got != 0 {
		t.Fatalf("no samples -> 0 (unknown), got %d", got)
	}
}
