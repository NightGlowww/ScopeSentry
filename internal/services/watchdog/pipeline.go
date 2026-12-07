package watchdog

// 流水线断流告警 + 僵尸节点自愈。
//
// 起因（2026-11-26）：漏洞集合两天没有新记录，而任务一直在跑。
// 当时没有任何机制提示「扫描器在跑但没产出」，是靠人问「怎么就这点资产」才发现的。
// 这个循环每 30 分钟检查三条最关键的信号，把结论写进 system_alerts，
// 由 /api/system/quality-report 一并返回，界面和运维脚本都能看到。
//
// 三类告警：
//   1. tasks_stalled —— 队列里有任务、但 2 小时内一个都没完成（节点卡住/看门狗循环重启）
//   2. no_findings   —— 6 小时内完成了 >=3 个任务，却一条新漏洞都没有（链路某段断了）
//   3. node_zombie   —— 节点心跳停更但 currentTask 还挂着：整个队列被一个死节点堵住
//
// 第 3 条不只是告警，还会**自动释放**：清掉 currentTask、把任务标记为失败。
// 2026-11-26 实测：扫描器跑完一个目标后卡死（心跳停在 20:15，进程还在占 40% CPU），
// currentTask 一直挂着，队列里 32 个任务一动不动，而 /api/system/config-check 仍报
// nodes=1 ok —— 因为那里只数 key 存不存在，不看 updateTime。僵尸节点不释放，队列就永远不流动。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskstats"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func ts(t time.Time) string { return t.Format("2006-01-02 15:04:05") }

// terminalSet 统一的终态写入：跑到 100% 的任务按「完成」收尾，其余按「失败」。
//
// 100% 的含义是每个目标都写了 *_end、资产已逐目标落库，缺的只有节点的完成回执；
// 把它记成失败会在列表里留下「进度 100% / 失败」这种自相矛盾的记录
// （2026-11-30 实测：24h 内 25 条失败里有 9 条是 100% 被收成失败的）。
// 完成路径不写 failCode/failParams —— 界面上一个「失败码」配一个「已完成」是两句话打架。
func terminalSet(progress int, reason, code string, params bson.M, now time.Time) bson.M {
	if progress >= 100 {
		return bson.M{"status": 3, "endTime": ts(now), "reconcileNote": reason}
	}
	set := bson.M{"status": 4, "failReason": reason, "endTime": ts(now)}
	if code != "" {
		set["failCode"] = code
	}
	if params != nil {
		set["failParams"] = params
	}
	return set
}

// templatesWithVulnStage 返回真正会跑漏洞扫描的模板名。
//
// 模板里 VulnerabilityScan / DirScan 是「模块 hash → 参数」的映射，空映射等于不跑。
// 光看字段存在会把空阶段也算进来（线上 default 模板就是 {}, {} 的形状）。
func templatesWithVulnStage(ctx context.Context) []string {
	col := mongodb.DB.Collection("ScanTemplates")
	cur, err := col.Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"name": 1, "VulnerabilityScan": 1}))
	if err != nil {
		return nil
	}
	defer func() { _ = cur.Close(ctx) }()
	out := []string{}
	for cur.Next(ctx) {
		var row struct {
			Name              string                 `bson:"name"`
			VulnerabilityScan map[string]interface{} `bson:"VulnerabilityScan"`
		}
		if derr := cur.Decode(&row); derr != nil || row.Name == "" {
			continue
		}
		if len(row.VulnerabilityScan) > 0 {
			out = append(out, row.Name)
		}
	}
	return out
}

// bsonInt 把 bson.M 里拿到的数值转成 int（Find 出来是 int32/int64，直接断言会 panic）。
func bsonInt(v interface{}) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

// taskMeta 读任务当前进度（0-100）与原始任务名。拿不到进度就按 0 处理：宁可判失败也不要把没跑完的标成完成。
func taskMeta(ctx context.Context, task *mongo.Collection, id primitive.ObjectID) (int, string) {
	if task == nil {
		return 0, ""
	}
	var row struct {
		Progress int    `bson:"progress"`
		Name     string `bson:"name"`
	}
	if err := task.FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(bson.M{"progress": 1, "name": 1})).Decode(&row); err != nil {
		return 0, ""
	}
	return row.Progress, row.Name
}

// resolveZombieTaskInfo 整理僵尸任务终态所需的任务名：通知使用任务名（空则回退任务 id），
// 产出冻结仍以原始任务名为准（空串时 Freeze 安全跳过，避免匹配全库）。
func resolveZombieTaskInfo(rawName, taskID string) (notifyName, freezeName string) {
	freezeName = strings.TrimSpace(rawName)
	if freezeName != "" {
		return freezeName, freezeName
	}
	return taskID, ""
}

// str 把 bson 解出来的 interface{} 转成字符串（任务名为空时 Freeze 会拒绝统计）。
func str(v interface{}) string {
	s, _ := v.(string)
	return s
}

// StaleAfter 心跳停更多久算「节点不新鲜」。
//
// 别把阈值调小：扫描器收到配置更新时是 os.Exit(0) 让容器重启来生效的
// （internal/configupdater），而重启后要重新加载 14438 个 POC、字典、WebFinger 等，
// 2026-11-26 实测从进程退出到心跳恢复用了约 7 分钟。阈值小于这个数，
// 每次「服务端一部署 → 节点重启」都会被误判成僵尸，把正在跑的任务标成失败。
// 15 分钟留了一倍余量，同时又比「等到人发现」快得多。
const StaleAfter = 15 * time.Minute

