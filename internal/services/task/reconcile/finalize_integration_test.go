//go:build integration

package reconcile

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 对账的三种去向，必须在同一轮里各走各的：
//   progress 50  + 重投次数 0  -> 重投（hook 被调用）
//   progress 100              -> 收尾成完成（status=3）
//   progress 70  + 重投次数 3  -> 收尾成失败（status=4）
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
			Status         int    `bson:"status"`
			ReconcileNote  string `bson:"reconcileNote"`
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
