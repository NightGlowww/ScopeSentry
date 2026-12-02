package system

// 配置自检：一次列出「该配的东西有没有真的接上」。
//
// 起因（2026-11-26）：一天之内踩了三次同一类坑——
//   · 6 个扫描模板里 5 个模块是 null，任务照跑但爬虫/目录扫描没执行，界面上看不出来；
//   · FOFA key 存在 config 里，但 subfinder 的 provider 列表是空的，key 从没被用上；
//   · GitHub 泄露监控页面空白，因为既没有任务也没有 token。
// 共同点：配置项存在，但没接到消费者上。这个端点把「有没有接上」变成可查的事实。

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	dbredis "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/services/backup"
	fofasvc "github.com/Autumn-27/ScopeSentry/internal/services/fofa"
	"github.com/Autumn-27/ScopeSentry/internal/services/jev"
	"github.com/Autumn-27/ScopeSentry/internal/services/watchdog"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// criticalModules 少了就跑不出东西的模块：没有子域/端口/URL 就没有资产面。
// optionalModules 是增强项：很多模板（尤其 recon 档）故意不配，缺了不算错。
// VulnerabilityScan 不在任何一类里：nuclei 插件是在组装扫描载荷时注入的
// （见 services/task/common.GetScanTemplate 里往 Parameters.VulnerabilityScan 塞 nuclei 与 -t），
// 模板文档里本来就该是空的 —— 早先把它算成必需，导致自检永远红：7 个模板必然「全部不完整」。
var criticalModules = constants.TemplateCoreModules

var optionalModules = constants.TemplateAdvisoryModules

// moduleConfigured 判断模板里某个模块是否真的配了东西。
//
// 踩过的坑（2026-11-29）：模板文档的真实结构是 Parameters.<模块> = {插件hash: 配置}，
// 而这里原先按顶层 d[模块].(bson.A) 查数组 —— 类型断言永远失败，于是「7 个模板全部不完整」
// 这种吓人的结论其实是自检自己在骗人。现在优先读 Parameters，并兼容顶层数组的老文档。
// 只看 Parameters：扫描载荷就是从这里取的（GetScanTemplate → ParameterParser）。
func moduleConfigured(params bson.M, module string) bool {
	if params == nil {
		return false
	}
	v, ok := params[module]
	return ok && nonEmptyModule(v)
}

// nonEmptyModule 数组、映射、文档三种形态都算，空值一律不算。
func nonEmptyModule(v interface{}) bool {
	switch x := v.(type) {
	case bson.A:
		return len(x) > 0
	case bson.M:
		return len(x) > 0
	case bson.D:
		return len(x) > 0
	case []interface{}:
		return len(x) > 0
	case map[string]interface{}:
		return len(x) > 0
	}
	return false
}