// Start 默认每 5 分钟检查一次（watchdogInterval 可配）；用 PIPELINE_WATCHDOG=off 关闭。
func Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(watchdogInterval())
		defer t.Stop()
		for {
			_, _ = Check(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// Check 跑一轮检查，返回是否可以立即观察到的结果（给运维接口用）。
func Check(ctx context.Context) (map[string]interface{}, error) {
	if mongodb.DB == nil {
		return nil, fmt.Errorf("db not ready")
	}
	now := time.Now()
	task := mongodb.DB.Collection("task")
	vuln := mongodb.DB.Collection("vulnerability")
	alerts := mongodb.DB.Collection("system_alerts")

	// 1) 任务停滞：队列非空但 2h 无完成
	queued := 0
	if redis.Client != nil {
		if keys, err := redis.Client.Keys(ctx, "NodeTask:*").Result(); err == nil {
			for _, k := range keys {
				if n, err := redis.Client.LLen(ctx, k).Result(); err == nil {
					queued += int(n)
				}
			}
		}
	}
	// 「完成」不能把过期排队的任务算进去：它们不是跑完的，是被队列清理标记的。
	// 否则 watchdow 自己的 no_findings 会被自己的清理动作触发（2026-11-26 实测 27 条）。
	notExpired := bson.M{"$not": primitive.Regex{Pattern: "^排队超过"}}
	finished2h, _ := task.CountDocuments(ctx, bson.M{
		"endTime":    bson.M{"$gte": ts(now.Add(-2 * time.Hour))},
		"status":     bson.M{"$in": []int{3, 4}},
		"failReason": notExpired,
	})
	busy := false
	if redis.Client != nil {
		if keys, err := redis.Client.Keys(ctx, "node:*:currentTask").Result(); err == nil {
			for _, k := range keys {
				if v, err := redis.Client.Get(ctx, k).Result(); err == nil && v != "" {
					busy = true
				}
			}
		}
	}
	setAlert(ctx, alerts, "tasks_stalled", queued > 0 && !busy && finished2h == 0,
		"队列里有 "+itoa(queued)+" 个任务，但没有任何节点在跑、且 2 小时内无任务完成——调度或链路卡住了")

	// 2) 无产出：6h 完成 >=3 个**带漏洞扫描**的任务，却 0 新漏洞。
	//
	// 这个口径必须跟模板对齐（2026-11-30 实测）：线上 feeder 用的 default 模板里
	// VulnerabilityScan / DirScan 都是空的，只做资产测绘；把「测绘任务的完成数」拿去
	// 要求「新漏洞」必然恒假，告警就永久亮着——永久告警比没有告警更糟，
	// 它训练人去忽略这一栏。所以先算出哪些模板真的含漏洞扫描，只统计这些任务。
	vulnTemplates := templatesWithVulnStage(ctx)
	finished6h := int64(0)
	if len(vulnTemplates) > 0 {
		finished6h, _ = task.CountDocuments(ctx, bson.M{
			"endTime":    bson.M{"$gte": ts(now.Add(-6 * time.Hour))},
			"status":     bson.M{"$in": []int{3, 4}},
			"failReason": notExpired,
			"template":   bson.M{"$in": vulnTemplates},
		})
	}
	new6h, _ := vuln.CountDocuments(ctx, bson.M{"time": bson.M{"$gte": ts(now.Add(-6 * time.Hour))}})
	// 隔离区也是产出：候选先进 vulnerabilityQuarantine 等证据核验，
	// 只数 vulnerability 会把「有候选但都在核验」误判成链路断了。
	quar := mongodb.DB.Collection("vulnerabilityQuarantine")
	newQuar6h, _ := quar.CountDocuments(ctx, bson.M{"time": bson.M{"$gte": ts(now.Add(-6 * time.Hour))}})
	noFindMsg := "6 小时内完成了 " + itoa(int(finished6h)) + " 个带漏洞扫描的任务，但没有任何新漏洞（含隔离区候选）——检查 WebCrawler/DirScan/VulnerabilityScan 是否在链路里"
	if len(vulnTemplates) == 0 {
		noFindMsg = "当前没有任何模板启用 VulnerabilityScan：线上任务只做资产测绘、不会产出漏洞——需要漏洞面时给模板加上该阶段"
	}
	setAlert(ctx, alerts, "no_findings", len(vulnTemplates) > 0 && finished6h >= 3 && new6h+newQuar6h == 0, noFindMsg)

	// 3) 僵尸节点：心跳停更 + currentTask 挂着 → 释放队列
	zombies := reconcileZombieNodes(ctx, task, queued)
	setAlert(ctx, alerts, "node_zombie", len(zombies) > 0,
		"有 "+itoa(len(zombies))+" 个节点心跳停更却还占着任务，已释放："+strings.Join(zombies, "；"))

	// 4) 排队过久的任务：等着的任务里有一半是几天前的，新任务永远轮不上。
	//
	// 2026-11-26 实测：队列 33 个任务，最老的是 11-19（等了 7 天），按单个任务
	// 20~40 分钟算，光这批就要 11~22 小时；再叠上持续新建的任务，队列只进不出。
	// 处理办法是把「超过窗口还没开始」的排队意图过期掉（任务记录保留，可 retest），
	// 并把它的队列项一起摘掉——只改 status 不动 Redis，节点照样会把它捞起来跑。
	expired := expireStaleQueued(ctx, task)
	setAlert(ctx, alerts, "stale_queue", len(expired) > 0,
		"有 "+itoa(len(expired))+" 个任务排队超过 "+queueMaxAge().String()+" 仍未开始，已过期并移出队列")

	// 5) 幽灵运行中：任务是 status=1，但没有任何节点在跑它、也不在任何队列里。
	//
	// 2026-11-26 实测：扫描器跑完一个目标后没能把「任务结束」发出去，进程被配置更新
	// 重启；重启后节点从队列取下一个，那个任务就永远挂在 status=1 —— 既没人跑，
	// 也不会被 tasks_stalled 抓到（队列里确实有别的任务在动）。
	// 判断依据用进度写入时间：Redis 里 TaskInfo:progress:<taskId>:* 的字段值就是时间戳，
	// 超过 phantomAfter 没有新写入，再加上「既非 currentTask 也不在队列」，才能断定没人会跑它。
	phantoms := reconcilePhantomRunning(ctx, task)
	setAlert(ctx, alerts, "phantom_running", len(phantoms) > 0,
		"有 "+itoa(len(phantoms))+" 个任务标记为运行中，但没有节点在跑、也不在队列里，已判定失败："+strings.Join(phantoms, "；"))

	// 6) 活着但不产出：节点还在跑某个任务，但超过窗口没有任何进度写入。
	//
	// 这类任务会把整个队列堵死，而上面三条都抓不到（见 stalledAfter 的注释）。
	// 判失败 + 告警；节点本身要不要重启交给人（或外部重启策略），watchdog 不动它。
	stalledTasks, stalledNodes := reconcileStalledRunning(ctx, task)
	setAlert(ctx, alerts, "stalled_running", len(stalledTasks) > 0,
		"有 "+itoa(len(stalledTasks))+" 个任务在运行中超过 "+itoa(int(stalledAfter().Minutes()))+
			" 分钟没有进度写入，已判定失败（节点仍在执行，需重启释放队列）："+strings.Join(stalledNodes, "、"))

	// 7) 支路断流：IP 资产聚合的暂存表在进数据，但 IPAsset 一条都不再更新。
	//
	// 2026-12-01 实测：worker.Run() 返回前 cancel 了自己的 ctx，两个常驻 worker 在进程
	// 起来 3 秒后就永久退出——重启以来 IPAssetTmp 堆到 6.8 万条、IPAsset 37 小时没有
	// 新写入、资产截图全空。上面 6 条一条都抓不到：任务在跑、资产在入库、队列在流动，
	// 断的只是「聚合」这条支路，只能靠「暂存表积压 + 目标表停写」这对组合看出来。
	//
	// 判据用 _id 内嵌时间戳，不看业务 time 字段：那个字段是资产的「首见时间」，
	// 原地 upsert 不会变，按它判断会把「一直在更新」误判成「早就停了」。
	ipTmp, _ := mongodb.DB.Collection("IPAssetTmp").CountDocuments(ctx, bson.M{})
	ipLastWrite := newestObjectIDTime(ctx, "IPAsset")
	ipFiring, ipMsg := ipBacklogAlert(ipTmp, ipLastWrite, now)
	setAlert(ctx, alerts, "ipasset_backlog", ipFiring, ipMsg)

	// 8) 空闲槽位：节点声明在跑的任务数少于自己的并发上限，而队列里还有货。
	//
	// 2026-12-02 实测：JP 节点 MAX_TASKS=6、队列 9 条，runningTasks 只有 4 个，节点 CPU 185%/600%
	// —— 不是算力不够，是取任务的循环卡死了两个（重启后立刻恢复 6/6）。这种「少跑但看起来正常」
	// 的形态没有任何告警会亮：任务在跑、产出在增长，只是慢了三分之一。
	idleSlots := checkIdleSlots(ctx)
	setAlert(ctx, alerts, "node_slots_idle", len(idleSlots) > 0,
		"有 "+itoa(len(idleSlots))+" 个节点在队列有余量时没跑满并发槽位："+strings.Join(idleSlots, "；")+
			"——多半是取任务循环卡死，重启该节点即可恢复")

	return map[string]interface{}{
		"queued": queued,
		"busy":   busy,
		// 漏洞面覆盖：哪些模板真的会跑漏洞扫描、窗口内跑了几个、隔离区新增多少
		"vulnTemplates":      vulnTemplates,
		"finished6hWithVuln": finished6h,
		"newVuln6h":          new6h,
		"newQuarantine6h":    newQuar6h,
		"zombies":            zombies,
		"phantoms":           phantoms,
		"expired":            expired,
		// 卡住判定：任务数、涉及节点、以及当前生效的窗口（分钟）
		"stalled":         stalledTasks,
		"stalledNodes":    stalledNodes,
		"stalledAfterMin": int(stalledAfter().Minutes()),
		// 当前生效的排队过期窗口：Mongo 配置改了以后，这里能立刻看到实际生效值，
		// 不必等到有任务过期才反推。
		"queueMaxAgeH": int(queueMaxAge().Hours()),
		// IP 资产聚合的支路健康度：积压条数 + 目标表多久没写入（分钟，从未写入为 -1）
		"ipAssetTmp":     ipTmp,
		"ipAssetIdleMin": ipAssetIdleMinutes(ipLastWrite, now),
		// 空闲槽位：哪个节点没跑满、差多少（空切片表示都跑满了）
		"idleSlots": idleSlots,
	}, nil
}

// ipBacklogWarn / ipAssetStaleAfter：暂存表积压多少条、目标表停写多久，才算聚合断流。
//
// 两个条件必须同时成立：正常跑批时暂存表本来就有几百条（500 条一批、3 秒一轮），
// 只按积压判断会一直亮着；而目标表停写单看也不够——没有新 IP 时它本来就不写。
const (
	ipBacklogWarn   int64 = 3000
	ipAssetStaleFor       = 60 * time.Minute
)

// newestObjectIDTime 取集合里最新一条文档的写入时间（ObjectId 自带 4 字节时间戳）。
// 空集合或读失败返回零值，由调用方决定怎么解释。
func newestObjectIDTime(ctx context.Context, collection string) time.Time {
	var row struct {
		ID primitive.ObjectID `bson:"_id"`
	}
	err := mongodb.DB.Collection(collection).FindOne(ctx, bson.M{},
		options.FindOne().SetSort(bson.D{{Key: "_id", Value: -1}}).SetProjection(bson.M{"_id": 1})).
		Decode(&row)
	if err != nil {
		return time.Time{}
	}
	return row.ID.Timestamp()
}

// ipAssetIdleMinutes 目标表停写分钟数；从未写入返回 -1（0 会和「刚刚写过」混在一起）。
func ipAssetIdleMinutes(lastWrite, now time.Time) int {
	if lastWrite.IsZero() {
		return -1
	}
	return int(now.Sub(lastWrite).Minutes())
}

// ipBacklogAlert 是「IP 资产聚合断流」的唯一口径，抽成纯函数以便直接测边界。
func ipBacklogAlert(tmp int64, lastWrite, now time.Time) (bool, string) {
	if tmp <= ipBacklogWarn {
		return false, ""
	}
	idle := "从未写入过"
	if !lastWrite.IsZero() {
		if now.Sub(lastWrite) <= ipAssetStaleFor {
			return false, ""
		}
		idle = itoa(int(now.Sub(lastWrite).Minutes())) + " 分钟没有新写入"
	}
	return true, "IP 资产聚合停了：" + itoa(int(tmp)) + " 条待处理还没消化（阈值 " +
		itoa(int(ipBacklogWarn)) + "），IPAsset " + idle + "——检查 worker.IPAssetHandle 是否还在跑"
}

// queueMaxAge 排队多久算过期。
//
// 取值顺序：Mongo config{name:"task.queueMaxAgeH"} > 环境变量 TASK_QUEUE_MAX_AGE_H > 默认 72h。
// 为什么要 Mongo 这一层：容器的环境变量只能在重建容器时改，而重建这个服务端会把
// 面板和节点一起折腾一遍（2026-11-26 踩过）。放一条配置就能随时调窗口。
var queueCfg struct {
	sync.Mutex
	value    time.Duration
	loadedAt time.Time
}

// stalledAfter 运行中的任务多久没有进度写入，就判定「模块卡住」。
//
// 现场（2026-11-29）：nuclei 没有时间上限，一个目标能卡 30 分钟以上；那条 2 目标的任务
// 从 11-24 跑到 11-29 仍是 85%、卡在 VulnerabilityScan，节点活着（心跳正常）却再没有
// 任何进度写入。watchdog 原有的三条路径都抓不到它：
//
//	tasks_stalled      要求「没有任何节点在跑」，而它正是 currentTask；
//	phantom_running    要求「既非 currentTask 也不在队列」；
//	node_zombie        要求心跳停更，而节点心跳是好的。
//
// 于是队列被一条永远跑不完的任务堵了 5 天。这里补上第四条：**活着但不产出**。
func stalledAfter() time.Duration {
	if v := strings.TrimSpace(os.Getenv("WATCHDOG_STALLED_AFTER_MIN")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Minute
		}
	}
	return 60 * time.Minute
}

// StalledAfterMinutes 对外暴露当前生效的卡住窗口（分钟）：
// 巡检判失败、界面标「卡住」，必须是同一个口径，否则会出现「界面说卡住、巡检不管」。
func StalledAfterMinutes() int { return int(stalledAfter().Minutes()) }

// stallDecision 判定「卡住」的纯函数：给口径一个可测的落点。
func stallDecision(now, last time.Time, threshold time.Duration) (bool, time.Duration) {
	if last.IsZero() {
		return false, 0
	}
	elapsed := now.Sub(last)
	if elapsed < threshold {
		return false, elapsed
	}
	return true, elapsed
}

// busyTaskIDs 节点声明正在跑的任务 → 节点名。
//
// 2026-11-29：一个节点可以同时跑多个任务，单值键 currentTask 只能装一个，
// 所以这里读「运行中集合」再回退兼容键；只读单值键会让第二个任务的停滞永远发现不了。
func busyTaskIDs(ctx context.Context) map[string]string {
	if redis.Client == nil {
		return map[string]string{}
	}
	return nodetasks.Hosts(ctx, redis.Client)
}

// reconcileStalledRunning 把「节点在跑、但长时间没有进度」的任务判失败。
// 注意：不清节点的 currentTask —— 节点还卡在那个模块里，清掉只会让状态更假；
// 真正的解法是重启节点，告警里会写清楚。
func reconcileStalledRunning(ctx context.Context, task *mongo.Collection) ([]string, []string) {
	failed := []string{}
	nodes := []string{}
	busy := busyTaskIDs(ctx)
	if len(busy) == 0 {
		return failed, nodes
	}
	threshold := stalledAfter()
	now := time.Now()
	seenNode := map[string]bool{}
	for id, nodeName := range busy {
		oid, err := primitive.ObjectIDFromHex(id)
		if err != nil {
			continue
		}
		var row bson.M
		if err := task.FindOne(ctx, bson.M{"_id": oid, "status": 1}).Decode(&row); err != nil {
			continue
		}
		last := lastProgressWrite(ctx, id)
		stalled, elapsed := stallDecision(now, last, threshold)
		if !stalled {
			continue
		}
		reason := fmt.Sprintf("运行中但 %s 没有进度写入（节点 %s 仍在执行该任务，多半是某个模块卡住），已判定失败；请重启该节点释放队列后 retest",
			elapsed.Round(time.Minute).String(), nodeName)
		set := bson.M{
			"status": 4, "failReason": reason, "endTime": ts(now),
			"failCode":   "stalledNoProgress",
			"failParams": bson.M{"since": elapsed.Round(time.Minute).String(), "node": nodeName},
		}
		set = taskstats.Merge(set, taskstats.Freeze(ctx, str(row["name"])))
		if _, err := task.UpdateOne(ctx, bson.M{"_id": oid, "status": 1}, bson.M{"$set": set}); err == nil {
			taskstats.NotifyTerminal(str(row["name"]), set)
			failed = append(failed, id)
			if !seenNode[nodeName] {
				seenNode[nodeName] = true
				nodes = append(nodes, nodeName)
			}
			logger.Warn("watchdog: stalled task " + id + " on " + nodeName + " — " + reason)
		}
	}
	return failed, nodes
}

func queueMaxAge() time.Duration {
	if v := strings.TrimSpace(os.Getenv("TASK_QUEUE_MAX_AGE_H")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Hour
		}
	}
	queueCfg.Lock()
	defer queueCfg.Unlock()
	if !queueCfg.loadedAt.IsZero() && time.Since(queueCfg.loadedAt) < time.Minute {
		return queueCfg.value
	}
	queueCfg.loadedAt = time.Now()
	queueCfg.value = 72 * time.Hour
	if mongodb.DB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var doc struct {
			Value string `bson:"value"`
		}
		if err := mongodb.DB.Collection("config").FindOne(ctx, bson.M{"name": "task.queueMaxAgeH"}).Decode(&doc); err == nil {
			if n, cerr := strconv.Atoi(strings.TrimSpace(doc.Value)); cerr == nil && n > 0 {
				queueCfg.value = time.Duration(n) * time.Hour
			}
		}
	}
	return queueCfg.value
}

