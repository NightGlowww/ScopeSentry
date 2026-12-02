//go:build integration

package reconcile

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 对账的三种去向，必须在同一轮里各走各的：
//
//	progress 50  + 重投次数 0  -> 重投（hook 被调用）
//	progress 100              -> 收尾成完成（status=3）
//	progress 70  + 重投次数 3  -> 收尾成失败（status=4）
//
// 现场（2026-11-30 05:45 实测）：47 条 status=4 里有 18 条是 11-29 那次发布打断的，
// 进度 10%~90%、模块其实跑完了，只是没人再跑它。老规则直接判死，代价是整条重扫。
func TestFinalizeStaleResumeThenFinalize(t *testing.T) {
	if mongodb.DB == nil || redis.Client == nil {
		t.Skip("mongo/redis not initialized")
	}
	ctx := context.Background()
	col := mongodb.DB.Collection("task")
	stamp := time.Now().UnixNano()

	// 一个「活着」的节点：finalizeStaleTasks 只在有存活节点时才重投
	node := fmt.Sprintf("it-reconcile-%d", stamp)
	nodeKey := "node:" + node
	if _, err := redis.Client.HSet(ctx, nodeKey, "updateTime",
		time.Now().Format("2006-01-02 15:04:05")).Result(); err != nil {
		t.Fatalf("seed node heartbeat: %v", err)
	}
	t.Cleanup(func() { _, _ = redis.Client.Del(context.Background(), nodeKey).Result() })

	// 进度键的最后写入必须早于宽限期，否则 ShouldFinalizeStale 直接跳过
	oldEnd := time.Now().Add(-2 * staleFinalizeGrace).Format("2006-01-02 15:04:05")

	seed := func(name string, progress, attempts int) primitive.ObjectID {
		oid := primitive.NewObjectID()
		doc := bson.M{
			"_id": oid, "id": oid.Hex(), "name": name, "status": 0,
			"progress": progress, "autoResumeCount": attempts,
			"createTime": time.Now().Add(-3 * time.Hour).Format("2006-01-02 15:04:05"),
			"node":       []string{node},
		}
		if _, err := col.InsertOne(ctx, doc); err != nil {
			t.Fatalf("seed task %s: %v", name, err)
		}
		key := "TaskInfo:progress:" + oid.Hex() + ":t"
		if _, err := redis.Client.HSet(ctx, key, "SubdomainScan_end", oldEnd).Result(); err != nil {
			t.Fatalf("seed progress: %v", err)
		}
		t.Cleanup(func() {
			_, _ = col.DeleteOne(context.Background(), bson.M{"_id": oid})
			_, _ = redis.Client.Del(context.Background(), "TaskInfo:progress:"+oid.Hex()+":t").Result()
		})
		return oid
	}

	resumeID := seed("it-reconcile-resume-"+fmt.Sprint(stamp), 50, 0)
	completeID := seed("it-reconcile-complete-"+fmt.Sprint(stamp), 100, 0)
	deadID := seed("it-reconcile-dead-"+fmt.Sprint(stamp), 70, maxResumeAttempts)

	// 重投入口用假的：这里验的是「对账会不会调用它」，真实投递另有集成用例
	called := map[string]int{}
	prev := ResumeHook
	ResumeHook = func(_ context.Context, id string) error {
		called[id]++
		// 真实实现会在这里落 autoResumeCount+1；本用例只关心调用与决策
		_, err := col.UpdateOne(ctx, bson.M{"_id": mustOID(t, id)},
			bson.M{"$set": bson.M{"reconcileNote": "it: resumed"}})
		return err
	}
	t.Cleanup(func() { ResumeHook = prev })

	if _, _, _, err := RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	if called[resumeID.Hex()] != 1 {
		t.Fatalf("progress=50 的任务应当被重投一次，实际 %d 次", called[resumeID.Hex()])
	}
	if called[completeID.Hex()] != 0 || called[deadID.Hex()] != 0 {
		t.Fatalf("100%% 与次数用尽的任务不该重投: complete=%d dead=%d",
			called[completeID.Hex()], called[deadID.Hex()])
	}

	statusOf := func(id primitive.ObjectID) (int, string) {
		var row struct {
			Status        int    `bson:"status"`
			ReconcileNote string `bson:"reconcileNote"`
		}
		if err := col.FindOne(ctx, bson.M{"_id": id}).Decode(&row); err != nil {
			t.Fatalf("read back %s: %v", id.Hex(), err)
		}
		return row.Status, row.ReconcileNote
	}

	if st, note := statusOf(completeID); st != 3 {
		t.Fatalf("progress=100 应当收尾成完成，got status=%d note=%q", st, note)
	}
	if st, _ := statusOf(deadID); st != 4 {
		t.Fatalf("重投次数用尽应当判失败，got status=%d", st)
	}
	if _, note := statusOf(resumeID); note != "it: resumed" {
		t.Fatalf("重投路径没落到 reconcileNote: %q", note)
	}
}

func mustOID(t *testing.T, hex string) primitive.ObjectID {
	t.Helper()
	oid, err := primitive.ObjectIDFromHex(hex)
	if err != nil {
		t.Fatalf("bad object id %q: %v", hex, err)
	}
	return oid
}

