package system

// 产出质量看板：回答「扫描器到底挖出了什么、LLM 怎么看」。
//
// 为什么需要它：这几天最耗时的排查不是修 bug，而是**看不出系统有没有在产出**——
// 漏洞集合一直是 3 条，没人知道是「没挖」还是「挖了没中」。
// 这个端点把三件事变成一眼可见的数字：
//   1. 24 小时内跑了多少任务、完成多少；
//   2. 新产出多少漏洞、按等级分布；
//   3. LLM 判定分布 + 隔离区按原因/模板聚合（哪个模板最吵）。

import (
	"context"
	"sort"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// QualityReport 只读统计，不改任何数据。
func QualityReport(c *gin.Context) {
	response.Success(c, BuildQualityReport(c.Request.Context()), "api.success")
}

// BuildQualityReport 产出质量数字（handler 与 MCP get_quality_report 共用）。
//
// 共用同一份实现的原因与 config-check 一样：同一套口径写两遍，
// 迟早出现「界面上是一个数、Agent 拿到另一个数」，还都自称按同一规则算的。
func BuildQualityReport(reqCtx context.Context) gin.H {
	ctx, cancel := context.WithTimeout(reqCtx, 10*time.Second)
	defer cancel()
	if mongodb.DB == nil {
		return gin.H{"error": "db not ready"}
	}
	cutoff := time.Now().Add(-24 * time.Hour).Format("2006-01-02 15:04:05")
	vuln := mongodb.DB.Collection("vulnerability")
	task := mongodb.DB.Collection("task")
	quar := mongodb.DB.Collection("vulnerabilityQuarantine")

	out := gin.H{}

	// 1) 24h 内任务：开始 / 完成
	started, _ := task.CountDocuments(ctx, bson.M{"creatTime": bson.M{"$gte": cutoff}})
	// 排除「排队过期」被标记失败的任务：它们没跑过，算进完成数会把 24h 产出看板带偏。
	finished, _ := task.CountDocuments(ctx, bson.M{
		"endTime":    bson.M{"$gte": cutoff},
		"status":     bson.M{"$in": []int{3, 4}},
		"failReason": bson.M{"$not": bson.M{"$regex": "^排队超过"}},
	})
	out["tasks"] = gin.H{"created24h": started, "finished24h": finished}

	// 2) 漏洞：24h 新增 + 等级分布
	//
	// 注意两个窗口必须分开命名：之前 byLevel 只统计 24h，却和全量 total 并排返回，
	// 读起来就是「总数 3 条，只有 1 条 low」—— 其实是另外 2 条在 24h 之前（2026-11-26 踩过）。
	// 现在 byLevel24h 与 byLevelAll 都返回，谁也不冒充谁；byLevel 保留为 24h 的旧名兼容。
	fresh, _ := vuln.CountDocuments(ctx, bson.M{"time": bson.M{"$gte": cutoff}})
	levelAgg := func(match bson.M) gin.H {
		res := gin.H{}
		if cur, err := vuln.Aggregate(ctx, bson.A{
			bson.M{"$match": match},
			bson.M{"$group": bson.M{"_id": "$level", "n": bson.M{"$sum": 1}}},
		}); err == nil {
			var rows []bson.M
			_ = cur.All(ctx, &rows)
			_ = cur.Close(ctx)
			for _, r := range rows {
				if k, ok := r["_id"].(string); ok && k != "" {
					res[k] = r["n"]
				}
			}
		}
		return res
	}
	byLevel24 := levelAgg(bson.M{"time": bson.M{"$gte": cutoff}})
	byLevelAll := levelAgg(bson.M{})
	out["vulnerabilities"] = gin.H{
		"new24h":     fresh,
		"byLevel24h": byLevel24,
		"byLevelAll": byLevelAll,
		"byLevel":    byLevel24, // 兼容旧调用方
		"total":      mustCount(ctx, vuln, bson.M{}),
	}

	// 3) LLM 判定分布（全量）
	verdicts := gin.H{"confirmed": 0, "rejected": 0, "needsHuman": 0, "unjudged": 0}
	if cur, err := vuln.Aggregate(ctx, bson.A{
		bson.M{"$group": bson.M{"_id": "$jev.decision", "n": bson.M{"$sum": 1}}},
	}); err == nil {
		var rows []bson.M
		_ = cur.All(ctx, &rows)
		_ = cur.Close(ctx)
		for _, r := range rows {
			switch r["_id"] {
			case "confirmed":
				verdicts["confirmed"] = r["n"]
			case "rejected":
				verdicts["rejected"] = r["n"]
			case "needs_human":
				verdicts["needsHuman"] = r["n"]
			default:
				verdicts["unjudged"] = r["n"]
			}
		}
	}
	out["llm"] = verdicts

	// 4) 隔离区：按原因 + 按模板（找最吵的模板）
	qReasons := gin.H{}
	if cur, err := quar.Aggregate(ctx, bson.A{
		bson.M{"$group": bson.M{"_id": "$reason", "n": bson.M{"$sum": 1}}},
		bson.M{"$sort": bson.M{"n": -1}},
	}); err == nil {
		var rows []bson.M
		_ = cur.All(ctx, &rows)
		_ = cur.Close(ctx)
		for _, r := range rows {
			if k, ok := r["_id"].(string); ok && k != "" {
				qReasons[k] = r["n"]
			}
		}
	}
	topTpl := []bson.M{}
	if cur, err := quar.Aggregate(ctx, bson.A{
		bson.M{"$group": bson.M{"_id": "$vulname", "n": bson.M{"$sum": 1}}},
		bson.M{"$sort": bson.M{"n": -1}},
		bson.M{"$limit": 5},
	}); err == nil {
		_ = cur.All(ctx, &topTpl)
		_ = cur.Close(ctx)
	}
	out["quarantine"] = gin.H{"total": mustCount(ctx, quar, bson.M{}), "byReason": qReasons, "topTemplates": topTpl}

	// 4.5) 证据完整度：漏洞详情里到底有没有原始请求/响应。
	//
	// 为什么单独统计：nuclei 的 ResponseSaveSize 一旦为 0，ResultEvent.Response 会被截成
	// 空串，详情表全是 0 字节——而漏洞列表看起来一切正常（2026-11-26 就是这么埋了几天）。
	// 把这个比例摆到看板上，退化了当场能看见，不用等人工翻详情才发现。
	det := mongodb.DB.Collection("vulnerabilityDetail")
	detTotal := mustCount(ctx, det, bson.M{})
	// 字段名是 req/res（见扫描器 types.VulnerabilityDetail），不是 request/response。
	// 写成后者会永远数出 0，看起来像「nuclei 没存响应」，实际是查错了字段（2026-11-26）。
	withResp := mustCount(ctx, det, bson.M{"res": bson.M{"$nin": []interface{}{"", nil}}})
	withReq := mustCount(ctx, det, bson.M{"req": bson.M{"$nin": []interface{}{"", nil}}})
	out["evidence"] = gin.H{
		"details":      detTotal,
		"withResponse": withResp,
		"withRequest":  withReq,
	}

	// 5) 断流告警（watchdog 写入 system_alerts）
	alertRows := []bson.M{}
	if cur, err := mongodb.DB.Collection("system_alerts").Find(ctx, bson.M{"active": true}); err == nil {
		_ = cur.All(ctx, &alertRows)
		_ = cur.Close(ctx)
	}
	out["alerts"] = alertRows

	// 3.6) 吞吐与延迟：回答「现在快不快」，而不是靠感觉。
	//
	// 用 creatTime→endTime 的墙钟（含排队）：这条数就是用户实际等待的时长，
	// 比「纯扫描时长」更接近体感。排队过期被标记失败的任务不计入（它们没跑过）。
	//
	// 耗时只统计「24h 内创建」的任务：窗口内收尾的老任务（排队几天才跑完、
	// 或被巡检延迟收尾）会把 P90 拉到几天量级，看起来像「每个任务都要几小时」，
	// 实际是历史积压。这类单独计数（stragglers24h），两种事实分开说。
	var durs []float64
	finishedOK, failed24, stragglers := 0, 0, 0
	if cur, err := task.Find(ctx, bson.M{
		"endTime":    bson.M{"$gte": cutoff},
		"status":     bson.M{"$in": []int{3, 4}},
		"failReason": bson.M{"$not": bson.M{"$regex": "^排队超过"}},
	}, options.Find().SetProjection(bson.M{"creatTime": 1, "endTime": 1, "status": 1})); err == nil {
		var rows []bson.M
		_ = cur.All(ctx, &rows)
		_ = cur.Close(ctx)
		const layout = "2006-01-02 15:04:05"
		for _, r := range rows {
			if intOf(r["status"]) == 3 {
				finishedOK++
			} else {
				failed24++
			}
			cs, _ := r["creatTime"].(string)
			es, _ := r["endTime"].(string)
			if cs < cutoff {
				stragglers++
			}
			t0, e0 := time.ParseInLocation(layout, cs, time.Local)
			t1, e1 := time.ParseInLocation(layout, es, time.Local)
			if e0 == nil && e1 == nil && t1.After(t0) && cs >= cutoff {
				durs = append(durs, t1.Sub(t0).Minutes())
			}
		}
	}
	sort.Float64s(durs)
	median, p90 := 0.0, 0.0
	if n := len(durs); n > 0 {
		median = durs[n/2]
		idx := int(float64(n) * 0.9)
		if idx >= n {
			idx = n - 1
		}
		p90 = durs[idx]
	}
	assets24 := mustCount(ctx, mongodb.DB.Collection("asset"), bson.M{"time": bson.M{"$gte": cutoff}})
	subs24 := mustCount(ctx, mongodb.DB.Collection("subdomain"), bson.M{"time": bson.M{"$gte": cutoff}})
	out["throughput"] = gin.H{
		"finished24h":   finishedOK,
		"failed24h":     failed24,
		"medianMinutes": round1(median),
		"p90Minutes":    round1(p90),
		"tasksPerHour":  round1(float64(finishedOK) / 24.0),
		"assets24h":     assets24,
		"subdomains24h": subs24,
		"sampled":       len(durs),
		// stragglers24h: 24h 内收尾、但不是 24h 内创建的任务（排队几天/延迟收尾）。
		// 它们不计入耗时统计，但要让人看见「积压还在被消化」。
		"stragglers24h": stragglers,
	}

	// 3.7) 唯一性：同一个 host 被反复记录会让「子域总数」虚高。
	//
	// 2026-11-30 实测：subdomain 194,269 条里重复组 22,810、重复多出 29,941 条（15.4%）——
	// 同一个 host 每次扫描都新插一条（IP 变了就算新记录），而「去重」子系统存在却从未跑过。
	// 这里只做测量，不删数据：要不要跑去重是运维决定。
	subColl := mongodb.DB.Collection("subdomain")
	subTotal := mustCount(ctx, subColl, bson.M{})
	dupExtra := int64(0)
	dupGroups := int64(0)
	if cur, err := subColl.Aggregate(ctx, bson.A{
		bson.M{"$group": bson.M{"_id": "$host", "n": bson.M{"$sum": 1}}},
		bson.M{"$match": bson.M{"n": bson.M{"$gt": 1}}},
		bson.M{"$group": bson.M{"_id": nil, "groups": bson.M{"$sum": 1}, "extra": bson.M{"$sum": bson.M{"$subtract": bson.A{"$n", 1}}}}},
	}); err == nil {
		var rows []bson.M
		_ = cur.All(ctx, &rows)
		_ = cur.Close(ctx)
		if len(rows) > 0 {
			dupGroups = int64Of(rows[0]["groups"])
			dupExtra = int64Of(rows[0]["extra"])
		}
	}
	rate := 0.0
	if subTotal > 0 {
		rate = round1(float64(dupExtra) * 100 / float64(subTotal))
	}
	out["uniqueness"] = gin.H{
		"subdomainTotal":  subTotal,
		"duplicateGroups": dupGroups,
		"duplicateExtra":  dupExtra,
		"duplicatePct":    rate,
		// 自上次去重以来的累积趋势：没有这个数，用户不知道坏化速度
		"note": "重复 = 同一 host 多条记录（每次扫描 IP 变了就新插一条）；去重子系统存在但未启用时会持续累积",
	}

	return out
}

// int64Of 把 bson 里的整数转成 int64（聚合结果是 int32/int64 混合）。
func int64Of(v interface{}) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	default:
		return 0
	}
}

// intOf 把 bson 里拿到的数字转 int（status 可能是 int32 / int64 / float64）。
func intOf(v interface{}) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case float64:
		return int(x)
	default:
		return -1
	}
}

// round1 保留一位小数：看板上 "12.3 分钟" 比 "12.34567" 好读。
func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func mustCount(ctx context.Context, coll *mongo.Collection, filter bson.M) int64 {
	n, _ := coll.CountDocuments(ctx, filter)
	return n
}
