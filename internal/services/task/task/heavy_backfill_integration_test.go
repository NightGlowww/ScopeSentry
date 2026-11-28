//go:build integration

package task

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 历史任务没有 heavyModules，ETA 的「重/轻分堆」就只能退回全量中位。
// 回填用完成时落库的进度快照判定：有合法 [start,end] 的 DirScan / VulnerabilityScan 即重任务。
func TestBackfillHeavyModulesFromSnapshot(t *testing.T) {
	if mongodb.DB == nil {
		t.Skip("mongo not initialized")
	}
	ctx := context.Background()
	taskColl := mongodb.DB.Collection("task")
	snapColl := mongodb.DB.Collection("TaskProgressSnapshot")
	stamp := time.Now().UnixNano()
	prefix := fmt.Sprintf("it-heavy-bf-%d", stamp)

	mk := func(name string) string {
		id := primitive.NewObjectID()
		_, err := taskColl.InsertOne(ctx, bson.M{
			"_id": id, "id": id.Hex(), "name": name, "status": 3,
			"endTime": time.Now().Format("2006-01-02 15:04:05"),
		})
		if err != nil {
			t.Fatalf("seed task: %v", err)
		}
		return id.Hex()
	}
	heavyID := mk(prefix + "-heavy")
	lightID := mk(prefix + "-light")
	// 秒失败：快照里一个模块都没跑过 → 不参与分堆（不能当轻任务基准）
	idleID := mk(prefix + "-idle")
	t.Cleanup(func() {
		_, _ = taskColl.DeleteMany(context.Background(), bson.M{"name": bson.M{"$regex": "^" + prefix}})
		_, _ = snapColl.DeleteMany(context.Background(), bson.M{"taskID": bson.M{"$in": []string{heavyID, lightID, idleID}}})
	})

	// 快照的 data 是「扁平字符串哈希」：键是 <模块>_start / <模块>_end，
	// 不是数组（踩过：塞数组进去 decode 失败，回填把整条任务当读不到直接跳过）。
	// 重任务：DirScan 有合法区间
	if _, err := snapColl.InsertOne(ctx, bson.M{"taskID": heavyID, "target": "a.example.com", "data": bson.M{
		"DirScan_start":           "2026-11-29 05:24:04",
		"DirScan_end":             "2026-11-29 05:31:38",
		"VulnerabilityScan_start": "2026-11-29 05:24:05",
		"VulnerabilityScan_end":   "2026-11-29 05:31:41",
	}}); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}
	// 轻任务：只有资产测绘类模块，重模块起止为空
	if _, err := snapColl.InsertOne(ctx, bson.M{"taskID": lightID, "target": "b.example.com", "data": bson.M{
		"AssetMapping_start": "2026-11-29 05:23:59",
		"AssetMapping_end":   "2026-11-29 05:24:14",
		"DirScan_start":      "",
		"DirScan_end":        "",
	}}); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}

	svc := NewService().(*service)
	scanned, heavy, err := svc.BackfillHeavyModules(ctx, 300)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if scanned < 2 || heavy < 1 {
		t.Fatalf("回填数量不对: scanned=%d heavy=%d", scanned, heavy)
	}

	flagOf := func(id string) (bool, bool) {
		var row struct {
			Heavy *bool `bson:"heavyModules"`
		}
		oid, _ := primitive.ObjectIDFromHex(id)
		if err := taskColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&row); err != nil {
			t.Fatalf("read back: %v", err)
		}
		if row.Heavy == nil {
			return false, false
		}
		return *row.Heavy, true
	}
	if v, ok := flagOf(heavyID); !ok || !v {
		t.Fatalf("跑过目录扫描的任务应回填 heavyModules=true，拿到 set=%v value=%v", ok, v)
	}
	if v, ok := flagOf(lightID); !ok || v {
		t.Fatalf("只有资产测绘的任务应回填 false（不是留空），拿到 set=%v value=%v", ok, v)
	}
	// 一个模块都没跑过（秒失败）：不写标记，宁可留在 unknown 堆里，
	// 也别让「1 分钟就结束」的失败样本变成轻任务的基准中位数。
	if _, ok := flagOf(idleID); ok {
		t.Fatalf("没有模块活动的任务不该被标记（否则污染轻任务样本）")
	}

	// 幂等：再跑一遍不应重复计入（字段已存在就不再扫）
	scanned2, _, err := svc.BackfillHeavyModules(ctx, 300)
	if err != nil {
		t.Fatalf("second backfill: %v", err)
	}
	if scanned2 >= scanned {
		t.Fatalf("第二次不应再扫同一批任务: first=%d second=%d", scanned, scanned2)
	}
}