// buildExpiredSet 构造排队过期任务的终态写入字段（含 failCode/failParams 以便多语言渲染）。
func buildExpiredSet(maxAge time.Duration, created, reason string, now time.Time) bson.M {
	return bson.M{
		"status":     4,
		"failReason": reason,
		"endTime":    ts(now),
		"failCode":   "queueExpired",
		"failParams": bson.M{
			"after":   maxAge.String(),
			"created": created,
		},
	}
}

// expireStaleQueued 把排队超窗口的任务过期掉，并从节点队列里摘掉对应条目。
func expireStaleQueued(ctx context.Context, task *mongo.Collection) []string {
	out := []string{}
	cutoff := ts(time.Now().Add(-queueMaxAge()))
	cur, err := task.Find(ctx, bson.M{
		"status":    0,
		"creatTime": bson.M{"$lt": cutoff},
	})
	if err != nil {
		return out
	}
	var rows []bson.M
	_ = cur.All(ctx, &rows)
	_ = cur.Close(ctx)
	if len(rows) == 0 {
		return out
	}
	// 队列里每个节点一张 list，把命中的项摘掉（LREM 需要完整元素值）
	var queueKeys []string
	if redis.Client != nil {
		queueKeys, _ = redis.Client.Keys(ctx, "NodeTask:*").Result()
	}
	maxAge := queueMaxAge()
	for _, r := range rows {
		oid, ok := r["_id"].(primitive.ObjectID)
		if !ok {
			continue
		}
		id := oid.Hex()
		for _, qk := range queueKeys {
			items, err := redis.Client.LRange(ctx, qk, 0, -1).Result()
			if err != nil {
				continue
			}
			for _, it := range items {
				if jsonTaskID(it) == id {
					_ = redis.Client.LRem(ctx, qk, 0, it)
				}
			}
		}
		created := str(r["creatTime"])
		reason := fmt.Sprintf("排队超过 %s 仍未开始（创建于 %v），已过期并移出队列；需要的话 retest 即可重新排队",
			maxAge, r["creatTime"])
		// 终态就要冻结产出快照：否则列表「产出」列对这条任务永远是「—」
		expiredSet := buildExpiredSet(maxAge, created, reason, time.Now())
		expiredSet = taskstats.Merge(expiredSet, taskstats.Freeze(ctx, str(r["name"])))
		if res, uerr := task.UpdateOne(ctx, bson.M{"_id": oid, "status": 0}, bson.M{"$set": expiredSet}); uerr == nil && res.ModifiedCount > 0 {
			// 只有真的改到了才通知：条件更新没命中时发通知等于报假警
			taskstats.NotifyTerminal(str(r["name"]), expiredSet)
		}
		logger.Warn("watchdog: 过期排队任务 " + id + " — " + reason)
		out = append(out, id)
	}
	return out
}

