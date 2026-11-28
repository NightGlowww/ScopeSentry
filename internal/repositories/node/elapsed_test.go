package node

import (
	"testing"
	"time"
)

// 节点时钟偏快时 since 会落在 now 之后：这时界面不能出现「已 -N 小时」，
// 宁可显示 0（不展示）也不能给个负数。
func TestElapsedMinutesClampsNegativeToZero(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	ahead := now.Add(3 * time.Hour)
	if got := elapsedMinutes(ahead, now); got != 0 {
		t.Fatalf("it is in the future -> 0, got %d", got)
	}
}

func TestElapsedMinutesRoundsDown(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	since := now.Add(-14*time.Hour - 30*time.Minute - 59*time.Second)
	if got := elapsedMinutes(since, now); got != 870 {
		t.Fatalf("14h30m59s -> 870 minutes, got %d", got)
	}
}

func TestElapsedMinutesZeroTimeIsUnknown(t *testing.T) {
	if got := elapsedMinutes(time.Time{}, time.Now()); got != 0 {
		t.Fatalf("zero since -> 0, got %d", got)
	}
}
