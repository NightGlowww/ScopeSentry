package mapping

// 候选房源（2026-12-02）：把「库里发现过、但从没主动测绘过的可注册域」变成可查询的清单。
//
// 为什么要有：mapping_feeder 的候选来自 roots.txt + 库内聚合，而库内聚合用的是 Python 的
// 启发式归并（取最后两段 + 28 个多段后缀）—— 它把 x.com.ro / y.com.ro 都塌成假根域 com.ro，
// 与 PSL 口径不一致。同一件事两套规则，界面报的「还有 2047 个没扫」和 feeder 实际能挑的
// 候选就不是同一批。这里让服务端按 PSL 出候选，feeder 直接消费。
//
// 排序按「库里已知子域条数」倒序：已知面越大越可能产出，先扫这些。

import (
	"context"
	"sort"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/utils/rootdomain"
	"go.mongodb.org/mongo-driver/bson"
)

// Candidate 一个还没主动测绘过的根域。
type Candidate struct {
	Root       string `json:"root"`
	Subdomains int    `json:"subdomains"`
	// WildcardPct 库里这批子域带 wildcard 标签的比例（0-100）。
	// 高比例基本等于泛解析：扫一遍只会灌进海量随机子域，产出密度极低。
	// 消费方（feeder）据此跳过，不必再做一次 DNS 探测。
	WildcardPct int `json:"wildcardPct"`
}

// Candidates 返回未测绘的可注册域清单（按已知子域条数倒序），limit <= 0 时默认 50、上限 500。
// Candidates 返回可测绘的根域候选（按已知子域条数倒序）。
//
// days 是「多久没扫过就可以重扫」的窗口。**这里必须带窗口**：
// 原来 targets 取的是「历史上出现过的所有目标」，于是任何扫过一次的根域都不会再成为候选 ——
// feeder 那边的 --rescan-days 只作用于它自己的 scanned 集合，服务端这一层早就把它们滤掉了。
// 结果就是 300+ 档（均产 216 资产）永远进不了候选池（2026-12-03 实测：giants 列表始终为空）。
func Candidates(ctx context.Context, limit, days int) ([]Candidate, error) {
	if days <= 0 {
		days = 3
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	sub := mongodb.DB.Collection("subdomain")
	task := mongodb.DB.Collection("task")

	cursor, err := sub.Aggregate(ctx, []bson.M{
		{"$match": bson.M{"rootDomain": bson.M{"$nin": []interface{}{nil, ""}}}},
		{"$group": bson.M{
			"_id": "$rootDomain",
			"n":   bson.M{"$sum": 1},
			"wc": bson.M{"$sum": bson.M{"$cond": []interface{}{
				bson.M{"$in": []interface{}{"wildcard", bson.M{"$ifNull": []interface{}{"$tags", []interface{}{}}}}},
				1, 0,
			}}},
		}},
	})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	counts := map[string]int{}
	wildcards := map[string]int{}
	var rows []struct {
		ID string `bson:"_id"`
		N  int    `bson:"n"`
		Wc int    `bson:"wc"`
	}
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		root, ok := rootdomain.Root(r.ID)
		if !ok {
			continue
		}
		counts[root] += r.N // 同一个可注册域下的多个 rootDomain 值合并计数
		wildcards[root] += r.Wc
	}

	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Format("2006-01-02 15:04:05")
	targets, err := task.Distinct(ctx, "target", bson.M{
		"target":    bson.M{"$nin": []interface{}{nil, ""}},
		"creatTime": bson.M{"$gte": cutoff},
	})
	if err != nil {
		return nil, err
	}
	scanned, _ := rootdomain.Normalize(targets)

	out := make([]Candidate, 0, len(counts))
	for root, n := range counts {
		if _, ok := scanned[root]; ok {
			continue
		}
		pct := 0
		if n > 0 {
			pct = wildcards[root] * 100 / n
		}
		out = append(out, Candidate{Root: root, Subdomains: n, WildcardPct: pct})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Subdomains != out[j].Subdomains {
			return out[i].Subdomains > out[j].Subdomains
		}
		return out[i].Root < out[j].Root
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