// phantomAfter 判定幽灵任务所需的静默时长。
const phantomAfter = 20 * time.Minute

// phantomCandidate 判断运行中任务是否符合「幽灵任务」条件：既不在任何节点执行、也不在队列中，且进度超过 phantomAfter 未更新。
func phantomCandidate(id string, busy map[string]string, queued map[string]bool, lastWrite, now time.Time) (time.Duration, bool) {
	if id == "" || queued[id] {
		return 0, false
	}
	if _, running := busy[id]; running {
		return 0, false
	}
	if lastWrite.IsZero() {
		return 0, false
	}
	elapsed := now.Sub(lastWrite)
	if elapsed < phantomAfter {
		return elapsed, false
	}
	return elapsed, true
}

// reconcilePhantomRunning 找出「status=1 但没有任何执行者」的任务并标记失败。
func reconcilePhantomRunning(ctx context.Context, task *mongo.Collection) []string {
	out := []string{}
	if redis.Client == nil {
		return out
	}
	// 1) 当前正在跑的 taskId 集合（走 nodetasks.Hosts 兼容并发集合 runningTasks 与 CSV currentTask）
	busy := busyTaskIDs(ctx)
	// 2) 队列里的 taskId 集合（队列项是 JSON，字段 id 就是任务 id）
	queuedIDs := map[string]bool{}
	if keys, err := redis.Client.Keys(ctx, "NodeTask:*").Result(); err == nil {
		for _, k := range keys {
			items, err := redis.Client.LRange(ctx, k, 0, -1).Result()
			if err != nil {
				continue
			}
			for _, it := range items {
				if id := jsonTaskID(it); id != "" {
					queuedIDs[id] = true
				}
			}
		}
	}
	// 3) 逐个检查 status=1 的任务
	cur, err := task.Find(ctx, bson.M{"status": 1})
	if err != nil {
		return out
	}
	var rows []bson.M
	_ = cur.All(ctx, &rows)
	_ = cur.Close(ctx)
	now := time.Now()
	for _, r := range rows {
		id := ""
		if oid, ok := r["_id"].(primitive.ObjectID); ok {
			id = oid.Hex()
		}
		if _, running := busy[id]; id == "" || running || queuedIDs[id] {
			continue
		}
		last := lastProgressWrite(ctx, id)
		elapsedDur, isPhantom := phantomCandidate(id, busy, queuedIDs, last, now)
		if !isPhantom {
			continue
		}
		elapsed := elapsedDur.Round(time.Minute).String()
		progress := bsonInt(r["progress"])
		reason := fmt.Sprintf("任务标记为运行中，但没有任何节点在跑、也不在队列里，且 %s 没有进度写入；判定为失败，可 retest 重跑", elapsed)
		if progress >= 100 {
			reason = fmt.Sprintf("逐目标进度已达 %d%%，但没有任何节点在跑、也不在队列里（%s 无进度写入）；各目标已完成、产出已落库，按完成收尾", progress, elapsed)
		}
		phantomSet := terminalSet(progress, reason, "phantomNoProgress", bson.M{"since": elapsed}, now)
		phantomSet = taskstats.Merge(phantomSet, taskstats.Freeze(ctx, str(r["name"])))
		if res, uerr := task.UpdateOne(ctx, bson.M{"_id": r["_id"], "status": 1}, bson.M{"$set": phantomSet}); uerr == nil && res.ModifiedCount > 0 {
			taskstats.NotifyTerminal(str(r["name"]), phantomSet)
		}
		logger.Warn("watchdog: " + id + " " + reason)
		out = append(out, id)
	}
	return out
}

