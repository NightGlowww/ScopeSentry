//go:build integration

package routes

// 计划任务批量启用/停用（上游 ARL-Next 的 /scheduler/stop/batch 与 /recover/batch 的等价物）。
//
// 两件必须守住的事：
//  1) 只切开关，其余配置不能被冲掉 —— 服务层 UpdateScheduledTask 是按零值覆盖的，
//     所以这条接口绝不能走 update；实现里逐条走 SetScheduledTaskState（读全量→只改开关→写回→重挂 job）。
//  2) 全是幽灵 id 时必须是 4xx，不能回 updated=0 还当成功（假成功是最难查的失败）。

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestScheduledStateBatchToggle(t *testing.T) {
	router := SetupRouter()
	token := seedUserAndLogin(t, router)
	stamp := time.Now().UnixNano()
	coll := mongodb.DB.Collection("ScheduledTasks")

	mk := func(suffix string) string {
		name := fmt.Sprintf("it-state-%d-%s", stamp, suffix)
		w := postJSON(t, router, token, "/api/task/scheduled/add", map[string]interface{}{
			"name": name, "node": []string{}, "allNode": true,
			"cycleType": "nhours", "hour": 24, "scheduledTasks": true,
			"target": "it-state.example.com", "targetSource": "general",
		})
		if w.Code != http.StatusOK {
			t.Fatalf("创建计划任务失败 %d: %s", w.Code, w.Body.String())
		}
		var doc struct {
			ID primitive.ObjectID `bson:"_id"`
		}
		if err := coll.FindOne(context.Background(), bson.M{"name": name}).Decode(&doc); err != nil {
			t.Fatalf("读计划任务失败: %v", err)
		}
		return doc.ID.Hex()
	}

	idA := mk("a")
	idB := mk("b")
	t.Cleanup(func() {
		_, _ = coll.DeleteMany(context.Background(), bson.M{"name": bson.M{"$regex": fmt.Sprintf("^it-state-%d", stamp)}})
	})

	stateOf := func(id string) (scheduled, allNode bool) {
		var doc struct {
			ScheduledTasks bool `bson:"scheduledTasks"`
			AllNode        bool `bson:"allNode"`
		}
		oid, _ := primitive.ObjectIDFromHex(id)
		if err := coll.FindOne(context.Background(), bson.M{"_id": oid}).Decode(&doc); err != nil {
			t.Fatalf("读状态失败: %v", err)
		}
		return doc.ScheduledTasks, doc.AllNode
	}

	// 批量停用：两条都要 false，且 allNode 不能丢
	w := postJSON(t, router, token, "/api/task/scheduled/state", map[string]interface{}{
		"ids": []string{idA, idB}, "enabled": false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("批量停用失败 %d: %s", w.Code, w.Body.String())
	}
	for _, id := range []string{idA, idB} {
		if s, a := stateOf(id); s || !a {
			t.Fatalf("停用后状态不对 id=%s scheduled=%v allNode=%v", id, s, a)
		}
	}

	// 批量启用：恢复 true
	w = postJSON(t, router, token, "/api/task/scheduled/state", map[string]interface{}{
		"ids": []string{idA, idB}, "enabled": true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("批量启用失败 %d: %s", w.Code, w.Body.String())
	}
	for _, id := range []string{idA, idB} {
		if s, a := stateOf(id); !s || !a {
			t.Fatalf("启用后状态不对 id=%s scheduled=%v allNode=%v", id, s, a)
		}
	}

	// 部分命中：存在的照改，不存在的收集到 notFound，整体仍 200
	w = postJSON(t, router, token, "/api/task/scheduled/state", map[string]interface{}{
		"ids": []string{idA, "000000000000000000000000"}, "enabled": false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("部分命中应 200，实际 %d: %s", w.Code, w.Body.String())
	}
	if s, _ := stateOf(idA); s {
		t.Fatalf("部分命中时存在的条目应当被更新")
	}

	// 全是幽灵 id：必须 404（不能假成功）
	w = postJSON(t, router, token, "/api/task/scheduled/state", map[string]interface{}{
		"ids": []string{"000000000000000000000000"}, "enabled": true,
	})
	if w.Code != http.StatusNotFound {
		t.Fatalf("全是幽灵 id 应当 404，实际 %d: %s", w.Code, w.Body.String())
	}

	// 空 ids：参数校验 400
	w = postJSON(t, router, token, "/api/task/scheduled/state", map[string]interface{}{
		"ids": []string{}, "enabled": true,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("空 ids 应当 400，实际 %d: %s", w.Code, w.Body.String())
	}
}
