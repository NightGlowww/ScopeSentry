package mcp

// 测绘容量对 Agent 开放（2026-12-02）。
//
// 被问「还要扫多久 / 为什么慢 / 还有多少没扫」时，之前只能人去跑 ops 脚本、或者凭感觉回答。
// 这里把同一组数字放进 MCP，且用 Go 的 publicsuffix 做可注册域归并 —— 库里的 rootDomain
// 字段混着 qaa.priceline.com 这种三段主机名，直接 distinct 会把房源算高 3.8 倍
// （实测 8329 vs 2192），ops 脚本里的启发式归并只能算近似。

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson"
	"golang.org/x/net/publicsuffix"
)

const getMappingStatusToolDesc = `测绘容量：还有多少根域没扫、跑得多快、预计多久扫完。

回答「资产发现太慢 / 还要扫多久」这类问题时先看它，不要凭任务列表猜。

返回字段：
- roots: { inLibrary, registrable, scanned, neverScanned, dirty }
  inLibrary = subdomain.rootDomain 去重个数；registrable = 归并到可注册域后的个数；
  scanned = 作为任务目标出现过的可注册域；neverScanned = 库里发现过但从没主动测绘过；
  dirty = 归一化时被丢弃的脏值（null / 无点 / 非法）。
- rate: { finished24h, tasksPerHour, etaDays }（etaDays = neverScanned / tasksPerHour / 24）
- quality: { lowYield, lowYieldPct, finishedAll }（完成后 asset=0 且子域<=2 的占比）
- queue: { pending, running }
- samples: 最多 5 个未扫根域（便于人工抽查）`

type mappingStatusInput struct {
	SampleLimit int `json:"sampleLimit,omitempty" jsonschema:"上限 20；未扫根域的抽样条数（默认 5）"`
}

func getMappingStatus(ctx context.Context, _ *mcp.CallToolRequest, in mappingStatusInput) (*mcp.CallToolResult, any, error) {
	if mongodb.DB == nil {
		return errorResult("数据库未就绪", nil)
	}
	if in.SampleLimit <= 0 {
		in.SampleLimit = 5
	}
	if in.SampleLimit > 20 {
		in.SampleLimit = 20
	}

	sub := mongodb.DB.Collection("subdomain")
	task := mongodb.DB.Collection("task")

	rawRoots, err := sub.Distinct(ctx, "rootDomain", bson.M{"rootDomain": bson.M{"$nin": []interface{}{nil, ""}}})
	if err != nil {
		return errorResult("读取根域失败", err)
	}
	targets, err := task.Distinct(ctx, "target", bson.M{"target": bson.M{"$nin": []interface{}{nil, ""}}})
	if err != nil {
		return errorResult("读取任务目标失败", err)
	}

	normalized, dirty := normalizeRootSet(rawRoots)
	scannedSet, _ := normalizeRootSet(targets)
	never := make([]string, 0, len(normalized))
	for r := range normalized {
		if _, ok := scannedSet[r]; !ok {
			never = append(never, r)
		}
	}
	sort.Strings(never)

	cutoff := time.Now().Add(-24 * time.Hour).Format("2006-01-02 15:04:05")
	finished24h, _ := task.CountDocuments(ctx, bson.M{"status": 3, "endTime": bson.M{"$gte": cutoff}})
	finishedAll, _ := task.CountDocuments(ctx, bson.M{"status": 3})
	lowYield, _ := task.CountDocuments(ctx, bson.M{"status": 3,
		"stats.asset": bson.M{"$lte": 0}, "stats.subdomain": bson.M{"$lte": 2}})
	pending, _ := task.CountDocuments(ctx, bson.M{"status": 0})
	running, _ := task.CountDocuments(ctx, bson.M{"status": 1})

	rate := float64(finished24h) / 24.0
	eta := 0.0
	if rate > 0 {
		eta = float64(len(never)) / rate / 24.0
	}
	lowPct := 0.0
	if finishedAll > 0 {
		lowPct = float64(lowYield) * 100 / float64(finishedAll)
	}
	samples := never
	if len(samples) > in.SampleLimit {
		samples = samples[:in.SampleLimit]
	}

	return jsonToolResult(map[string]interface{}{
		"roots": map[string]interface{}{
			"inLibrary":    len(rawRoots),
			"registrable":  len(normalized),
			"scanned":      len(scannedSet),
			"neverScanned": len(never),
			"dirty":        dirty,
		},
		"rate": map[string]interface{}{
			"finished24h":  finished24h,
			"tasksPerHour": round1(rate),
			"etaDays":      round1(eta),
		},
		"quality": map[string]interface{}{
			"lowYield":    lowYield,
			"lowYieldPct": round1(lowPct),
			"finishedAll": finishedAll,
		},
		"queue":   map[string]interface{}{"pending": pending, "running": running},
		"samples": samples,
	})
}

// normalizeRootSet 把一批域名归一到可注册域集合，返回集合与被丢弃的脏值数量。
//
// 用 publicsuffix 而不是「取最后两段」：com.cn、co.uk 这类多段后缀取两段会得到假根域，
// 反而把房源算多。脏值（空、无点、非法）计入 dirty 而不是静默丢掉 ——
// 「库里有多少条根域数据本身是坏的」也是要看的指标。
func normalizeRootSet(raw []interface{}) (map[string]struct{}, int) {
	out := make(map[string]struct{}, len(raw))
	dirty := 0
	for _, v := range raw {
		s, ok := v.(string)
		if !ok {
			dirty++
			continue
		}
		s = strings.TrimSpace(strings.ToLower(s))
		s = strings.Trim(s, ".")
		if s == "" || !strings.Contains(s, ".") {
			dirty++
			continue
		}
		// IP 会被 PSL 当成「最后一段是 TLD」硬解析成 10.0.0.1 这种值（实测），
		// 于是地址冒充了房源。先按 IP 排除。
		if net.ParseIP(s) != nil {
			dirty++
			continue
		}
		// 私有后缀（`*.azurewebsites.net`、`*.herokuapp.com` 这类托管域）在 PSL 里是一整个后缀：
		// EffectiveTLDPlusOne 会把 `00.azurewebsites.net` 原样返回，于是 7630 个托管子域各自成为
		// 一个「房源」，房源数瞬间虚高到 8700（2026-12-02 实测：真实可注册域 1125）。
		// 对我们来说这类是「一台共享主机」，按后缀本身算一个房源。
		if suffix, icann := publicsuffix.PublicSuffix(s); !icann {
			out[suffix] = struct{}{}
			continue
		}
		root, err := publicsuffix.EffectiveTLDPlusOne(s)
		if err != nil {
			// IP 或单标签本来就不该进根域集合：当成脏值，不冒充房源
			if r, herr := helper.GetRootDomain(s); herr == nil && r != "" && strings.Contains(r, ".") {
				out[r] = struct{}{}
				continue
			}
			dirty++
			continue
		}
		out[root] = struct{}{}
	}
	return out, dirty
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}