// lastProgressWrite 取该任务所有目标进度 hash 里最新的时间戳（字段值就是 "2006-01-02 15:04:05"）。
func lastProgressWrite(ctx context.Context, taskID string) time.Time {
	keys, err := redis.Client.Keys(ctx, "TaskInfo:progress:"+taskID+":*").Result()
	if err != nil {
		return time.Time{}
	}
	var newest time.Time
	for _, k := range keys {
		vals, err := redis.Client.HVals(ctx, k).Result()
		if err != nil {
			continue
		}
		for _, v := range vals {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", v, time.Local); err == nil && t.After(newest) {
				newest = t
			}
		}
	}
	return newest
}

// jsonTaskID 从队列项 JSON 里取任务 id。
func jsonTaskID(raw string) string {
	var it struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		return ""
	}
	return it.ID
}

// reconcileZombieNodes 找出心跳停更的节点，清掉它的 currentTask 并把对应任务标记失败，
// 让队列继续流动。返回处理过的节点描述（供告警文案使用）。
func reconcileZombieNodes(ctx context.Context, task *mongo.Collection, queued int) []string {
	out := []string{}
	if redis.Client == nil {
		return out
	}
	keys, err := redis.Client.Keys(ctx, "node:*").Result()
	if err != nil {
		return out
	}
	now := time.Now()
	for _, k := range keys {
		if strings.HasSuffix(k, ":currentTask") {
			continue
		}
		// 只认 node:<name> 这种 hash（node:<name>:currentTask 是 string）
		if t, terr := redis.Client.Type(ctx, k).Result(); terr != nil || t != "hash" {
			continue
		}
		name := strings.TrimPrefix(k, "node:")
		upd, herr := redis.Client.HGet(ctx, k, "updateTime").Result()
		if herr != nil || upd == "" {
			continue
		}
		last, perr := time.ParseInLocation("2006-01-02 15:04:05", upd, time.Local)
		if perr != nil || now.Sub(last) < StaleAfter {
			continue
		}
		// 心跳停了这么久，还挂着任务就是僵尸。队列空的时候不必动它：
		// 没有别的活要干，留着 currentTask 让人看见「它当时在跑什么」更有用。
		// 并发任务：一个节点可能同时挂着多个任务 id，逐个数处理，
		// 只处理单值键会漏掉被覆盖的那个（它明明死了却永远「运行中」）。
		ids := nodetasks.IDsOf(ctx, redis.Client, name)
		if len(ids) == 0 {
			continue
		}
		if queued == 0 {
			continue
		}
		// 双重条件：节点心跳停更 + 这个任务本身也没有新的进度写入。
		//
		// 只按节点 updateTime 判断会误杀：updateTime 是服务端在节点来取配置时写的，
		// 节点埋头跑一个长目标（DirScan + nuclei 常常 20~40 分钟）时这个值会滞后，
		// 但任务其实一直在推进（模块开始/结束都会写 TaskInfo:progress）。
		// 所以只要进度还在动，就不算僵尸。
		released := make([]string, 0, len(ids))
		for _, id := range ids {
			if lp := lastProgressWrite(ctx, id); !lp.IsZero() && now.Sub(lp) < StaleAfter {
				continue
			}
			released = append(released, id)
		}
		if len(released) == 0 {
			continue
		}
		for _, id := range released {
			_ = redis.Client.SRem(ctx, nodetasks.SetKey(name), id)
		}
		_ = redis.Client.Del(ctx, nodetasks.LegacyKey(name))
		for _, cur := range released {
			reason := fmt.Sprintf("节点 %s 心跳停在 %s（超过 %s 未更新，远大于正常重启所需的 ~7 分钟），已自动释放队列；该任务判定为失败，可 retest 重跑",
				name, upd, StaleAfter)
			if oid, e := primitive.ObjectIDFromHex(cur); e == nil {
				progress, rawTaskName := taskMeta(ctx, task, oid)
				taskName, freezeName := resolveZombieTaskInfo(rawTaskName, cur)
				zombieSet := terminalSet(progress, reason, "nodeHeartbeatStale", bson.M{
					"node":  name,
					"at":    upd,
					"after": StaleAfter.String(),
				}, now)
				zombieSet = taskstats.Merge(zombieSet, taskstats.Freeze(ctx, freezeName))
				if res, uerr := task.UpdateOne(ctx, bson.M{"_id": oid, "status": 1}, bson.M{"$set": zombieSet}); uerr == nil && res.ModifiedCount > 0 {
					taskstats.NotifyTerminal(taskName, zombieSet)
				}
			}
			logger.Warn("watchdog: " + reason)
			out = append(out, name+"("+cur+")")
		}
	}
	return out
}

