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
	"errors"
	"sort"
	"strings"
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
	// Assets 库里这个根域已有的资产数。与 Subdomains 一起算「资产/子域」比值：
	// 比值低说明子域多但还没探过，是最该扫的一类；比值高说明重扫边际收益接近零。
	Assets int `json:"assets"`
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
	if mongodb.DB == nil {
		return nil, errors.New("mongodb is not initialized")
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
	scanned := rootdomain.NormalizeTargets(targets)

	// 资产覆盖：按 host 聚合后归并到根域，用于算「已知资产/已知子域」比值。
	//
	// 为什么需要它（2026-12-04 实测）：任务统计里「每任务 93 个资产」看着很好，但资产库几乎不涨 ——
	// 因为 3 天窗口解锁的都是扫过的根域，再扫只是把已知资产确认一遍。
	// 真正该优先的是「子域多、资产少」的根域：说明还没被探过。
	assets := map[string]int{}
	arows, aerr := mongodb.DB.Collection("asset").Aggregate(ctx, []bson.M{
		{"$match": bson.M{"host": bson.M{"$nin": []interface{}{nil, ""}}}},
		{"$group": bson.M{"_id": "$host", "n": bson.M{"$sum": 1}}},
	})
	if aerr != nil {
		return nil, aerr
	}
	defer arows.Close(ctx)
	var docs []struct {
		ID string `bson:"_id"`
		N  int    `bson:"n"`
	}
	if aerr = arows.All(ctx, &docs); aerr != nil {
		return nil, aerr
	}
	for _, d := range docs {
		if root, ok := rootdomain.Root(d.ID); ok {
			assets[root] += d.N
		}
	}

	// 子域太少的根域不进候选：它们的「资产/子域 比值」天然是 0（本来就没几台主机），
	// 按比值排序会把它们全顶到前面，挤掉真正有价值的中型根域。
	// 2026-12-04 实测：不加下限时前 500 条里 492 条是 <20 子域的根域，
	// 与 Tranco 长尾那次是同一个坑（活着但没有资产面）。
	const minSubs = 20
	out := make([]Candidate, 0, len(counts))
	for root, n := range counts {
		if n < minSubs {
			continue
		}
		if _, ok := scanned[root]; ok {
			continue
		}
		if isInfraDomain(root) {
			continue
		}
		pct := 0
		if n > 0 {
			pct = wildcards[root] * 100 / n
		}
		out = append(out, Candidate{Root: root, Subdomains: n, WildcardPct: pct, Assets: assets[root]})
	}
	// 排序：先看「资产/子域」比值低的（没探过的），再按子域数多的（活值大）。
	// 比值相同才按根域名，保证顺序稳定、可复现。
	sort.Slice(out, func(i, j int) bool {
		ri := float64(out[i].Assets) / float64(maxInt(out[i].Subdomains, 1))
		rj := float64(out[j].Assets) / float64(maxInt(out[j].Subdomains, 1))
		if ri != rj {
			return ri < rj
		}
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// infraDomains 共享基础设施域名：它们的「子域」是别人的租户，不是目标企业资产。
//
// 2026-12-04 实测：候选清单头部出现 ap-northeast-1.compute.amazonaws.com 这类条目，
// feeder 会挡（endswith .amazonaws.com），但它们仍占掉候选名额、把真正的候选挤后。
// 放在服务端过滤，一次挡住所有消费方。
var infraDomains = []string{
	"amazonaws.com", "cloudfront.net", "azurewebsites.net", "cloudapp.net",
	"trafficmanager.net", "blob.core.windows.net", "azureedge.net", "herokuapp.com",
	"appspot.com", "sharepoint.com", "github.io", "netlify.app", "vercel.app",
	"pages.dev", "workers.dev", "fastly.net", "akamaihd.net", "cloudflare.net",
	"googleusercontent.com", "storage.googleapis.com",
}

func isInfraDomain(root string) bool {
	if root == "" {
		return true
	}
	for _, base := range infraDomains {
		if root == base || strings.HasSuffix(root, "."+base) {
			return true
		}
	}
	return false
}
