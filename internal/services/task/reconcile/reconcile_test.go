package reconcile

import (
	"strings"
	"testing"
	"time"
)

// 终态收敛的纯判断：没有进度信号不动；刚写完进度不动；超过宽限期才收尾。
func TestShouldFinalizeStale(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.Local)
	if ShouldFinalizeStale(time.Time{}, now, staleFinalizeGrace) {
		t.Fatal("zero lastEnd must not finalize")
	}
	if ShouldFinalizeStale(now.Add(-10*time.Minute), now, staleFinalizeGrace) {
		t.Fatal("fresh progress must not finalize")
	}
	if !ShouldFinalizeStale(now.Add(-31*time.Minute), now, staleFinalizeGrace) {
		t.Fatal("stale progress should finalize")
	}
}

// 说明里必须带「最后进度时间 + 百分比」：用户要看的是跑到哪一步没信号了。
func TestStaleFinalizeReason(t *testing.T) {
	last := time.Date(2026, 11, 28, 1, 56, 12, 0, time.Local)
	got := StaleFinalizeReason(92, last)
	if !strings.Contains(got, "2026-11-28 01:56:12") || !strings.Contains(got, "92%") {
		t.Fatalf("reason = %q, want last end + percent", got)
	}
}
// 跑到 100% 的任务必须收成「完成」：100% 的意思是每个目标都写了 *_end、资产已落库，
// 只差节点把完成回执发回来。记成失败会让列表出现「进度 100% / 失败」这种自相矛盾的记录。
func TestTerminalStatusForProgress(t *testing.T) {
	cases := map[int]int{0: 4, 10: 4, 90: 4, 99: 4, 100: 3, 120: 3}
	for progress, want := range cases {
		if got := TerminalStatusForProgress(progress); got != want {
			t.Fatalf("progress=%d status=%d want %d", progress, got, want)
		}
	}
}

// 完成收尾的说明要同时给出百分比与最后进度时间，并且不能带「失败」二字——
// 它会显示在已完成任务的详情里，措辞错了比不显示更糟。
func TestStaleCompleteNote(t *testing.T) {
	last := time.Date(2026, 11, 30, 0, 29, 47, 0, time.Local)
	got := StaleCompleteNote(100, last)
	if !strings.Contains(got, "100%") || !strings.Contains(got, "2026-11-30 00:29:47") {
		t.Fatalf("note = %q, want percent + last end", got)
	}
	if strings.Contains(got, "失败") {
		t.Fatalf("note = %q, completed task must not read as failure", got)
	}
}