// setAlert 以 key 为唯一键 upsert：firing=true 时记录首次触发时间并累计次数，
// firing=false 时标记为已恢复（保留历史，便于回看「什么时候断的」）。
func setAlert(ctx context.Context, coll *mongo.Collection, key string, firing bool, msg string) {
	now := ts(time.Now())
	if firing {
		_, err := coll.UpdateOne(ctx, bson.M{"_id": key}, bson.M{
			"$set":         bson.M{"key": key, "message": msg, "active": true, "lastSeenAt": now},
			"$setOnInsert": bson.M{"firstSeenAt": now},
			"$inc":         bson.M{"count": 1},
		}, options.Update().SetUpsert(true))
		if err == nil {
			logger.Warn("pipeline alert: " + key + " — " + msg)
		}
		return
	}
	_, _ = coll.UpdateOne(ctx, bson.M{"_id": key, "active": true}, bson.M{
		"$set": bson.M{"active": false, "recoveredAt": now},
	})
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

// idleSlotsSustained 连续多少次检查都发现「没跑满」才告警。
//
// 取值 3：节点在任务切换的瞬间本来就会空出一两个槽位，一次采样说明不了什么。
// 真正的卡死会持续数小时（2026-12-02 实测卡了至少 6 小时），3 次足够区分。
const idleSlotsSustained = 3

type slotIdleState struct {
	short  int // 最后一次观察到的缺口（baseline - running）
	streak int // 连续观察次数
}

var (
	idleStreakMu sync.Mutex
	idleStreak   = map[string]*slotIdleState{}
)

// slotIdleAlert 纯判断：这一轮该报什么级别（"" / "info" / "warn"），并维护连续计数。
//
// 分两档（2026-12-02 补）：6 个并发槽位少跑 1 个就等于慢 17%，但任务切换的瞬间本来就会空出一个 ——
// 所以「少 1 个」只在连续 6 次（约 30 分钟）才报 info，「少 2 个以上」连续 3 次（约 15 分钟）就是 warn。
// 阈值的代价是双向的：太松等于没告警（节点从 6 掉到 4 无人发现），太紧会让运维去重启一台正常干活的节点。
func slotIdleAlert(node string, queueLen, running, baseline int, states map[string]*slotIdleState) string {
	if baseline <= 0 || queueLen <= 0 {
		delete(states, node)
		return ""
	}
	short := baseline - running
	if short <= 0 {
		delete(states, node)
		return ""
	}
	st := states[node]
	if st == nil {
		st = &slotIdleState{}
		states[node] = st
	}
	st.short = short
	st.streak++
	switch {
	case short >= 2 && st.streak >= idleSlotsSustained:
		return "warn"
	case short >= 1 && st.streak >= idleSlotsSustained*2:
		return "info"
	}
	return ""
}

// checkIdleSlots 扫一遍节点：心跳新鲜 + 队列有货 + 运行中数量明显低于 maxTaskNum。
func checkIdleSlots(ctx context.Context) []string {
	if redis.Client == nil {
		return nil
	}
	keys, err := redis.Client.Keys(ctx, "node:*").Result()
	if err != nil {
		return nil
	}
	names := map[string]struct{}{}
	for _, k := range keys {
		rest := strings.TrimPrefix(k, "node:")
		if i := strings.Index(rest, ":"); i > 0 {
			rest = rest[:i]
		}
		if rest != "" {
			names[rest] = struct{}{}
		}
	}
	peaks := peakRunningLastHour(ctx)
	idleStreakMu.Lock()
	defer idleStreakMu.Unlock()
	out := make([]string, 0, 2)
	for name := range names {
		values, herr := redis.Client.HGetAll(ctx, "node:"+name).Result()
		if herr != nil || values["updateTime"] == "" {
			continue
		}
		if t, perr := time.ParseInLocation("2006-01-02 15:04:05", values["updateTime"], time.Local); perr != nil || time.Since(t) > 15*time.Minute {
			// 心跳不新鲜的节点由 node_zombie 负责，这里不重复报
			delete(idleStreak, name)
			continue
		}
		// 基线优先用「这台节点自己近一小时的并发峰值」：节点上报的 maxTaskNum 是模块池并发
		// （实测 10），并不是取任务循环数（MAX_TASKS=6），拿它当分母会频繁误报
		// （2026-12-02 部署后立刻报出「并发 6/10」而 6 其实已经是满的）。
		baseline := peaks[name]
		if baseline <= 0 {
			baseline, _ = strconv.Atoi(strings.TrimSpace(values["maxTaskNum"]))
		}
		if baseline <= 0 {
			continue
		}
		queueLen := 0
		if n, lerr := redis.Client.LLen(ctx, "NodeTask:"+name).Result(); lerr == nil {
			queueLen = int(n)
		}
		running := len(nodetasks.IDsOf(ctx, redis.Client, name))
		switch slotIdleAlert(name, queueLen, running, baseline, idleStreak) {
		case "warn":
			out = append(out, fmt.Sprintf("%s 并发 %d/%d（自身近一小时峰值），队列 %d 条",
				name, running, baseline, queueLen))
		case "info":
			// 少 1 个槽位持续 30 分钟：慢 17%，值得知道但不该惊动运维去重启
			out = append(out, fmt.Sprintf("%s 并发 %d/%d 已持续 30 分钟（少 1 个槽位，约慢 1/6）",
				name, running, baseline))
		}
	}
	return out
}

// watchdogInterval 检查周期。
//
// 原来写死 30 分钟：`node_slots_idle` 要连续 3 次才报，等于故障发生 90 分钟后才有人知道，
// 而节点少跑两个槽位每小时就是 6 个任务（2026-12-02 实测卡了 6 小时、少跑约 30 个任务）。
// 一轮检查只有几次 Redis 读 + 几条 countDocuments，5 分钟一次不会成为负担；
// 其余告警都带自己的时间窗口（2h / 6h / 15min），周期变密不会让它们变敏感。
//
// 取值顺序：Mongo config{name:"pipeline.watchdogIntervalMin"} > 环境变量 PIPELINE_WATCHDOG_MIN > 默认 5 分钟。
var intervalCfg struct {
	sync.Mutex
	value    time.Duration
	loadedAt time.Time
}

const defaultWatchdogInterval = 5 * time.Minute

func watchdogInterval() time.Duration {
	intervalCfg.Lock()
	defer intervalCfg.Unlock()
	if !intervalCfg.loadedAt.IsZero() && time.Since(intervalCfg.loadedAt) < 5*time.Minute {
		return intervalCfg.value
	}
	intervalCfg.loadedAt = time.Now()
	intervalCfg.value = defaultWatchdogInterval
	if v := strings.TrimSpace(os.Getenv("PIPELINE_WATCHDOG_MIN")); v != "" {
		intervalCfg.value = parseIntervalMin(v, defaultWatchdogInterval)
	}
	if mongodb.DB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var doc struct {
			Value string `bson:"value"`
		}
		if err := mongodb.DB.Collection("config").FindOne(ctx, bson.M{"name": "pipeline.watchdogIntervalMin"}).Decode(&doc); err == nil {
			intervalCfg.value = parseIntervalMin(doc.Value, intervalCfg.value)
		}
	}
	return intervalCfg.value
}

