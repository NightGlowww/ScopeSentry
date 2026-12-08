// Package reconcile 让任务状态和现实对齐。
//
// 背景（2026-11-25 实测）：库里 33 个任务标记「运行中」，节点日志显示只有 1 个真的在跑。
// 原因是「运行中」被当成一个可以从别处推断的字段——自动恢复、重排、节点重启都会写它，
// 但没有任何东西在事后把它改回去，于是排队中的、孤儿状态的都顶着「运行中」。
//
// 对账规则（只改 status=1 的记录）：
//  1. 在某个节点 NodeTask 队列里 → 还没开始，回「待开始」(0)；
//  2. 既不在队列、也不是任何节点的 currentTask → 孤儿，回「待开始」(0) 并写明原因；
//  3. 是某个节点声明的运行中任务 → 保持运行中。
//
// 「运行中」由扫描端在 Task begin 时写进 node:<节点名>:runningTasks（集合），
// 任务结束时移除；node:<节点名>:currentTask 退化成逗号分隔的兼容值，老节点仍可工作。
package reconcile

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	redisc "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskstats"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	goredis "github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type queueItem struct {
	ID string `json:"id"`
}

// RunOnce 执行一次对账，返回（排队中回退数, 孤儿回退数, 僵死收尾数）。
func RunOnce(ctx context.Context) (int, int, int, error) {
	if redisc.Client == nil || mongodb.DB == nil {
		return 0, 0, 0, nil
	}
	keys, err := redisc.Client.Keys(ctx, "node:*").Result()
	if err != nil {
		return 0, 0, 0, err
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

	// 只有心跳新鲜的节点才算「能把队列跑掉的节点」。
	// 不区分的话，队列挂在早已离线的节点上，任务就永远停在「待开始」——
	// 既没人领取、也不满足「僵死收尾」的前提（2026-11-28 实测 7 条任务卡在这里）。
	live := liveNodes(ctx, names)

	queued := map[primitive.ObjectID]struct{}{}
	current := map[primitive.ObjectID]struct{}{}
	for name := range names {
		if !live[name] {
			continue
		}
		items, lerr := redisc.Client.LRange(ctx, "NodeTask:"+name, 0, -1).Result()
		if lerr == nil {
			for _, raw := range items {
				var q queueItem
				if json.Unmarshal([]byte(raw), &q) == nil && q.ID != "" {
					if oid, oerr := primitive.ObjectIDFromHex(q.ID); oerr == nil {
						queued[oid] = struct{}{}
					}
				}
			}
		}
		// 并发任务：一个节点可能同时跑多个任务，必须读「运行中集合」而不是单值键，
		// 否则后写的覆盖先写的，另一个任务会被判成孤儿回退成待开始（2026-11-29 定位）。
		for _, cur := range nodetasks.IDsOf(ctx, redisc.Client, name) {
			if oid, oerr := primitive.ObjectIDFromHex(cur); oerr == nil {
				current[oid] = struct{}{}
			}
		}
	}

	col := mongodb.DB.Collection("task")
	// 节点侧不一定会清理 runningTasks：任务结束只写回执、不 SREM，
	// 陈旧 id 会让「运行中」的读数虚高（2026-12-03 实测 API 报 12 个、实际 8 个槽位）。
	// 对账时顺手把「库里已是终态（完成/失败）」的 id 从各节点集合里摘掉，
	// 这样所有依赖 runningTasks 的读路径（列表筛选、统计卡片、控制台、测绘状态）一次修好。
	if len(current) > 0 {
		ids := make([]primitive.ObjectID, 0, len(current))
		for id := range current {
			ids = append(ids, id)
		}
		alive := map[primitive.ObjectID]struct{}{}
		// 只清理「库里已经是终态（完成/失败）」或文档不存在的 id。
		//
		// 2026-12-04 教训：曾把条件收紧成「status=0 且创建超过 10 分钟也清掉」，
		// 结果把**正在跑的任务**从集合里删了（它们的库里状态还是 0，因为进度还没回写），
		// Redis 里 runningTasks 只剩 1 个，而节点自报 Running=8 —— 读路径直接失真。
		// 僵尸任务的根因是「入队被拒却留下文档」，已在 createScan 里用 rejectTask 修掉；
		// 这里不要再动 status=0 的 id。
		cursor, cerr := col.Find(ctx, bson.M{"_id": bson.M{"$in": ids}, "status": bson.M{"$in": []int{0, 1}}}, options.Find().SetProjection(bson.M{"_id": 1}))
		if cerr == nil {
			var rows []struct {
				ID primitive.ObjectID `bson:"_id"`
			}
			if err := cursor.All(ctx, &rows); err == nil {
				for _, r := range rows {
					alive[r.ID] = struct{}{}
				}
			}
			_ = cursor.Close(ctx)
		}
		for _, name := range liveNodeNames(live) {
			for id := range current {
				if _, ok := alive[id]; ok {
					continue
				}
				_ = redisc.Client.SRem(ctx, nodetasks.SetKey(name), id.Hex()).Err()
			}
		}
	}

	demotedQueued, demotedOrphan := 0, 0
	if len(queued) > 0 {
		ids := make([]primitive.ObjectID, 0, len(queued))
		for id := range queued {
			if _, running := current[id]; !running {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			res, uerr := col.UpdateMany(ctx, bson.M{"_id": bson.M{"$in": ids}, "status": 1}, bson.M{"$set": bson.M{
				"status": 0, "failReason": "reconciled: 已排队但未被任何节点领取",
			}})
			if uerr == nil {
				demotedQueued = int(res.ModifiedCount)
			}
		}
	}

	// 反向：节点声明了 currentTask 但状态不是运行中 → 提升为运行中。
	// 这样「运行中」只有一个来源：节点的 currentTask 声明。
	if len(current) > 0 {
		curIDs := make([]primitive.ObjectID, 0, len(current))
		for id := range current {
			curIDs = append(curIDs, id)
		}
		// 只从「待开始」提升。以前这里是 status != 1，于是终态也会被翻回来：
		// 节点删除自己与回报完成之间有个窗口，声明还在、库里已经 status=3，
		// 提升分支把完成的任务改回运行中，下一轮又判成孤儿回退到待开始，
		// 最终停在「待开始 / 进度 100% / 带着 endTime」——重扫一遍还永远不结束
		// （2026-12-02 实测 map-auto-1796183307-4：11:48 建、12:40 跑到 100%、13:19 仍是待开始）。
		// 用户主动停止的任务同样不能被「节点还声称在跑」翻回运行中。
		promoteFilter := bson.M{"_id": bson.M{"$in": curIDs}, "status": 0,
			"stoppedByUser": bson.M{"$ne": true}}
		// 必须在 UpdateMany **之前**读：更新完 status 已是 1，同一个 filter 再查就是空集。
		// （2026-12-03 第一版就写在了更新之后，于是日志成了 `promoted=3 ids=`。）
		pending := matchingIDs(ctx, col, promoteFilter)
		pres, perr := col.UpdateMany(ctx, promoteFilter, bson.M{"$set": bson.M{
			"status": 1, "failReason": "",
		}})
		if perr != nil {
			logger.Error("taskreconcile: promote failed: " + perr.Error())
		} else if pres.ModifiedCount > 0 {
			backfillPromotedStartedAt(ctx, col, pending, time.Now())
			// 提升是「状态与实际不一致」的修复动作，静默会让人以为从没发生过
			// （2026-12-02：节点声明在跑、库里却是待开始的任务，只能靠这条日志发现）。
			//
			// 带上 id：2026-12-03 实测同一批任务被反复提升（promoted=5/6 连续出现），只看数量
			// 分不清「是同一批在来回翻」还是「每分钟都有新任务起来」。
			//
			// 记的是**实际被改到的**那些：一开始记的是 curIDs（候选全集），于是
			// `promoted=1 ids=bb5d,bb5e,bb60,bc48,bb63,bb62` 这种日志会把 6 个都列出来，
			// 看起来像「6 个都被提升了」，其实只动了 1 个 —— 日志比没有更误导。
			logger.Info(fmt.Sprintf("taskreconcile: promoted=%d（节点声明在跑但库里是待开始） ids=%s",
				pres.ModifiedCount, shortIDs(pending, 6)))
		}
	}

	keep := make([]primitive.ObjectID, 0, len(queued)+len(current))
	keepSet := make(map[primitive.ObjectID]struct{}, len(queued)+len(current))
	for id := range queued {
		keep = append(keep, id)
		keepSet[id] = struct{}{}
	}
	for id := range current {
		keep = append(keep, id)
		keepSet[id] = struct{}{}
	}
	// 收尾保护：节点结束一个任务时先把自己从「运行中集合」摘掉，再上报完成，
	// 这中间的窗口里本函数会把它当成孤儿回退成待开始，完成结果就被丢掉了
	// （2026-11-29 实测：reconciled 回退从 7 条涨到 25 条，任务跑完却停在「待开始」，
	//  队列里的载荷还在，于是它被反复重跑、永远不结束）。
	// 判据用真实进度写入：TaskInfo:time:<id> 还在（或刚过期但 Mongo 记录很新）就说明它在动。
	orphanIDs := make([]primitive.ObjectID, 0, 8)
	// 进度 100% 的不算孤儿：活已经干完了，只差「节点把完成回执发回来」这一步。
	// 回退成待开始等于把它重新排进队列重扫一遍，而且再也到不了终态
	// （2026-12-02：map-auto-1796183307-4 就是被这一步按下去的）。
	// 这类任务留给 finalizeStaleTasks 按完成收尾。
	if cursor, ferr := col.Find(ctx, bson.M{"status": 1, "_id": bson.M{"$nin": keep},
		"progress":      bson.M{"$lt": 100},
		"stoppedByUser": bson.M{"$ne": true}}, options.Find().SetProjection(bson.M{"_id": 1})); ferr == nil {
		for cursor.Next(ctx) {
			var row struct {
				ID primitive.ObjectID `bson:"_id"`
			}
			if cursor.Decode(&row) == nil {
				if _, running := current[row.ID]; running {
					continue
				}
				if progressFresh(ctx, row.ID) {
					// 还在写进度：不是孤儿，下一轮再看。
					continue
				}
				orphanIDs = append(orphanIDs, row.ID)
			}
		}
		_ = cursor.Close(ctx)
	}
	// 用户主动停止的任务不回退成「待开始」——回退等于让它重新排队再跑一遍
	res, uerr := col.UpdateMany(ctx, bson.M{"status": 1, "_id": bson.M{"$in": orphanIDs},
		"stoppedByUser": bson.M{"$ne": true}}, bson.M{"$set": bson.M{
		"status": 0, "failReason": "reconciled: 未在任何节点执行，状态回退为待开始",
	}})
	if uerr != nil {
		return demotedQueued, 0, 0, uerr
	}
	demotedOrphan = int(res.ModifiedCount)

	// 清掉进度临时键，但只清「本轮判定为孤儿」的那些 —— 不能清排队的。
	//
	// 历史（2026-11-25）：TaskProgress 看到 TaskInfo:tmp:<id> 存在就把待开始的任务翻成运行中，
	// 于是「33 个运行中、实际 1 个在跑」。当时的修法是「凡在队列里又不在跑，就删进度键」。
	// 但这把真实进度也删了：任务在两个 worker 之间排队时（队列里、暂时不在跑），
	// 每次 reconcile 都把它的 TaskInfo:tmp 抹掉，进度永远停在最后一次算出的数字上，
	// 再也到不了 100%（2026-11-29 实测：两个任务 taskNum=1、tmp 键 exist=0、进度卡在 80/90，
	// 载荷还在队列里 → 被反复 begin→end→begin）。
	//
	// 正确口径：进度键是「干过多少活」的事实记录，只有判定没人会再接着跑（孤儿/终态）时才清。
	for _, id := range orphanIDs {
		cleanupTaskTransientCache(ctx, id.Hex())
	}

	// 终态收敛：没人在跑、不在队列、且有进度但久无写入的任务 —— 先重投，投不动才收尾。
	// 放在回退之后：先让状态与现实对齐，再判断谁彻底没救了。
	anyLive := false
	for _, ok := range live {
		if ok {
			anyLive = true
			break
		}
	}
	resumed, finalized, ferr := finalizeStaleTasks(ctx, keepSet, anyLive)
	if ferr != nil {
		logger.Error("taskreconcile: finalize stale: " + ferr.Error())
	}
	orphanResumed, orphanFinalized, oerr := reconcileOrphanPending(ctx, keepSet, anyLive)
	if oerr != nil {
		logger.Error("taskreconcile: reconcile orphan pending: " + oerr.Error())
	}
	resumed += orphanResumed
	finalized += orphanFinalized

	if demotedQueued+demotedOrphan+resumed+finalized > 0 {
		logger.Info(fmt.Sprintf("taskreconcile: queued->pending=%d orphan->pending=%d stale->resumed=%d stale->failed=%d (queued=%d current=%d live=%v)",
			demotedQueued, demotedOrphan, resumed, finalized, len(queued), len(current), anyLive))
	}
	return demotedQueued, demotedOrphan, finalized + resumed, nil
}

// Start 每 2 分钟对一次账。TASK_RECONCILE=off 关闭。
func Start(ctx context.Context) {
	// 没有重投入口时，僵死任务只会被跳过（既不全收尾也不重投），
	// 界面上表现为「待开始 80%」永远不动 —— 比判死更难发现，所以启动就说一声。
	if ResumeHook == nil {
		logger.Warn("taskreconcile: ResumeHook 未注册（task/common 未加载？），僵死任务只会跳过不重投")
	}
	go func() {
		t := time.NewTicker(2 * time.Minute)
		defer t.Stop()
		for {
			if _, _, _, err := RunOnce(ctx); err != nil {
				logger.Error("taskreconcile: " + err.Error())
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// ---------------------------------------------------------------------------
// 终态收敛（对齐 ARL-Next 1.5.2「终态统计补齐」）
//
// 现象（2026-11-28 线上实测）：多个任务进度卡在 82%~92%、状态却是「待开始」。
// 原因不是进度算错，而是它们**永远到不了终态**：
//   - 节点跑完一轮后不再声明 currentTask，对账把 status=1 回退成 0；
//   - 但「完成」只认「所有目标的所有模块都有 _end」，只要有一个模块的结束信号丢了
//     （节点重启、流水线中断、目标被并入子域后再无进度），进度就永远达不到 100%。
//
// 结果：任务既不算完成也不算失败，一直挂在「待开始」里，统计和列表都失真。
//
// 这里给的是一条**确定性收尾规则**：没有任何节点在跑、也不在队列里、
// 且最后一次进度写入已经超过宽限期 → 按失败收尾，并把「最后进度时间 + 百分比」写进 failReason。
// 不伪造「完成」：数据可能不完整，标成失败并说明原因才是诚实的。
const (
	// staleFinalizeGrace 最后进度写入后多久仍无人执行就收尾。
	// 取 30 分钟：单个模块（目录扫描/漏洞扫描）实测最长跑到 25 分钟，再短会误杀。
	staleFinalizeGrace = 30 * time.Minute
	// progressTimeLayout 节点写进 hash 的时间格式（本地时区）。
	progressTimeLayout = "2006-01-02 15:04:05"
)

// ResumeHook 由 task/common 在 init 里注册：把一个「跑了一部分、但已经没人再跑」的任务
// 重新送回队首。
//
// 为什么不直接 import common：投递语义（队首、跳过新任务配额、磁盘/内存闸）只能有一份实现，
// 而对账包要保持「只读状态 + 少量写」的形状，单测也不该被拉进整个任务服务。
// 未注册时（单测、工具进程）对账一律不重投，只按原规则收尾。
var ResumeHook func(ctx context.Context, id string) error

// maxResumeAttempts 与 services/task/task 的 maxAutoResume 取同一个数：
// 两个入口（僵尸巡检 / 对账收尾）对「重投几次才判死」必须是同一把尺子。
const maxResumeAttempts = 3

const (
	// orphanPendingResumeAfter 零进度待开始孤儿超过 30 分钟才允许尝试重投。
	orphanPendingResumeAfter = 30 * time.Minute
	// orphanPendingFinalizeAfter 零进度待开始孤儿超过 2 小时直接按失败收尾。
	orphanPendingFinalizeAfter = 2 * time.Hour
	// maxOrphanResumePerTick 每轮对账最多重投 10 条零进度孤儿，避免历史积压瞬间打爆 NodeTask 队列。
	maxOrphanResumePerTick = 10
)

// StaleAction 僵死任务的下一步。
type StaleAction int

const (
	// StaleSkip 什么都不做，下一轮再看（没有存活节点 / 没有重投入口）。
	StaleSkip StaleAction = iota
	// StaleResume 重新投回队首继续跑。
	StaleResume
	// StaleFinalize 收尾落终态：进度 100% 记完成，其余记失败。
	StaleFinalize
)

// DecideStaleAction 决定「有进度、但没有任何节点在跑它」的任务该重投还是收尾。
//
// 判据顺序（每条都有线上实测依据）：
//  1. 进度 100% → 直接收尾成完成，绝不重投：活已经干完了，重投等于白扫一遍；
//  2. 已重投满 maxResumeAttempts 次 → 收尾成失败，避免无限循环；
//  3. 没有任何存活节点 → 不动：投出去没人领，只会把这三次机会烧光
//     （2026-11-29 一次性发布打断 18 条任务，就是这个形态）；
//  4. 没注册重投入口 → 不动，宁可晚收尾也不凭空判死。
func DecideStaleAction(progress, autoResumeCount int, liveNodes, hookReady bool) StaleAction {
	if progress >= 100 {
		return StaleFinalize
	}
	if autoResumeCount >= maxResumeAttempts {
		return StaleFinalize
	}
	if !hookReady || !liveNodes {
		return StaleSkip
	}
	return StaleResume
}

// DecideOrphanPendingAction 决定「status=0、progress=0、不在队列也不在运行中」的孤儿任务去向。
//
// 判据顺序：
//  1. 创建不足 30 分钟 → StaleSkip（可能刚入队或在调度窗口内）；
//  2. 创建满 2 小时或已重投满 maxResumeAttempts 次 → StaleFinalize（直接失败收尾，不再重投）；
//  3. 30 分钟 ~ 2 小时、未满重投上限且有存活节点与重投入口 → StaleResume；否则 StaleSkip。
func DecideOrphanPendingAction(age time.Duration, autoResumeCount int, liveNodes, hookReady bool) StaleAction {
	if age < orphanPendingResumeAfter {
		return StaleSkip
	}
	if age >= orphanPendingFinalizeAfter || autoResumeCount >= maxResumeAttempts {
		return StaleFinalize
	}
	if !hookReady || !liveNodes {
		return StaleSkip
	}
	return StaleResume
}

func selectOrphanPendingAction(age time.Duration, autoResumeCount int, liveNodes, hookReady bool, resumedSoFar, resumeCap int) StaleAction {
	action := DecideOrphanPendingAction(age, autoResumeCount, liveNodes, hookReady)
	if action == StaleResume && resumedSoFar >= resumeCap {
		return StaleSkip
	}
	return action
}

// resolveStartedAt 解析 TaskInfo:start:<id> 的时间戳为 progressTimeLayout；为空或解析失败时回退到 now。
func resolveStartedAt(raw string, now time.Time) string {
	s := strings.TrimSpace(raw)
	if s != "" {
		if t, err := time.ParseInLocation(progressTimeLayout, s, time.Local); err == nil {
			return t.Format(progressTimeLayout)
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.In(time.Local).Format(progressTimeLayout)
		}
	}
	return now.Format(progressTimeLayout)
}

// backfillPromotedStartedAt 为刚从 status=0 提升到 status=1 且 startedAt 为空的任务回填 startedAt。
func backfillPromotedStartedAt(ctx context.Context, col *mongo.Collection, ids []primitive.ObjectID, now time.Time) {
	if len(ids) == 0 {
		return
	}
	emptyFilter := bson.M{
		"_id": bson.M{"$in": ids},
		"$or": []bson.M{
			{"startedAt": bson.M{"$exists": false}},
			{"startedAt": ""},
		},
	}
	missing := matchingIDs(ctx, col, emptyFilter)
	for _, id := range missing {
		raw := ""
		if redisc.Client != nil {
			if v, err := redisc.Client.Get(ctx, "TaskInfo:start:"+id.Hex()).Result(); err == nil {
				raw = v
			}
		}
		startedAt := resolveStartedAt(raw, now)
		_, _ = col.UpdateOne(ctx, bson.M{
			"_id": id,
			"$or": []bson.M{
				{"startedAt": bson.M{"$exists": false}},
				{"startedAt": ""},
			},
		}, bson.M{"$set": bson.M{"startedAt": startedAt}})
	}
}

func taskCreatedAt(creatTime string, id primitive.ObjectID) time.Time {
	if ts := strings.TrimSpace(creatTime); ts != "" {
		if t, err := time.ParseInLocation(progressTimeLayout, ts, time.Local); err == nil {
			return t
		}
	}
	return id.Timestamp()
}

func buildOrphanPendingFinalSet(createdAt, now time.Time, autoResumeCount int) bson.M {
	last := createdAt.Format(progressTimeLayout)
	return bson.M{
		"status":     4,
		"endTime":    now.Format(progressTimeLayout),
		"failReason": fmt.Sprintf("超过 %s 无进展，且不在任何节点队列里（最后活动 %s）；已自动重投 %d 次仍未跑起来", orphanPendingFinalizeAfter, last, autoResumeCount),
		"failCode":   "staleNoProgress",
		"failParams": bson.M{
			"after":      orphanPendingFinalizeAfter.String(),
			"last":       last,
			"autoResume": strconv.Itoa(autoResumeCount),
		},
	}
}

func buildReconciledStaleFailFields(progress int, lastEnd time.Time) bson.M {
	return bson.M{
		"failReason": StaleFinalizeReason(progress, lastEnd),
		"failCode":   "reconciledStale",
		"failParams": bson.M{
			"last":     lastEnd.Format(progressTimeLayout),
			"progress": strconv.Itoa(progress),
		},
	}
}

// nodeStaleAfter 节点心跳停更多久算离线。与 watchdog.StaleAfter 取同一个数：
// 扫描器配置更新是 os.Exit(0) 重启，实测从退出到心跳恢复约 7 分钟，
// 阈值小于这个数会把「正在重启的节点」误判成离线。
const nodeStaleAfter = 15 * time.Minute

// liveNodes 判断哪些节点还活着（心跳 updateTime 在阈值内）。
// 读不到心跳/时间解析失败的节点一律按「不活」处理：宁可让任务收尾，
// 也不要让它永远挂在「待开始」里等一个可能再也不会回来的节点。
func liveNodes(ctx context.Context, names map[string]struct{}) map[string]bool {
	out := make(map[string]bool, len(names))
	if redisc.Client == nil {
		return out
	}
	now := time.Now()
	for name := range names {
		values, err := redisc.Client.HGetAll(ctx, "node:"+name).Result()
		if err != nil {
			continue
		}
		ts := strings.TrimSpace(values["updateTime"])
		if ts == "" {
			continue
		}
		parsed, perr := time.ParseInLocation(progressTimeLayout, ts, time.Local)
		if perr != nil {
			continue
		}
		out[name] = now.Sub(parsed) <= nodeStaleAfter
	}
	return out
}

// ShouldFinalizeStale 纯判断：最后一次进度写入距今是否已超过宽限期。
// lastEnd 为零值（没有任何进度信号）时返回 false——没有证据就不动它。
func ShouldFinalizeStale(lastEnd, now time.Time, grace time.Duration) bool {
	if lastEnd.IsZero() {
		return false
	}
	return now.Sub(lastEnd) > grace
}

// StaleFinalizeReason 生成收尾说明：把最后进度时间和百分比都写进去，
// 用户点开任务能直接看出「是跑到 92% 就没信号了」，而不是一句「失败」。
func StaleFinalizeReason(progress int, lastEnd time.Time) string {
	return fmt.Sprintf("reconciled: 节点已不在执行该任务，最后一次进度写入于 %s（进度 %d%%），按失败收尾",
		lastEnd.Format(progressTimeLayout), progress)
}

// StaleCompleteNote 跑到 100% 却没等到节点回报完成时的收尾说明。
//
// 100% 的含义很具体：每个目标都写了各自的 *_end 时间，资产也已经逐目标落库；
// 没发生的只有「节点把完成回执发回来」这一步（节点重启、更新、SREM 与回报之间掉线）。
// 把它记成失败是自相矛盾的记录 —— 列表里会出现「进度 100% / 失败」，
// 于是失败率虚高、用户去重跑已经跑完的任务（2026-11-30 实测 24h 内 9 条）。
func StaleCompleteNote(progress int, lastEnd time.Time) string {
	return fmt.Sprintf("reconciled: 逐目标进度已达 %d%%，节点在回报完成前掉线或重启；各目标已完成、产出已落库，按完成收尾（最后进度写入 %s）",
		progress, lastEnd.Format(progressTimeLayout))
}

// TerminalStatusForProgress 判定僵死任务该收成哪个终态：跑满 100% 算完成，其余算失败。
// 抽成纯函数是为了能被单测直接钉住——这条判定错了，界面上的成功率就是错的。
func TerminalStatusForProgress(progress int) int {
	if progress >= 100 {
		return 3
	}
	return 4
}

// lastProgressEnd 扫一个任务的逐目标进度 hash，取最大的 *_end 时间。
func lastProgressEnd(ctx context.Context, taskID string) time.Time {
	keys, err := redisc.Client.Keys(ctx, "TaskInfo:progress:"+taskID+":*").Result()
	if err != nil {
		return time.Time{}
	}
	var latest time.Time
	for _, key := range keys {
		fields, herr := redisc.Client.HGetAll(ctx, key).Result()
		if herr != nil {
			continue
		}
		for name, ts := range fields {
			if !strings.HasSuffix(name, "_end") || ts == "" {
				continue
			}
			parsed, perr := time.ParseInLocation(progressTimeLayout, ts, time.Local)
			if perr != nil {
				continue
			}
			if parsed.After(latest) {
				latest = parsed
			}
		}
	}
	return latest
}

// finalizeStaleTasks 处理「有进度、但没有任何节点在跑」的任务：先重投，投不动才收尾。
// 返回（重投数, 收尾数）。
// 处理 status=0（待开始）与 status=1（运行中但没人在跑，孤儿回退时被留下的 100% 任务）、
// 有进度、非用户停止、且不在队列/不在执行中的任务。
func finalizeStaleTasks(ctx context.Context, keep map[primitive.ObjectID]struct{}, liveNodes bool) (int, int, error) {
	col := mongodb.DB.Collection("task")
	cur, err := col.Find(ctx, bson.M{
		"status":        bson.M{"$in": []int{0, 1}},
		"progress":      bson.M{"$gt": 0},
		"stoppedByUser": bson.M{"$ne": true},
	}, options.Find().SetProjection(bson.M{"_id": 1, "status": 1, "progress": 1, "name": 1, "autoResumeCount": 1}))
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = cur.Close(ctx) }()

	now := time.Now()
	resumed, finalized := 0, 0
	for cur.Next(ctx) {
		var row struct {
			ID              primitive.ObjectID `bson:"_id"`
			Status          int                `bson:"status"`
			Progress        int                `bson:"progress"`
			Name            string             `bson:"name"`
			AutoResumeCount int                `bson:"autoResumeCount"`
		}
		if derr := cur.Decode(&row); derr != nil {
			continue
		}
		if _, busy := keep[row.ID]; busy {
			continue
		}
		lastEnd := lastProgressEnd(ctx, row.ID.Hex())
		// 进度 100% 自带证据，不必再等「最后一次进度写入」的时间戳：
		// TaskInfo:progress hash 有 TTL，等它过期就再也判不出来，任务会永远停在
		// 「待开始 100%」（2026-12-02 map-auto-1796183307-4 就是这个形态）。
		if row.Progress < 100 && !ShouldFinalizeStale(lastEnd, now, staleFinalizeGrace) {
			continue
		}
		// 先争取「继续跑」，再考虑收尾。
		// 一条跑到 80% 的任务被判失败，代价是重扫一遍；而一次发布（节点重启）
		// 就会制造一批这种任务 —— 2026-11-29 夜里 18 条，全部落在 10%~90%。
		switch DecideStaleAction(row.Progress, row.AutoResumeCount, liveNodes, ResumeHook != nil) {
		case StaleSkip:
			continue
		case StaleResume:
			if rerr := ResumeHook(ctx, row.ID.Hex()); rerr != nil {
				// 投递被挡（没有可用节点 / 磁盘闸 / 内存闸 / 同前缀上限）不代表任务有问题：
				// 保持现状，下一轮对账再试。顺手判死等于把一次临时拥塞记成永久失败。
				logger.Warn(fmt.Sprintf("taskreconcile: resume stale deferred: %s (%v)", row.Name, rerr))
				continue
			}
			logger.Info(fmt.Sprintf("taskreconcile: stale task resumed: %s (%s) progress=%d attempts=%d",
				row.Name, row.ID.Hex(), row.Progress, row.AutoResumeCount+1))
			resumed++
			continue
		}
		// 终态必须带 endTime：列表按它排序、按它做时间窗筛选，留空等于这条记录
		// 永远落在「未知时间」里（2026-11-30 实测一批 status=4 的 endTime 是空的）。
		endAt := lastEnd
		if endAt.IsZero() {
			endAt = now
		}
		// 收尾也是终态：冻结产出快照，列表「产出」列才不会永远显示「—」
		finalSet := bson.M{
			"status":  TerminalStatusForProgress(row.Progress),
			"endTime": endAt.Format(progressTimeLayout),
		}
		unset := bson.M{}
		if finalSet["status"] == 3 {
			finalSet["reconcileNote"] = StaleCompleteNote(row.Progress, lastEnd)
			// 完成的任务不该留着失败痕迹：历史数据里可能已有 failReason/failCode
			unset["failReason"] = ""
			unset["failCode"] = ""
			unset["failParams"] = ""
		} else {
			for k, v := range buildReconciledStaleFailFields(row.Progress, lastEnd) {
				finalSet[k] = v
			}
		}
		finalSet = taskstats.Merge(finalSet, taskstats.Freeze(ctx, row.Name))
		update := bson.M{"$set": finalSet}
		if len(unset) > 0 {
			update["$unset"] = unset
		}
		// 条件更新带上读到的状态：这一轮里状态可能已经被节点/用户改掉，不能盲写。
		res, uerr := col.UpdateOne(ctx, bson.M{"_id": row.ID, "status": row.Status}, update)
		if uerr != nil {
			logger.Error("taskreconcile: finalize stale failed: " + uerr.Error())
			continue
		}
		if res.ModifiedCount > 0 {
			// 真的改到了才通知（条件更新没命中时发通知等于报假警）
			taskstats.NotifyTerminal(row.Name, finalSet)
			cleanupTaskTransientCache(ctx, row.ID.Hex())
			finalized++
		}
	}
	return resumed, finalized, cur.Err()
}

// reconcileOrphanPending 处理「status=0、progress=0、非用户停止、既不在队列也不在运行中」的孤儿任务：
// 30m~2h 内在单轮上限（maxOrphanResumePerTick）内尝试重投；超过 2h 或重投次数用尽直接按失败收尾。
func reconcileOrphanPending(ctx context.Context, keep map[primitive.ObjectID]struct{}, liveNodes bool) (int, int, error) {
	col := mongodb.DB.Collection("task")
	cur, err := col.Find(ctx, bson.M{
		"status":        0,
		"progress":      0,
		"stoppedByUser": bson.M{"$ne": true},
	}, options.Find().SetProjection(bson.M{
		"_id": 1, "name": 1, "creatTime": 1, "autoResumeCount": 1,
	}))
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = cur.Close(ctx) }()

	now := time.Now()
	resumed, finalized := 0, 0
	for cur.Next(ctx) {
		var row struct {
			ID              primitive.ObjectID `bson:"_id"`
			Name            string             `bson:"name"`
			CreatTime       string             `bson:"creatTime"`
			AutoResumeCount int                `bson:"autoResumeCount"`
		}
		if derr := cur.Decode(&row); derr != nil {
			continue
		}
		if _, busy := keep[row.ID]; busy {
			continue
		}
		if progressFresh(ctx, row.ID) {
			continue
		}
		createdAt := taskCreatedAt(row.CreatTime, row.ID)
		age := now.Sub(createdAt)
		switch selectOrphanPendingAction(age, row.AutoResumeCount, liveNodes, ResumeHook != nil, resumed, maxOrphanResumePerTick) {
		case StaleSkip:
			continue
		case StaleResume:
			if rerr := ResumeHook(ctx, row.ID.Hex()); rerr != nil {
				logger.Warn(fmt.Sprintf("taskreconcile: resume orphan pending deferred: %s (%v)", row.Name, rerr))
				continue
			}
			logger.Info(fmt.Sprintf("taskreconcile: orphan pending resumed: %s (%s) age=%s attempts=%d",
				row.Name, row.ID.Hex(), age.Round(time.Second), row.AutoResumeCount+1))
			resumed++
			continue
		case StaleFinalize:
			finalSet := buildOrphanPendingFinalSet(createdAt, now, row.AutoResumeCount)
			finalSet = taskstats.Merge(finalSet, taskstats.Freeze(ctx, row.Name))
			res, uerr := col.UpdateOne(ctx, bson.M{
				"_id":           row.ID,
				"status":        0,
				"progress":      0,
				"stoppedByUser": bson.M{"$ne": true},
			}, bson.M{"$set": finalSet})
			if uerr != nil {
				logger.Error("taskreconcile: finalize orphan pending failed: " + uerr.Error())
				continue
			}
			if res.ModifiedCount > 0 {
				taskstats.NotifyTerminal(row.Name, finalSet)
				cleanupTaskTransientCache(ctx, row.ID.Hex())
				finalized++
			}
		}
	}
	return resumed, finalized, cur.Err()
}

// progressFresh 判断这个任务最近是否还在写进度（收尾窗口内不能回退）。
//
// 依据是节点每完成一个目标就会刷新 TaskInfo:time:<id>，键有 TTL；
// 键还在 = 最近几分钟写过。宁可多等一轮，也不要把正在收尾的任务回退掉
// （2026-11-29：节点先 SREM 运行中集合再上报完成，这个窗口里回退会把完成结果丢掉）。
func progressFresh(ctx context.Context, id primitive.ObjectID) bool {
	if redisc.Client == nil {
		return false
	}
	n, err := redisc.Client.Exists(ctx, "TaskInfo:time:"+id.Hex()).Result()
	return err == nil && n > 0
}

type transientCacheDeleter interface {
	Del(ctx context.Context, keys ...string) *goredis.IntCmd
}

// taskTransientCacheKeys 返回节点 TaskEnd 写入的无 TTL 临时进度键。
// TaskInfo:progress:* 自带 7 天 TTL 且供进度弹窗兜底读取，不在这里删除。
func taskTransientCacheKeys(taskID string) []string {
	if taskID == "" {
		return nil
	}
	return []string{
		"TaskInfo:tmp:" + taskID,
		"TaskInfo:time:" + taskID,
	}
}

func cleanupTaskTransientCacheWith(ctx context.Context, client transientCacheDeleter, taskID string) error {
	if client == nil {
		return nil
	}
	if rc, ok := client.(*goredis.Client); ok && rc == nil {
		return nil
	}
	keys := taskTransientCacheKeys(taskID)
	if len(keys) == 0 {
		return nil
	}
	return client.Del(ctx, keys...).Err()
}

// cleanupTaskTransientCache 在任务进入终态（或判定为孤儿回退）后清理无 TTL 的临时进度键，
// 防止 TaskInfo:tmp:<id> 与 TaskInfo:time:<id> 在 Redis 中永久泄漏。
func cleanupTaskTransientCache(ctx context.Context, taskID string) {
	if redisc.Client == nil {
		return
	}
	if err := cleanupTaskTransientCacheWith(ctx, redisc.Client, taskID); err != nil {
		logger.Warn(fmt.Sprintf("taskreconcile: cleanup transient cache for %s: %v", taskID, err))
	}
}

// shortIDs 把 ObjectID 列表压成「后 4 位、逗号分隔」，用于日志里认任务。
// 全量 hex 太长，一条日志挤满一行反而看不出几条。
func shortIDs(ids []primitive.ObjectID, limit int) string {
	if len(ids) == 0 {
		return ""
	}
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		h := id.Hex()
		if len(h) > 4 {
			h = h[len(h)-4:]
		}
		parts = append(parts, h)
	}
	return strings.Join(parts, ",")
}

// matchingIDs 在更新**之前**把命中的 id 读出来，用于日志精确说明「改到了哪几个」。
// 候选集最多几个元素（节点并发槽位），一次 projection 查询的代价可以忽略；
// 换来的是日志不再把「候选」当成「已改」。
func matchingIDs(ctx context.Context, col *mongo.Collection, filter bson.M) []primitive.ObjectID {
	cur, err := col.Find(ctx, filter, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		return nil
	}
	defer cur.Close(ctx)
	var rows []struct {
		ID primitive.ObjectID `bson:"_id"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil
	}
	out := make([]primitive.ObjectID, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

// liveNodeNames 把 live 集合里的节点名摊平成切片（稳定顺序，便于日志）。
func liveNodeNames(live map[string]bool) []string {
	out := make([]string, 0, len(live))
	for name, ok := range live {
		if ok {
			out = append(out, name)
		}
	}
	return out
}
