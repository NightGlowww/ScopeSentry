package reconcile

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	redisc "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/failreason"
	goredis "github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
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

// 提升分支只从 status=0 走：终态/暂停不能被「节点还声称在跑」翻回来。
// 源码级断言，因为这个回归的代价是任务在终态与待开始之间来回跳（2026-12-02 实测）。
func TestPromoteOnlyFromPending(t *testing.T) {
	src, err := os.ReadFile("reconcile.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	s := string(src)
	if strings.Contains(s, `"_id": bson.M{"$in": curIDs}, "status": bson.M{"$ne": 1}`) {
		t.Fatalf("提升分支又变成 status != 1：终态会被翻回运行中，接着被孤儿规则按回待开始")
	}
	if !strings.Contains(s, `"_id": bson.M{"$in": curIDs}, "status": 0`) {
		t.Fatalf("提升分支必须只匹配 status=0")
	}
	if !strings.Contains(s, "promoted=") {
		t.Fatalf("提升到多少条必须记日志，否则「节点说在跑、库里是待开始」只能靠人去比 Redis")
	}
}

func TestDecideOrphanPendingAction(t *testing.T) {
	cases := []struct {
		name     string
		age      time.Duration
		attempts int
		live     bool
		hook     bool
		want     StaleAction
	}{
		{"<30m 跳过（即使重投次数已满）", 29 * time.Minute, maxResumeAttempts, true, true, StaleSkip},
		{"30m~2h 有存活节点和 hook → 重投", 30 * time.Minute, 0, true, true, StaleResume},
		{"30m~2h 缺存活节点 → 跳过", 45 * time.Minute, 0, false, true, StaleSkip},
		{"30m~2h 缺 hook → 跳过", 45 * time.Minute, 0, true, false, StaleSkip},
		{"30m~2h 重投次数已满 → 收尾", 45 * time.Minute, maxResumeAttempts, true, true, StaleFinalize},
		{">=2h 直接收尾（即使未重投且有存活节点）", 2 * time.Hour, 0, true, true, StaleFinalize},
		{">=2h 直接收尾（即使无存活节点）", 3 * time.Hour, 0, false, false, StaleFinalize},
	}
	for _, c := range cases {
		if got := DecideOrphanPendingAction(c.age, c.attempts, c.live, c.hook); got != c.want {
			t.Fatalf("%s: age=%s attempts=%d live=%v hook=%v got=%v want=%v",
				c.name, c.age, c.attempts, c.live, c.hook, got, c.want)
		}
	}
}

func TestSelectOrphanPendingActionCap(t *testing.T) {
	// 前 maxOrphanResumePerTick 条 30m~2h 任务允许重投
	for i := 0; i < maxOrphanResumePerTick; i++ {
		if got := selectOrphanPendingAction(45*time.Minute, 0, true, true, i, maxOrphanResumePerTick); got != StaleResume {
			t.Fatalf("resumed=%d: got=%v want=StaleResume", i, got)
		}
	}
	// 达到单轮上限后，30m~2h 任务必须降级为 StaleSkip，不能继续往 NodeTask 灌流量
	if got := selectOrphanPendingAction(45*time.Minute, 0, true, true, maxOrphanResumePerTick, maxOrphanResumePerTick); got != StaleSkip {
		t.Fatalf("at cap: got=%v want=StaleSkip", got)
	}
	// >=2h 的老化任务不受重投上限影响，直接收尾
	if got := selectOrphanPendingAction(2*time.Hour, 0, true, true, maxOrphanResumePerTick, maxOrphanResumePerTick); got != StaleFinalize {
		t.Fatalf(">=2h at cap: got=%v want=StaleFinalize", got)
	}
}

func TestTaskCreatedAt(t *testing.T) {
	ts := time.Date(2026, 12, 7, 10, 0, 0, 0, time.Local)
	oid := primitive.NewObjectIDFromTimestamp(ts.Add(-1 * time.Hour))

	parsed := taskCreatedAt("2026-12-07 10:00:00", oid)
	if !parsed.Equal(ts) {
		t.Fatalf("parsed=%v want=%v", parsed, ts)
	}
	fallback := taskCreatedAt("invalid-time", oid)
	if !fallback.Equal(oid.Timestamp()) {
		t.Fatalf("fallback=%v want=%v", fallback, oid.Timestamp())
	}
}

func TestResolveStartedAt(t *testing.T) {
	now := time.Date(2026, 12, 8, 1, 0, 0, 0, time.Local)
	if got := resolveStartedAt("2026-12-08 00:30:00", now); got != "2026-12-08 00:30:00" {
		t.Fatalf("local layout got=%q", got)
	}
	rfc := time.Date(2026, 12, 8, 0, 45, 0, 0, time.Local).Format(time.RFC3339)
	if got := resolveStartedAt(rfc, now); got != "2026-12-08 00:45:00" {
		t.Fatalf("rfc3339 layout got=%q", got)
	}
	if got := resolveStartedAt("", now); got != "2026-12-08 01:00:00" {
		t.Fatalf("empty fallback got=%q", got)
	}
	if got := resolveStartedAt("not-a-timestamp", now); got != "2026-12-08 01:00:00" {
		t.Fatalf("invalid fallback got=%q", got)
	}
}

func TestBuildOrphanPendingFinalSetAndFailCodeParity(t *testing.T) {
	created := time.Date(2026, 12, 7, 22, 0, 0, 0, time.Local)
	now := time.Date(2026, 12, 8, 0, 30, 0, 0, time.Local)
	set := buildOrphanPendingFinalSet(created, now, 2)

	if set["status"] != 4 {
		t.Fatalf("status=%v want 4", set["status"])
	}
	if set["endTime"] != "2026-12-08 00:30:00" {
		t.Fatalf("endTime=%v", set["endTime"])
	}
	if set["failCode"] != "staleNoProgress" {
		t.Fatalf("failCode=%v want staleNoProgress", set["failCode"])
	}
	params, _ := set["failParams"].(bson.M)
	if params["after"] != (2*time.Hour).String() || params["last"] != "2026-12-07 22:00:00" || params["autoResume"] != "2" {
		t.Fatalf("unexpected failParams: %v", params)
	}
	reason, _ := set["failReason"].(string)
	parsedCode, parsedParams := failreason.Parse(reason)
	if parsedCode != "staleNoProgress" {
		t.Fatalf("failreason.Parse(%q) code=%q want staleNoProgress", reason, parsedCode)
	}
	if parsedParams["last"] != params["last"] || parsedParams["autoResume"] != params["autoResume"] {
		t.Fatalf("parsedParams=%v mismatch with %v", parsedParams, params)
	}
}

func TestBuildReconciledStaleFailFieldsAndFailCodeParity(t *testing.T) {
	last := time.Date(2026, 12, 7, 23, 15, 0, 0, time.Local)
	fields := buildReconciledStaleFailFields(65, last)

	if fields["failCode"] != "reconciledStale" {
		t.Fatalf("failCode=%v want reconciledStale", fields["failCode"])
	}
	params, _ := fields["failParams"].(bson.M)
	if params["last"] != "2026-12-07 23:15:00" || params["progress"] != "65" {
		t.Fatalf("unexpected failParams: %v", params)
	}
	reason, _ := fields["failReason"].(string)
	parsedCode, parsedParams := failreason.Parse(reason)
	if parsedCode != "reconciledStale" {
		t.Fatalf("failreason.Parse(%q) code=%q want reconciledStale", reason, parsedCode)
	}
	if parsedParams["last"] != params["last"] || parsedParams["progress"] != params["progress"] {
		t.Fatalf("parsedParams=%v mismatch with %v", parsedParams, params)
	}
}

type fakeTransientDeleter struct {
	calls [][]string
	err   error
}

func (f *fakeTransientDeleter) Del(_ context.Context, keys ...string) *goredis.IntCmd {
	cp := append([]string(nil), keys...)
	f.calls = append(f.calls, cp)
	return goredis.NewIntResult(int64(len(keys)), f.err)
}

func TestCleanupTaskTransientCacheWith_NilAndEmptySafe(t *testing.T) {
	ctx := context.Background()
	if err := cleanupTaskTransientCacheWith(ctx, nil, "6b180fb9bca012448b02654d"); err != nil {
		t.Fatalf("nil interface returned error: %v", err)
	}
	var typedNil *goredis.Client
	if err := cleanupTaskTransientCacheWith(ctx, typedNil, "6b180fb9bca012448b02654d"); err != nil {
		t.Fatalf("typed nil client returned error: %v", err)
	}
	fake := &fakeTransientDeleter{}
	if err := cleanupTaskTransientCacheWith(ctx, fake, ""); err != nil {
		t.Fatalf("empty taskID returned error: %v", err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("empty taskID should not call Del, got %v", fake.calls)
	}

	prev := redisc.Client
	redisc.Client = nil
	t.Cleanup(func() { redisc.Client = prev })
	cleanupTaskTransientCache(ctx, "6b180fb9bca012448b02654d")
}

func TestCleanupTaskTransientCacheWith_DeletesTmpAndTimeOnly(t *testing.T) {
	ctx := context.Background()
	fake := &fakeTransientDeleter{}
	if err := cleanupTaskTransientCacheWith(ctx, fake, "task123"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := [][]string{{"TaskInfo:tmp:task123", "TaskInfo:time:task123"}}
	if !reflect.DeepEqual(fake.calls, want) {
		t.Fatalf("Del calls = %v, want %v", fake.calls, want)
	}

	errFake := &fakeTransientDeleter{err: errors.New("redis down")}
	if err := cleanupTaskTransientCacheWith(ctx, errFake, "task123"); err == nil {
		t.Fatal("expected error from Del to be returned")
	}
}

func TestNilRedisGuardsInReconcile(t *testing.T) {
	prev := redisc.Client
	redisc.Client = nil
	t.Cleanup(func() { redisc.Client = prev })

	ctx := context.Background()
	if progressFresh(ctx, primitive.NewObjectID()) {
		t.Fatal("progressFresh should return false when redis client is nil")
	}
	gotLive := liveNodes(ctx, map[string]struct{}{"node-a": {}})
	if len(gotLive) != 0 {
		t.Fatalf("liveNodes should be empty when redis client is nil, got %v", gotLive)
	}
	q, o, f, err := RunOnce(ctx)
	if err != nil || q != 0 || o != 0 || f != 0 {
		t.Fatalf("RunOnce with nil redis = (%d, %d, %d, %v), want (0, 0, 0, nil)", q, o, f, err)
	}
}

func TestTerminalFinalizeCleansTransientCacheInvariant(t *testing.T) {
	src, err := os.ReadFile("reconcile.go")
	if err != nil {
		t.Fatalf("read reconcile.go: %v", err)
	}
	s := string(src)
	if got := strings.Count(s, "cleanupTaskTransientCache(ctx,"); got < 3 {
		t.Fatalf("expected cleanupTaskTransientCache in orphan demote, finalizeStaleTasks, and reconcileOrphanPending, got %d", got)
	}
	if strings.Contains(s, `redisc.Client.Del(ctx, "TaskInfo:tmp:"`) {
		t.Fatal("direct Del of TaskInfo:tmp should go through cleanupTaskTransientCache helper")
	}
}
