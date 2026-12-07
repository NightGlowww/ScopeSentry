package task

import (
	"math"
	"testing"
)

func TestResolveDurationMinutes(t *testing.T) {
	// 1. startedAt 存在时优先使用 startedAt（忽略 creatTime 与 redisStart）
	got, ok := resolveDurationMinutes(
		"2026-12-07 10:10:00",
		"2026-12-07 10:15:00",
		"2026-12-07 09:00:00",
		"2026-12-07 10:30:00",
	)
	if !ok || math.Abs(got-20) > 0.001 {
		t.Fatalf("with startedAt = (%v, %v), want (20, true)", got, ok)
	}

	// 2. startedAt 为空时优先使用 Redis TaskInfo:start:<id>（剔除排队耗时）
	got, ok = resolveDurationMinutes(
		"",
		"2026-12-07 10:15:00",
		"2026-12-07 09:00:00",
		"2026-12-07 10:30:00",
	)
	if !ok || math.Abs(got-15) > 0.001 {
		t.Fatalf("with TaskInfo:start = (%v, %v), want (15, true)", got, ok)
	}

	// 3. 支持 ISO-8601 格式（与 exec_time.py 的 fromisoformat 兼容）
	got, ok = resolveDurationMinutes(
		"",
		"2026-12-07T10:20:00",
		"2026-12-07 09:00:00",
		"2026-12-07 10:30:00",
	)
	if !ok || math.Abs(got-10) > 0.001 {
		t.Fatalf("with ISO TaskInfo:start = (%v, %v), want (10, true)", got, ok)
	}

	// 4. Redis 键缺失或无法解析时，退回 creatTime
	for _, badRedis := range []string{"", "not-a-timestamp"} {
		got, ok = resolveDurationMinutes(
			"",
			badRedis,
			"2026-12-07 09:00:00",
			"2026-12-07 09:30:00",
		)
		if !ok || math.Abs(got-30) > 0.001 {
			t.Fatalf("fallback to creatTime (%q) = (%v, %v), want (30, true)", badRedis, got, ok)
		}
	}

	// 5. 时间倒挂或 endTime 缺失：丢弃
	if _, ok := resolveDurationMinutes("", "2026-12-07 11:00:00", "2026-12-07 09:00:00", "2026-12-07 10:30:00"); ok {
		t.Fatalf("inverted TaskInfo:start should be skipped")
	}
	if _, ok := resolveDurationMinutes("", "", "2026-12-07 09:00:00", ""); ok {
		t.Fatalf("empty endTime should be skipped")
	}
}
