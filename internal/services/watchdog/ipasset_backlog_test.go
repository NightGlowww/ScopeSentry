package watchdog

import (
	"strings"
	"testing"
	"time"
)

// 「IP 资产聚合断流」的判据必须两个条件同时成立：只看积压会一直亮着（正常跑批也有几百条），
// 只看停写也会误报（没有新 IP 时本来就不写）。2026-12-01 的事故是两者都成立却没人知道。
func TestIPBacklogAlert(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.Local)
	cases := []struct {
		name     string
		tmp      int64
		last     time.Time
		wantFire bool
		wantMsg  string
	}{
		{"正常积压不告警", 1200, now.Add(-2 * time.Minute), false, ""},
		{"刚写过不告警", 5000, now.Add(-10 * time.Minute), false, ""},
		{"停写但没积压不告警", 200, now.Add(-5 * time.Hour), false, ""},
		{"积压且停写要告警", 5000, now.Add(-3 * time.Hour), true, "待处理"},
		{"从未写入过要告警", 5000, time.Time{}, true, "从未写入过"},
		{"刚好卡在停写阈值内不告警", 5000, now.Add(-59 * time.Minute), false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			firing, msg := ipBacklogAlert(c.tmp, c.last, now)
			if firing != c.wantFire {
				t.Fatalf("firing = %v, want %v (msg=%q)", firing, c.wantFire, msg)
			}
			if c.wantMsg != "" && !strings.Contains(msg, c.wantMsg) {
				t.Fatalf("msg = %q, want contains %q", msg, c.wantMsg)
			}
		})
	}
}

func TestIPAssetIdleMinutes(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.Local)
	if got := ipAssetIdleMinutes(time.Time{}, now); got != -1 {
		t.Fatalf("从未写入应返回 -1，实际 %d", got)
	}
	if got := ipAssetIdleMinutes(now.Add(-90*time.Minute), now); got != 90 {
		t.Fatalf("停写 90 分钟应返回 90，实际 %d", got)
	}
}
