// Package nodetasks 回答「某节点此刻在跑哪些任务」。
//
// 2026-11-29：任务并发（MAX_TASKS>1）之后，node:<节点>:currentTask 这个单值键只能装一个 id。
// 两个任务并行时后写的把先写的覆盖掉，服务端于是只认一个「运行中」：
// reconcile 把另一个判成「未在任何节点执行」回退成待开始，还顺手删掉它的进度临时键，
// 状态在 0/1 之间来回跳，队列看起来卡死、任务永远「待开始」（生产实测 16:57 两个任务同时在跑，
// 库里 running 只有 1，另一个挂着 progress=8 却是 status=0）。
//
// 现在节点把 id 写进集合 node:<节点>:runningTasks，单值键退化成「兼容用的 CSV」。
// 读取一律：集合优先 → CSV 单值键兜底。
package nodetasks

import (
	"context"
	"strings"

	redisdriver "github.com/redis/go-redis/v9"
)

// SetKey 节点「运行中任务 id」集合键。
func SetKey(node string) string { return "node:" + node + ":runningTasks" }

// LegacyKey 兼容键：老版本节点只写一个 id，新版本写逗号分隔的 id 列表。
func LegacyKey(node string) string { return "node:" + node + ":currentTask" }

// ParseIDs 兼容纯单值、逗号、分号、空白分隔，并去重保序。
func ParseIDs(v string) []string {
	out := make([]string, 0, 2)
	seen := map[string]struct{}{}
	for _, f := range strings.FieldsFunc(v, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '\r'
	}) {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

// IDsOf 返回该节点声明的运行中任务 id：集合优先，空则回退 CSV 兼容键。
func IDsOf(ctx context.Context, rdb redisdriver.UniversalClient, node string) []string {
	if rdb == nil || node == "" {
		return nil
	}
	if ids, err := rdb.SMembers(ctx, SetKey(node)).Result(); err == nil {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if v, err := rdb.Get(ctx, LegacyKey(node)).Result(); err == nil {
		return ParseIDs(v)
	}
	return nil
}

// Hosts 扫一遍所有节点：任务 id -> 节点名。集合键与兼容键都算，先到先得。
func Hosts(ctx context.Context, rdb redisdriver.UniversalClient) map[string]string {
	out := map[string]string{}
	if rdb == nil {
		return out
	}
	nodes := map[string]struct{}{}
	if keys, err := rdb.Keys(ctx, "node:*:runningTasks").Result(); err == nil {
		for _, k := range keys {
			nodes[strings.TrimSuffix(strings.TrimPrefix(k, "node:"), ":runningTasks")] = struct{}{}
		}
	}
	if keys, err := rdb.Keys(ctx, "node:*:currentTask").Result(); err == nil {
		for _, k := range keys {
			nodes[strings.TrimSuffix(strings.TrimPrefix(k, "node:"), ":currentTask")] = struct{}{}
		}
	}
	for node := range nodes {
		if node == "" {
			continue
		}
		for _, id := range IDsOf(ctx, rdb, node) {
			if _, ok := out[id]; !ok {
				out[id] = node
			}
		}
	}
	return out
}