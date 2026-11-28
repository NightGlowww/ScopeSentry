//go:build integration

package task

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
)

// 继续跑的任务要插到队首（节点 LPOP 出队），而不是排到积压后面。
//
// 现场（2026-11-29）：一个 2 目标、实际只跑了 24 分钟的任务，墙上时间 47 小时。
// 队列上限 5 条，每次发布把容器重启 → 巡检把任务重投到队尾 → 排在 5 条长任务后面
// → 再发布一次又是如此。队首重投让一次发布只损失几十秒。
func TestLPushNodeTaskGoesToHead(t *testing.T) {
	if redis.Client == nil {
		t.Skip("redis not initialized")
	}
	ctx := context.Background()
	svc := NewRepository()

	node := fmt.Sprintf("it-lpush-%d", time.Now().UnixNano())
	key := "NodeTask:" + node
	t.Cleanup(func() { _, _ = redis.Client.Del(context.Background(), key).Result() })

	push := func(fn func(context.Context, string, any) error, id string) {
		t.Helper()
		if err := fn(ctx, node, map[string]interface{}{"id": id, "VulnerabilityScan": []string{}, "DirScan": []string{}}); err != nil {
			t.Fatalf("push %s: %v", id, err)
		}
	}
	order := func() []string {
		items, err := redis.Client.LRange(ctx, key, 0, -1).Result()
		if err != nil {
			t.Fatalf("lrange: %v", err)
		}
		out := make([]string, 0, len(items))
		for _, raw := range items {
			var p struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(raw), &p)
			out = append(out, p.ID)
		}
		return out
	}

	// 先进两条普通任务（队尾）
	push(svc.RPushNodeTask, "aaa1")
	push(svc.RPushNodeTask, "aaa2")
	// 再来一条"继续跑"的任务 → 应该在队首
	push(svc.LPushNodeTask, "bbb1")

	got := order()
	if len(got) != 3 || got[0] != "bbb1" {
		t.Fatalf("继续跑的任务应插到队首，实际顺序 %v", got)
	}

	// 幂等：同一条再插一次不应产生重复条目（否则节点会把同一任务跑两遍）
	push(svc.LPushNodeTask, "bbb1")
	if got := order(); len(got) != 3 {
		t.Fatalf("重复插入不应增加条目，实际 %v", got)
	}
}
