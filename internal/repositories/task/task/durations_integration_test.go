//go:build integration

package task

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"go.mongodb.org/mongo-driver/bson"
)

// 队列 ETA 的数据源：已完成任务的耗时，按「下发时是否带重模块」分堆。
//
// 踩过的坑一：查询要求 startedAt 非空，而这个字段长期没有任何写入方 ——
// 结果永远 0 条样本，节点队列一直显示「未知」。现在 startedAt 在进入运行态时写，
// 历史任务退回 creatTime（含排队时间，属于上限估计，估算器自己会截断异常值）。
//
// 踩过的坑二（2026-11-29）：样本不分轻重，6 条纯资产测绘任务被 nuclei 的中位乘出「2.1 天」。
// 现在入队那一刻把 heavyModules 打在任务文档上，读数时按它分堆；
// 没有这个字段的老数据落进 unknown，只在某一类没样本时兜底。
func TestRecentTaskDurationSamples(t *testing.T) {
	if mongodb.DB == nil {
		t.Skip("mongo not initialized")
	}
	ctx := context.Background()
	coll := mongodb.DB.Collection("task")
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	prefix := "it-dur-" + suffix

	fmtTime := func(t time.Time) string { return t.Format("2006-01-02 15:04:05") }
	base := time.Now().Add(-3 * time.Hour)

	docs := []interface{}{
		// 有 startedAt：精确耗时 10 分钟，跑过重模块
		bson.M{
			"name": prefix + "-heavy", "status": 3,
			"creatTime":    fmtTime(base.Add(-40 * time.Minute)),
			"startedAt":    fmtTime(base),
			"endTime":      fmtTime(base.Add(10 * time.Minute)),
			"heavyModules": true,
		},
		// 没有 startedAt：退回 creatTime，耗时 30 分钟；显式标记为轻任务
		bson.M{
			"name": prefix + "-light", "status": 3,
			"creatTime":    fmtTime(base.Add(30 * time.Minute)),
			"endTime":      fmtTime(base.Add(60 * time.Minute)),
			"heavyModules": false,
		},
		// 老数据：没有 heavyModules 字段，落 unknown
		bson.M{
			"name": prefix + "-legacy", "status": 3,
			"creatTime": fmtTime(base.Add(90 * time.Minute)),
			"endTime":   fmtTime(base.Add(100 * time.Minute)),
		},
		// 运行中：不该进样本
		bson.M{
			"name": prefix + "-running", "status": 1,
			"creatTime": fmtTime(base), "startedAt": fmtTime(base), "endTime": "",
		},
		// 时间倒挂：跳过
		bson.M{
			"name": prefix + "-bad", "status": 3,
			"creatTime": fmtTime(base), "endTime": fmtTime(base.Add(-5 * time.Minute)),
		},
	}
	if _, err := coll.InsertMany(ctx, docs); err != nil {
		t.Fatalf("seed tasks: %v", err)
	}
	t.Cleanup(func() {
		_, _ = coll.DeleteMany(context.Background(), bson.M{"name": bson.M{"$regex": "^" + prefix}})
	})

	svc := NewRepository()
	heavy, light, unknown := svc.RecentTaskDurationSamples(ctx, 50)

	if !contains(heavy, 10) {
		t.Fatalf("重任务堆里应有 10 分钟，拿到 %v", heavy)
	}
	if !contains(light, 30) {
		t.Fatalf("轻任务堆里应有 30 分钟，拿到 %v", light)
	}
	if !contains(unknown, 10) {
		t.Fatalf("没有 heavyModules 的老数据应落 unknown（10 分钟那条也要算进来），拿到 %v", unknown)
	}
	for _, v := range heavy {
		if v == 30 {
			t.Fatalf("轻任务的 30 分钟不该进重任务堆：%v", heavy)
		}
	}
}

func contains(list []float64, want float64) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