// 跑到 100% 却被孤儿规则按回待开始的任务，必须靠 finalize 收成完成。
//
// 现场（2026-12-02 13:19 实测 map-auto-1796183307-4）：11:48 建、12:40 逐目标进度 100%、
// endTime 已经写下，status 却是 0，failReason 还挂着「未在任何节点执行，状态回退为待开始」。
// 成因是两步连招：节点在 SREM 与完成回报之间留下窗口 → 提升分支把 status=3 翻回 1 →
// 下一轮判孤儿回退成 0；等 TaskInfo:progress 的 TTL 到期，lastEnd 变零值，finalize 的
// ShouldFinalizeStale 永远返回 false，于是这条任务停在「待开始 / 进度 100%」不动，还会被重扫一遍。
func TestOrphanedCompletedTaskFinalizesAsComplete(t *testing.T) {
	if mongodb.DB == nil || redis.Client == nil {
		t.Skip("mongo/redis not initialized")
	}
	ctx := context.Background()
	col := mongodb.DB.Collection("task")
	stamp := time.Now().UnixNano()

	node := fmt.Sprintf("it-reconcile-100-%d", stamp)
	if _, err := redis.Client.HSet(ctx, "node:"+node, "updateTime",
		time.Now().Format("2006-01-02 15:04:05")).Result(); err != nil {
		t.Fatalf("seed node heartbeat: %v", err)
	}
	t.Cleanup(func() { _, _ = redis.Client.Del(context.Background(), "node:"+node).Result() })

	// 故意不写 TaskInfo:progress —— 等价于 TTL 已过期，lastEnd 是零值。
	oid := primitive.NewObjectID()
	seedDoc := bson.M{
		"_id": oid, "id": oid.Hex(), "name": "it-reconcile-100-" + fmt.Sprint(stamp),
		"status": 1, "progress": 100, "autoResumeCount": 0,
		"creatTime":  time.Now().Add(-2 * time.Hour).Format("2006-01-02 15:04:05"),
		"endTime":    time.Now().Add(-90 * time.Minute).Format("2006-01-02 15:04:05"),
		"failReason": "reconciled: 未在任何节点执行，状态回退为待开始",
	}
	if _, err := col.InsertOne(ctx, seedDoc); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	t.Cleanup(func() { _, _ = col.DeleteOne(context.Background(), bson.M{"_id": oid}) })

	prev := ResumeHook
	ResumeHook = func(_ context.Context, id string) error {
		t.Fatalf("跑到 100%% 的任务不该被重投：%s", id)
		return nil
	}
	t.Cleanup(func() { ResumeHook = prev })

	if _, _, _, err := RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	var row struct {
		Status        int    `bson:"status"`
		ReconcileNote string `bson:"reconcileNote"`
		FailReason    string `bson:"failReason"`
	}
	if err := col.FindOne(ctx, bson.M{"_id": oid}).Decode(&row); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if row.Status != 3 {
		t.Fatalf("进度 100%% 的孤儿任务应当收成完成(status=3)，got status=%d failReason=%q", row.Status, row.FailReason)
	}
	if row.ReconcileNote == "" {
		t.Fatalf("完成收尾必须留下 reconcileNote，用户才知道这是对账收的")
	}
	if row.FailReason != "" {
		t.Fatalf("完成的任务不该留着失败痕迹，got %q", row.FailReason)
	}
}

// 终态任务不能被「节点还声称在跑」翻回运行中。
//
// 这条是上面那个 bug 的上半截：节点删除自己与回报完成之间有窗口，声明还在、库里已经 status=3，
// 老的提升分支（status != 1）把完成的任务改回运行中，紧接着就被判成孤儿。
func TestTerminalTaskNotResurrected(t *testing.T) {
	if mongodb.DB == nil || redis.Client == nil {
		t.Skip("mongo/redis not initialized")
	}
	ctx := context.Background()
	col := mongodb.DB.Collection("task")
	stamp := time.Now().UnixNano()

	node := fmt.Sprintf("it-reconcile-term-%d", stamp)
	if _, err := redis.Client.HSet(ctx, "node:"+node, "updateTime",
		time.Now().Format("2006-01-02 15:04:05")).Result(); err != nil {
		t.Fatalf("seed node heartbeat: %v", err)
	}
	t.Cleanup(func() { _, _ = redis.Client.Del(context.Background(), "node:"+node).Result() })

	oid := primitive.NewObjectID()
	if _, err := col.InsertOne(ctx, bson.M{
		"_id": oid, "id": oid.Hex(), "name": "it-reconcile-term-" + fmt.Sprint(stamp),
		"status": 3, "progress": 100,
		"creatTime": time.Now().Add(-2 * time.Hour).Format("2006-01-02 15:04:05"),
		"endTime":   time.Now().Add(-time.Hour).Format("2006-01-02 15:04:05"),
	}); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	t.Cleanup(func() { _, _ = col.DeleteOne(context.Background(), bson.M{"_id": oid}) })

	// 节点仍然声明它在跑（窗口期的真实形态）
	setKey := nodetasks.SetKey(node)
	if _, err := redis.Client.SAdd(ctx, setKey, oid.Hex()).Result(); err != nil {
		t.Fatalf("seed running set: %v", err)
	}
	t.Cleanup(func() { _, _ = redis.Client.Del(context.Background(), setKey).Result() })

	prev := ResumeHook
	ResumeHook = func(_ context.Context, id string) error { return nil }
	t.Cleanup(func() { ResumeHook = prev })

	if _, _, _, err := RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	var row struct {
		Status int `bson:"status"`
	}
	if err := col.FindOne(ctx, bson.M{"_id": oid}).Decode(&row); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if row.Status != 3 {
		t.Fatalf("已完成的任务被提升分支复活了：status=%d（应为 3）", row.Status)
	}
}