type CheckItem struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// toStrSlice 把 bson 数组转成字符串切片（只保留字符串元素，其它忽略）。
func toStrSlice(v interface{}) []string {
	out := []string{}
	switch x := v.(type) {
	case bson.A:
		for _, it := range x {
			if s, ok := it.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case []interface{}:
		for _, it := range x {
			if s, ok := it.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, x...)
	}
	return out
}

// sliceHasString 把 bson 里拿到的数组（bson.A / []interface{} / []string）当字符串集合查。
func sliceHasString(v interface{}, want string) bool {
	switch x := v.(type) {
	case bson.A:
		for _, it := range x {
			if s, ok := it.(string); ok && s == want {
				return true
			}
		}
	case []interface{}:
		for _, it := range x {
			if s, ok := it.(string); ok && s == want {
				return true
			}
		}
	case []string:
		for _, s := range x {
			if s == want {
				return true
			}
		}
	}
	return false
}

// ConfigCheck 只读自检，不改任何东西。
func ConfigCheck(c *gin.Context) {
	ok, items := BuildItems(c.Request.Context())
	response.Success(c, gin.H{"ok": ok, "items": items}, "api.success")
}

// BuildItems 跑一遍自检，返回整体结论与各项明细。
//
// handler 与 MCP 的 get_config_check 共用这一份逻辑：同样的判断写两遍，
// 迟早出现「界面上绿、Agent 那边红」的矛盾，而且两边都自以为对。
// fofaProviderItem FOFA 数据源自检。
//
// 三个问题在界面上长得一模一样：「key 没配」「key 配了但 provider 不可用」「余额 0」。
// 这一项把它们分开，Agent 拿到结论就能直接说下一步该做什么。
func fofaProviderItem(parent context.Context) CheckItem {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	return fofaItemFromStatus(fofasvc.DefaultService().ProviderStatus(ctx), ctx.Err())
}

// fofaItemFromStatus 是上面那一项的判定本身，抽成纯函数以便单测直接钉住：
// 这条判定错了，用户会去改一个本来没问题的配置（或者反过来，看着绿色却一条都查不出来）。
func fofaItemFromStatus(status fofasvc.ProviderStatusResponse, ctxErr error) CheckItem {
	if !status.Configured {
		return CheckItem{"fofa_provider", false,
			"未配置 fofa.key（系统配置 fofa.key / 环境变量 FOFA_KEY / FOFA 页面填写三选一）"}
	}
	detail := "keySource=" + status.KeySource
	if status.Available {
		if status.Balance != nil && status.Balance.FofaPoint != nil {
			detail += " fofaPoint=" + itoa64(*status.Balance.FofaPoint)
			if *status.Balance.FofaPoint <= 0 {
				// 余额为 0 时 key 是好的、provider 也说「可用」，但查询会一条不返回
				return CheckItem{"fofa_provider", false, detail + "（余额为 0，查询不会返回任何结果）"}
			}
		}
		return CheckItem{"fofa_provider", true, detail}
	}
	if ctxErr != nil {
		// 超时不是「配错了」：key 确实在，只是余额查不到。降级成已知信息，不判红。
		return CheckItem{"fofa_provider", true, detail + "（余额查询超时，未判定可用性）"}
	}
	if status.Reason != "" {
		detail += " reason=" + status.Reason
	}
	return CheckItem{"fofa_provider", false, detail}
}

func itoa64(v float64) string { return fmt.Sprintf("%.0f", v) }

func BuildItems(reqCtx context.Context) (bool, []CheckItem) {
	ctx, cancel := context.WithTimeout(reqCtx, 8*time.Second)
	defer cancel()
	items := []CheckItem{}
	if mongodb.DB == nil {
		return false, items
	}

	// 1) 模板完整性
	var tplMissing int
	var tplTotal int
	var critNotes []string
	var optNotes []string
	// 漏洞面统计：见下面第 6 项
	var tplWithVulList, tplNucleiSelected int
	var vulnMismatch []string
	cur, _ := mongodb.DB.Collection("ScanTemplates").Find(ctx, bson.M{})
	if cur != nil {
		var docs []bson.M
		_ = cur.All(ctx, &docs)
		_ = cur.Close(ctx)
		tplTotal = len(docs)
		for _, d := range docs {
			params, _ := d["Parameters"].(bson.M)
			name, _ := d["name"].(string)
			// 漏洞面：vullist 设了清单，但 VulnerabilityScan 里没勾 nuclei 插件
			// （注入分支见 services/task/common.GetScanTemplate：不在数组里就整段跳过）
			if len(toStrSlice(d["vullist"])) > 0 {
				tplWithVulList++
				if sliceHasString(d["VulnerabilityScan"], constants.PluginNuclei) {
					tplNucleiSelected++
				} else if name != "" && len(vulnMismatch) < 5 {
					vulnMismatch = append(vulnMismatch, name)
				}
			}
			var critMissing, optMissing []string
			for _, m := range criticalModules {
				if !moduleConfigured(params, m) {
					critMissing = append(critMissing, m)
				}
			}
			for _, m := range optionalModules {
				if !moduleConfigured(params, m) {
					optMissing = append(optMissing, m)
				}
			}
			if len(critMissing) > 0 {
				tplMissing++
				if name != "" && len(critNotes) < 5 {
					critNotes = append(critNotes, name+"("+strings.Join(critMissing, ",")+")")
				}
			}
			if len(optMissing) > 0 && name != "" && len(optNotes) < 5 {
				optNotes = append(optNotes, name+"("+strings.Join(optMissing, ",")+")")
			}
		}
	}
	tplDetail := "total=" + itoa(tplTotal) + " critical_missing=" + itoa(tplMissing)
	if len(critNotes) > 0 {
		tplDetail += " " + strings.Join(critNotes, " ")
	}
	if len(optNotes) > 0 {
		// 未配的增强模块只做信息，不影响结论：recon 档故意不配它们
		tplDetail += " optional_not_configured: " + strings.Join(optNotes, " ")
	}
	items = append(items, CheckItem{"templates", tplMissing == 0, tplDetail})

	// 6) 漏洞面：模板设了漏洞模板清单（vullist），但没勾选 nuclei 插件。
	//
	// 代码语义（services/task/common.GetScanTemplate）：只有 VulnerabilityScan 数组里含 nuclei 插件 hash 时，
	// 才会把 vullist 拼成 "-t …" 注入该阶段；不在数组里就整段跳过 —— 任务照跑、日志不报错，
	// 只是永远不会有漏洞结果。2026-11-30 实测：9 个模板 vullist 都写着「All Poc」，VulnerabilityScan 全为空，
	// 于是全站不跑 nuclei，而看板上只是「没有新漏洞」，看不出是配置没接上。
	vulnDetail := "templates_with_vullist=" + itoa(tplWithVulList) +
		" nuclei_selected=" + itoa(tplNucleiSelected)
	if len(vulnMismatch) > 0 {
		vulnDetail += " 设置了清单但没勾 nuclei 插件: " + strings.Join(vulnMismatch, ",")
	}
	if tplWithVulList > 0 && tplNucleiSelected == 0 {
		vulnDetail += "（这些模板不会产出漏洞：注入分支要求 VulnerabilityScan 含 nuclei 插件）"
	}
	// 第二道闸门在节点侧：扫描容器 env 的 SS_SKIP_MODULES 若含 VulnerabilityScan，
	// 模板勾了也不会执行（线上即如此：SS_SKIP_MODULES=DirScan,WafScan,VulnerabilityScan,WebCrawler）。
	// 服务端读不到节点 env，所以这条永远挂在 detail 上，不依赖模板侧是否已勾。
	vulnDetail += "（第二道闸门在节点：SS_SKIP_MODULES 若含 VulnerabilityScan，勾了也不执行）"
	items = append(items, CheckItem{"vuln_scan", !(tplWithVulList > 0 && tplNucleiSelected == 0), vulnDetail})

	// 7) MCP 访问面：哪些 key 实际是「全权限」，以及有没有过期还挂着的。
	//
	// 历史 key 的 scope 是空数组，按 ScopeAllowed 的语义等同 "*"（见 services/mcpguard）。
	// 这种「隐式全权」比显式通配更危险：看名字以为是单一用途的自动化 key，实际能删项目、能停任务。
	// 2026-11-30 实测：artex 这条就是这样，另外两条显式写了 scope。
	keyColl := mongodb.DB.Collection("api_key")
	enabledKeys, implicitFull, explicitWild, expiredKeys := 0, 0, 0, 0
	var implicitNames []string
	if kc, err := keyColl.Find(ctx, bson.M{"enabled": true}); err == nil {
		var docs []bson.M
		_ = kc.All(ctx, &docs)
		_ = kc.Close(ctx)
		now := time.Now()
		for _, d := range docs {
			enabledKeys++
			name, _ := d["name"].(string)
			scope := toStrSlice(d["scope"])
			if len(scope) == 0 {
				implicitFull++
				if name != "" && len(implicitNames) < 5 {
					implicitNames = append(implicitNames, name)
				}
			} else {
				for _, sc := range scope {
					if sc == "*" {
						explicitWild++
						break
					}
				}
			}
			if exp, ok := d["expires_at"].(primitive.DateTime); ok && exp.Time().Before(now) {
				expiredKeys++
			}
		}
	}
	keyDetail := "enabled=" + itoa(enabledKeys) + " implicit_full=" + itoa(implicitFull) +
		" explicit_wildcard=" + itoa(explicitWild) + " expired=" + itoa(expiredKeys)
	if len(implicitNames) > 0 {
		keyDetail += " 未写 scope（等同 *）: " + strings.Join(implicitNames, ",")
	}
	items = append(items, CheckItem{"mcp_keys", implicitFull == 0 && expiredKeys == 0, keyDetail})

	// 8) 备份：多久没备份、总量多大、有没有残留错误。
	//
	// 线上实测（2026-11-30）：只有两份 11-28 的手工备份（各 3.4GB），之后没有任何新备份，
	// 而界面上完全看不出来——「有没有备份」只能靠人去翻接口。备份停了不是「慢一点」，
	// 是出事时没有退路，所以这条要给红。
	const backupMaxAge = 7 * 24 * time.Hour
	bkDetail := "none"
	bkOK := false
	if bkSvc := backup.NewService(); bkSvc != nil {
		st := bkSvc.Status()
		list, _ := bkSvc.List()
		newest := ""
		var newestAt time.Time
		var totalSize int64
		for _, b := range list {
			totalSize += b.Size
			// CreatedAt 是 RFC3339 字符串（models.BackupInfo），解析失败就跳过——
			// 备份时间算不出来不该让整条自检崩掉，但也不能悄悄当成"刚备份过"。
			at, perr := time.Parse(time.RFC3339, b.CreatedAt)
			if perr != nil {
				continue
			}
			if at.After(newestAt) {
				newestAt = at
				newest = b.Name
			}
		}
		if len(list) == 0 {
			bkDetail = "count=0 —— 没有任何备份，出事时无法恢复"
		} else if newestAt.IsZero() {
			bkDetail = "count=" + itoa(len(list)) + " 但有一条备份的时间解析失败，无法判断新鲜度"
		} else {
			age := time.Since(newestAt)
			bkOK = age <= backupMaxAge
			bkDetail = "count=" + itoa(len(list)) +
				" newest=" + newest +
				" age=" + age.Round(time.Hour).String() +
				" total=" + humanBytes(totalSize)
			if st.LastError != "" {
				bkOK = false
				bkDetail += " lastError=" + st.LastError
			}
			if st.Running {
				bkDetail += " (备份进行中)"
			}
			if age > backupMaxAge {
				bkDetail += " —— 超过 " + backupMaxAge.String() + " 没有新备份"
			}
		}
	}
	items = append(items, CheckItem{"backups", bkOK, bkDetail})

	// 9) 定时任务：有没有「排上了但永远不会跑」的（next_run_time 零值或已经过期）。
	//
	// 这条是 2026-11-30 实测的延伸：去重任务注册后库里的 next_run_time 是零值
	// （executeJob 只在跑过一次后才写），任何读这个字段的地方都会以为它永不运行。
	// 修完之后仍然需要一个哨兵：调度器挂了、job 丢了，next_run_time 会停在过去。
	schedColl := mongodb.DB.Collection("scheduled")
	schedTotal, schedOverdue, schedZero := 0, 0, 0
	var overdueNames []string
	var nearest time.Time
	if sc, err := schedColl.Find(ctx, bson.M{}); err == nil {
		var jobs []bson.M
		_ = sc.All(ctx, &jobs)
		_ = sc.Close(ctx)
		nowT := time.Now()
		for _, j := range jobs {
			schedTotal++
			name, _ := j["name"].(string)
			next, _ := j["next_run_time"].(primitive.DateTime)
			switch {
			case next.Time().IsZero():
				schedZero++
				if name != "" && len(overdueNames) < 5 {
					overdueNames = append(overdueNames, name+"(未排期)")
				}
			case next.Time().Before(nowT.Add(-5 * time.Minute)):
				schedOverdue++
				if name != "" && len(overdueNames) < 5 {
					overdueNames = append(overdueNames, name+"(逾期)")
				}
			default:
				if nearest.IsZero() || next.Time().Before(nearest) {
					nearest = next.Time()
				}
			}
		}
	}
	schedDetail := "jobs=" + itoa(schedTotal) + " overdue=" + itoa(schedOverdue) + " unscheduled=" + itoa(schedZero)
	if !nearest.IsZero() {
		schedDetail += " next=" + nearest.Format("01-02 15:04")
	}
	if len(overdueNames) > 0 {
		schedDetail += " " + strings.Join(overdueNames, ",")
	}
	items = append(items, CheckItem{"scheduled_jobs", schedOverdue == 0 && schedZero == 0, schedDetail})

	// 10) 模板引用的字典/端口字典是否都存在。
	//
	// 扫描参数里的 {dict.cat.name} / {port.name} 是在下发前替换的（ParameterParser），
	// 找不到就**原样留在参数里**下发给节点、只写一条日志——扫描器收到的是字面量占位符，
	// 端口扫描/子域爆破于是静默退化。2026-11-30 实测：线上三处引用都命中，但没有任何东西
	// 保证以后改模板时不会引用一个不存在的字典。
	dictKeys := map[string]bool{}
	if dc, derr := mongodb.DB.Collection("dictionary").Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"category": 1, "name": 1})); derr == nil {
		var dicts []bson.M
		_ = dc.All(ctx, &dicts)
		_ = dc.Close(ctx)
		for _, d := range dicts {
			cat, _ := d["category"].(string)
			name, _ := d["name"].(string)
			if cat != "" && name != "" {
				dictKeys[strings.ToLower(cat+"."+name)] = true
			}
		}
	}
	portKeys := map[string]bool{}
	if pc, perr := mongodb.DB.Collection("PortDict").Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"name": 1})); perr == nil {
		var ports []bson.M
		_ = pc.All(ctx, &ports)
		_ = pc.Close(ctx)
		for _, d := range ports {
			if name, ok := d["name"].(string); ok && name != "" {
				portKeys[strings.ToLower(name)] = true
			}
		}
	}
	placeholderRe := regexp.MustCompile(`\{(dict|port)\.([A-Za-z0-9_.-]+)\}`)
	missingRefs := map[string]bool{}
	refCount := 0
	if tc, terr := mongodb.DB.Collection("ScanTemplates").Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"Parameters": 1})); terr == nil {
		var tpls []bson.M
		_ = tc.All(ctx, &tpls)
		_ = tc.Close(ctx)
		for _, t := range tpls {
			params, _ := t["Parameters"].(bson.M)
			for _, mod := range params {
				modMap, ok := mod.(bson.M)
				if !ok {
					continue
				}
				for _, raw := range modMap {
					val, ok := raw.(string)
					if !ok {
						continue
					}
					for _, m := range placeholderRe.FindAllStringSubmatch(val, -1) {
						kind, key := strings.ToLower(m[1]), strings.ToLower(m[2])
						refCount++
						switch kind {
						case "dict":
							if !dictKeys[key] {
								missingRefs["{dict."+m[2]+"}"] = true
							}
						case "port":
							if !portKeys[key] {
								missingRefs["{port."+m[2]+"}"] = true
							}
						}
					}
				}
			}
		}
	}
	refNames := make([]string, 0, len(missingRefs))
	for k := range missingRefs {
		refNames = append(refNames, k)
	}
	sort.Strings(refNames)
	refDetail := "refs=" + itoa(refCount) + " dictionaries=" + itoa(len(dictKeys)) + " port_dicts=" + itoa(len(portKeys))
	if len(refNames) > 0 {
		refDetail += " 引用了不存在的字典: " + strings.Join(refNames, ",")
	}
	items = append(items, CheckItem{"dict_refs", len(refNames) == 0, refDetail})

	// 2) subfinder provider：有 key 却没接进去的，单独点出来
	var sfVal string
	if err := mongodb.DB.Collection("config").FindOne(ctx, bson.M{"name": "SubfinderApiConfig"}).Decode(&bson.M{}); err == nil {
		var doc bson.M
		if mongodb.DB.Collection("config").FindOne(ctx, bson.M{"name": "SubfinderApiConfig"}).Decode(&doc) == nil {
			sfVal, _ = doc["value"].(string)
		}
	}
	wired := 0
	if sfVal != "" {
		for _, line := range strings.Split(sfVal, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "#") || !strings.Contains(line, ":") {
				continue
			}
			if !strings.HasSuffix(line, "[]") && strings.Contains(line, "[") {
				wired++
			}
		}
	}
	var keyDocs []bson.M
	if kc, err := mongodb.DB.Collection("config").Find(ctx, bson.M{"type": bson.M{"$in": []string{"fofa", "github", "llm", "openai"}}}); err == nil {
		_ = kc.All(ctx, &keyDocs)
		_ = kc.Close(ctx)
	}
	items = append(items, CheckItem{"subfinder_providers", wired > 0,
		"wired=" + itoa(wired) + " stored_keys=" + itoa(len(keyDocs))})

	// 3) GitHub 泄露监控
	gt, _ := mongodb.DB.Collection("github_task").CountDocuments(ctx, bson.M{})
	gtok, _ := mongodb.DB.Collection("config").CountDocuments(ctx, bson.M{"name": "github.token"})
	items = append(items, CheckItem{"github_monitor", gt > 0 && gtok > 0,
		"tasks=" + itoa(int(gt)) + " token=" + itoa(int(gtok))})

	// 3.5) FOFA 数据源：以前完全没有这一项，于是「为什么 FOFA 导入一条都没有」只能靠人去猜 ——
	// key 存了但 provider 不可用、key 没存、余额为 0，三种原因在界面上一模一样。
	//
	// 判据分两层：配置在不在（读库/环境，毫秒级），provider 能不能用（真打一次余额接口）。
	// 余额查询给 2s 上限并允许超时降级：诊断工具不该因为外部站点慢而整块变红。
	items = append(items, fofaProviderItem(reqCtx))

	// 4) 节点与队列：节点在线状态在 Redis（node:<name> 哈希），不在 Mongo。
	// 之前查 Mongo 的 node 集合永远是 0，会误报「没有节点」。
	nodes := 0
	fresh := 0
	queue := 0
	staleNames := []string{}
	knownNodes := map[string]bool{}
	orphanQueues := []string{}
	if dbredis.Client != nil {
		if keys, err := dbredis.Client.Keys(ctx, "node:*").Result(); err == nil {
			for _, k := range keys {
				if strings.Contains(k, ":currentTask") {
					continue
				}
				knownNodes[strings.TrimPrefix(k, "node:")] = true
				if t, terr := dbredis.Client.Type(ctx, k).Result(); terr != nil || t != "hash" {
					continue
				}
				nodes++
				// 只数 key 是不够的：2026-11-26 一个节点卡死后心跳停在 20:15，
				// 这里仍然报 nodes=1 ok，队列被堵了半小时没人发现。
				// 所以按 updateTime 判新鲜度，僵尸节点单独列出来。
				upd, herr := dbredis.Client.HGet(ctx, k, "updateTime").Result()
				last, perr := time.ParseInLocation("2006-01-02 15:04:05", upd, time.Local)
				if herr == nil && perr == nil && time.Since(last) < watchdog.StaleAfter {
					fresh++
				} else {
					staleNames = append(staleNames, strings.TrimPrefix(k, "node:"))
				}
			}
		}
		if qk, err := dbredis.Client.Keys(ctx, "NodeTask:*").Result(); err == nil {
			for _, k := range qk {
				n, lerr := dbredis.Client.LLen(ctx, k).Result()
				if lerr != nil {
					continue
				}
				queue += int(n)
				// 孤儿队列：key 里的节点名不在节点集合里（节点改名/删除后的遗留）。
				// 这些任务永远没有节点会去 LPOP，界面却一直显示「排队中」——
				// 也是「最老任务等了 124 小时」这类现象的一种来源。
				if name := strings.TrimPrefix(k, "NodeTask:"); n > 0 && !knownNodes[name] {
					orphanQueues = append(orphanQueues, name+"("+itoa(int(n))+")")
				}
			}
		}
	}
	// 队列里最老的任务等了多久：只看数量看不出「33 个里有 23 个是 5 天前的」，
	// 而后者才是队列永远不流动的真正原因。
	oldest := ""
	if mongodb.DB != nil {
		var t struct {
			CreatTime string `bson:"creatTime"`
		}
		opts := options.FindOne().SetSort(bson.M{"creatTime": 1}).SetProjection(bson.M{"creatTime": 1})
		if err := mongodb.DB.Collection("task").FindOne(ctx, bson.M{"status": 0}, opts).Decode(&t); err == nil && t.CreatTime != "" {
			if created, perr := time.ParseInLocation("2006-01-02 15:04:05", t.CreatTime, time.Local); perr == nil {
				oldest = " oldest=" + time.Since(created).Round(time.Hour).String()
			}
		}
	}
	detail := "nodes=" + itoa(nodes) + " fresh=" + itoa(fresh) + " queued_tasks=" + itoa(queue) + oldest
	if len(staleNames) > 0 {
		detail += " stale=" + strings.Join(staleNames, ",")
	}
	if len(orphanQueues) > 0 {
		detail += " orphan_queues=" + strings.Join(orphanQueues, ",")
	}
	// 有孤儿队列说明有任务永远不会被领取，不能算 ok
	items = append(items, CheckItem{"nodes", fresh > 0 && len(orphanQueues) == 0, detail})

	// 5) LLM
	// 判定后端：agent/harness 优先，其次是 LLM。两者都配了才算完整。
	// agentMode: external（配了 AGENT_VERIFIER_CMD）/ builtin（JEV_AGENT=builtin）/ ""（纯模型）。
	// 三者的能力差别很大：external/builtin 会真的重打一遍请求，纯模型只能读旧证据。
	agentMode := jev.AgentMode()
	if agentMode == "" {
		agentMode = "none"
	}
	items = append(items, CheckItem{"llm", jev.Enabled() || agentMode != "none",
		"agent=" + agentMode + " provider=" + jev.ProviderName() + " enabled=" + boolStr(jev.Enabled())})

	ok := true
	for _, it := range items {
		if !it.OK {
			ok = false
		}
	}
	return ok, items
}

// humanBytes 人类可读的字节数（备份体积动辄 GB，写 3493768646 没法读）。
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return itoa(int(n)) + "B"
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTP"[exp])
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte(48 + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
