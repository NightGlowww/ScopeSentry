//go:build integration

package task

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 入队那一刻要把「这条要不要跑重模块」记到任务文档上。
//
// 为什么非要这一步：排队 ETA 按轻重分堆取中位。没有这个标记，历史上所有任务都落进
// unknown，估算只能退回全量中位 —— 于是「6 条纯资产测绘任务」继续被 nuclei 的中位
// 乘出两天（2026-11-29 线上）。标记写在 RPushNodeTask 这个唯一出口上，
// 建任务 / 补投 / 计划任务都覆盖。
func TestRPushNodeTaskMarksHeavyModules(t *testing.T) {
	if mongodb.DB == nil || redis.Client == nil {
		t.Skip("mongo/redis not initialized")
	}
	ctx := context.Background()
	coll := mongodb.DB.Collection("task")
	svc := NewRepository()

	node := fmt.Sprintf("it-heavy-%d", time.Now().UnixNano())
	queueKey := "NodeTask:" + node
	t.Cleanup(func() {
		_, _ = redis.Client.Del(context.Background(), queueKey).Result()
	})

	seed := func(name string) primitive.ObjectID {
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(ctx, bson.M{"_id": id, "id": id.Hex(), "name": name, "status": 0})
		if err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
		t.Cleanup(func() { _, _ = coll.DeleteOne(context.Background(), bson.M{"_id": id}) })
		return id
	}
	markOf := func(id primitive.ObjectID) (bool, bool) {
		var row struct {
			Heavy *bool `bson:"heavyModules"`
		}
		if err := coll.FindOne(ctx, bson.M{"_id": id}).Decode(&row); err != nil {
			t.Fatalf("read back: %v", err)
		}
		if row.Heavy == nil {
			return false, false
		}
		return *row.Heavy, true
	}

	// 1) 带 nuclei：heavyModules=true
	heavyID := seed("it-heavy-nuclei")
	heavyPayload := map[string]interface{}{
		"id":                heavyID.Hex(),
		"VulnerabilityScan": []string{constants.PluginNuclei},
		"DirScan":           []string{},
	}
	if err := svc.RPushNodeTask(ctx, node, heavyPayload); err != nil {
		t.Fatalf("push heavy: %v", err)
	}
	if v, ok := markOf(heavyID); !ok || !v {
		t.Fatalf("带 nuclei 的任务应标记 heavyModules=true，拿到 set=%v value=%v", ok, v)
	}

	// 2) 带目录扫描也算重
	dirID := seed("it-heavy-dir")
	if err := svc.RPushNodeTask(ctx, node, map[string]interface{}{
		"id": dirID.Hex(), "VulnerabilityScan": []string{}, "DirScan": []string{constants.PluginDirScan},
	}); err != nil {
		t.Fatalf("push dir: %v", err)
	}
	if v, ok := markOf(dirID); !ok || !v {
		t.Fatalf("带目录扫描的任务应标记 heavyModules=true，拿到 set=%v value=%v", ok, v)
	}

	// 3) 纯资产测绘：显式 false（不是「没标记」，否则会落进 unknown 堆）
	lightID := seed("it-light")
	if err := svc.RPushNodeTask(ctx, node, map[string]interface{}{
		"id": lightID.Hex(), "VulnerabilityScan": []string{}, "DirScan": []string{},
	}); err != nil {
		t.Fatalf("push light: %v", err)
	}
	if v, ok := markOf(lightID); !ok || v {
		t.Fatalf("不带重模块的任务应标记 heavyModules=false，拿到 set=%v value=%v", ok, v)
	}

	// 快照要能说出这条排在哪个节点，ETA 才能按同一队列累加
	snap := svc.TaskQueueSnapshot(ctx)
	entry, found := snap[lightID.Hex()]
	if !found {
		t.Fatalf("快照里应能查到刚入队的任务")
	}
	if entry.Node != node {
		t.Fatalf("快照的 Node 字段 = %q，期望 %q", entry.Node, node)
	}
	if entry.Nuclei || entry.DirScan {
		t.Fatalf("纯资产测绘这条不该带重模块标记：%+v", entry)
	}
}
