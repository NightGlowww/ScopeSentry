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

// 僵死任务的去向：先争取继续跑，投不动才收尾。
// 2026-11-29 夜里一次发布（节点重启）把 18 条跑到 10%~90% 的任务打成失败，
// 代价是整条任务重扫一遍 —— 这条规则就是为了不再这样。
func TestDecideStaleAction(t *testing.T) {
	cases := []struct {
		name     string
		progress int
		attempts int
		live     bool
		hook     bool
		want     StaleAction
	}{
		{"跑满 100% 一律收尾成完成，不重投", 100, 0, true, true, StaleFinalize},
		{"重投次数用完了才判死", 80, maxResumeAttempts, true, true, StaleFinalize},
		{"还没用完、有存活节点 → 重投", 80, maxResumeAttempts - 1, true, true, StaleResume},
		{"没有存活节点 → 不动（投出去没人领，只烧次数）", 80, 0, false, true, StaleSkip},
		{"没注册重投入口 → 不动（宁可晚收尾也不凭空判死）", 80, 0, true, false, StaleSkip},
		{"零进度也按同一规则走", 0, 0, true, true, StaleResume},
	}
	for _, c := range cases {
		if got := DecideStaleAction(c.progress, c.attempts, c.live, c.hook); got != c.want {
			t.Fatalf("%s: progress=%d attempts=%d live=%v hook=%v got=%v want=%v",
				c.name, c.progress, c.attempts, c.live, c.hook, got, c.want)
		}
	}
}