// parseIntervalMin 解析「分钟」配置。下限 1 分钟：更密只会让 countDocuments 变成噪音，
// 而告警本身都带窗口，缩到秒级没有意义。上限 60 分钟，避免误配成几十小时。
func parseIntervalMin(raw string, def time.Duration) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return def
	}
	if n < 1 {
		n = 1
	}
	if n > 60 {
		n = 60
	}
	return time.Duration(n) * time.Minute
}

// peakRunningLastHour 每个节点最近一小时的并发任务峰值。
//
// 用「自己的峰值」而不是节点上报的上限：`maxTaskNum` 报的是模块池并发（实测 10），
// 取任务循环数（MAX_TASKS=6）根本不在这里。分母错了，告警就会在 6/6 满负荷时也亮着——
// 一个恒亮的告警等于没有告警。峰值来自 node_mem_samples（节点列表读取时惰性采样，4 分钟一条）。
func peakRunningLastHour(ctx context.Context) map[string]int {
	out := map[string]int{}
	if mongodb.DB == nil {
		return out
	}
	cur, err := mongodb.DB.Collection("node_mem_samples").Aggregate(ctx, []bson.M{
		{"$match": bson.M{"at": bson.M{"$gte": time.Now().Add(-time.Hour)}}},
		{"$group": bson.M{"_id": "$node", "peak": bson.M{"$max": "$running"}}},
	})
	if err != nil {
		return out
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var row struct {
			Node string  `bson:"_id"`
			Peak float64 `bson:"peak"`
		}
		if cur.Decode(&row) == nil && row.Node != "" {
			out[row.Node] = int(row.Peak)
		}
	}
	return out
}
