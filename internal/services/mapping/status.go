package mapping

// 测绘容量（2026-12-02）：一次算清「还有多少没扫、跑得多快、多久扫完、多少白跑」。
//
// 口径只在这里定义一次：MCP 的 get_mapping_status、REST /api/system/mapping-status、
// 以及前端的测绘进度卡片全都走它。
//
// 归并用 internal/utils/rootdomain（PSL）：库里的 rootDomain 混着 qaa.priceline.com
// 这种三段主机名和 00.azurewebsites.net 这类托管子域，直接 distinct 能把房源算高 7.7 倍。

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	redisc "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	"github.com/Autumn-27/ScopeSentry/internal/utils/rootdomain"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Status 测绘容量快照。
type Status struct {
	Roots struct {
		InLibrary    int `json:"inLibrary"`
		Registrable  int `json:"registrable"`
		Scanned      int `json:"scanned"`
		NeverScanned int `json:"neverScanned"`
		Dirty        int `json:"dirty"`
	} `json:"roots"`
	Rate struct {
		Finished24h  int64   `json:"finished24h"`
		TasksPerHour float64 `json:"tasksPerHour"`
		EtaDays      float64 `json:"etaDays"`
	} `json:"rate"`
	Quality struct {
		// WindowHours 说明 lowYieldPct 的统计窗口。
		//
		// 2026-12-03：把「低产率」算成历史全量（1674 个任务）得到 43.1%，
		// 而按策略生效时间切窗（18:05 之后）是 0% —— 全量口径被旧策略的任务压着，
		// 指标要能反映当前策略，所以 headline 的 lowYieldPct 改成窗口口径，历史全量另给字段。
		//
		// 注意：窗口本身也会跨过策略变更点（24 小时窗口在变更后 24 小时内都掺着旧任务），
		// 所以它只回答「最近怎么样」，判断策略好坏要另外按生效时间切窗。
		// 字段名带 Window 而不是 24h：窗口是 6 小时，叫 24h 是在说谎（同一天里已经因为
		// 「名字和值不符」踩过两次：-et 的单位、maxTaskNum 的含义）。
		WindowHours    int     `json:"windowHours"`
		FinishedWindow int64   `json:"finishedWindow"`
		LowYieldWindow int64   `json:"lowYieldWindow"`
		LowYieldPct    float64 `json:"lowYieldPct"`
		FinishedAll    int64   `json:"finishedAll"`
		LowYieldAll    int64   `json:"lowYieldAll"`
	} `json:"quality"`
	Queue struct {
		Pending int64 `json:"pending"`
		Running int64 `json:"running"`
	} `json:"queue"`
	Samples []string `json:"samples"`
}

// StatusOf 计算容量快照。sampleLimit <= 0 时默认 5、上限 20。
func StatusOf(ctx context.Context, sampleLimit int) (*Status, error) {
	if sampleLimit <= 0 {
		sampleLimit = 5
	}
	if sampleLimit > 20 {
		sampleLimit = 20
	}
	if mongodb.DB == nil {
		return nil, errors.New("mongodb is not initialized")
	}
	sub := mongodb.DB.Collection("subdomain")
	task := mongodb.DB.Collection("task")

	rawRoots, err := sub.Distinct(ctx, "rootDomain", bson.M{"rootDomain": bson.M{"$nin": []interface{}{nil, ""}}})
	if err != nil {
		return nil, err
	}
	targets, err := task.Distinct(ctx, "target", bson.M{"target": bson.M{"$nin": []interface{}{nil, ""}}})
	if err != nil {
		return nil, err
	}

	normalized, dirty := rootdomain.Normalize(rawRoots)
	scannedSet := rootdomain.NormalizeTargets(targets)
	never := make([]string, 0, len(normalized))
	for r := range normalized {
		if _, ok := scannedSet[r]; !ok {
			never = append(never, r)
		}
	}
	sort.Strings(never)

	// 质量窗口：6 小时。24 小时会把策略变更前的任务算进来（2026-12-03 实测
	// 24 小时窗口 75.4%，而策略生效后那两小时是 0%），越短越贴近「现在」。
	const qualityWindowHours = 6
	// 两个窗口是**两个变量**，不要复用一个 cutoff。
	// 2026-12-03 我把质量窗口从 24 小时改成 6 小时时复用了同一个 cutoff，
	// 结果 rate.finished24h 跟着变成 6 小时口径（452 → 101），
	// 于是 tasksPerHour 从 18.8 掉到 4.2、etaDays 从 4.4 涨到 19.4 —— 数字全错。
	cutoffWindow := time.Now().Add(-qualityWindowHours * time.Hour).Format("2006-01-02 15:04:05")
	cutoff24h := time.Now().Add(-24 * time.Hour).Format("2006-01-02 15:04:05")
	finished24h, _ := task.CountDocuments(ctx, bson.M{"status": 3, "endTime": bson.M{"$gte": cutoff24h}})
	// 质量窗口的完成数必须自己算一次，不能借 finished24h —— 否则 lowYieldPct 的分子是 6 小时、
	// 分母是 24 小时，算出来 2.2%（实测），看起来好得离谱。2026-12-03 踩过。
	finishedWindow, _ := task.CountDocuments(ctx, bson.M{"status": 3, "endTime": bson.M{"$gte": cutoffWindow}})
	finishedAll, _ := task.CountDocuments(ctx, bson.M{"status": 3})
	lowYieldFilter := bson.M{"status": 3,
		"stats.asset": bson.M{"$lte": 0}, "stats.subdomain": bson.M{"$lte": 2}}
	lowYield, _ := task.CountDocuments(ctx, lowYieldFilter)
	lowYieldFilter["endTime"] = bson.M{"$gte": cutoffWindow}
	lowYield24h, _ := task.CountDocuments(ctx, lowYieldFilter)
	pending, _ := task.CountDocuments(ctx, bson.M{"status": 0})
	// 运行中以节点声明为唯一来源，并在 Mongo 侧排除 stoppedByUser=true（与 ConsoleInfo / GetDashboardStats 同一口径）。
	// 集合为空时退回库统计（status=1 且 stoppedByUser!=true）。
	var ids []string
	if redisc.Client != nil {
		ids = nodetasks.AllRunningIDs(ctx, redisc.Client)
	}
	running, _ := task.CountDocuments(ctx, buildRunningCountFilter(ids))

	var st Status
	st.Roots.InLibrary = len(rawRoots)
	st.Roots.Registrable = len(normalized)
	st.Roots.Scanned = len(scannedSet)
	st.Roots.NeverScanned = len(never)
	st.Roots.Dirty = dirty
	st.Rate.Finished24h = finished24h
	rate := float64(finished24h) / 24.0
	st.Rate.TasksPerHour = round1(rate)
	if rate > 0 {
		st.Rate.EtaDays = round1(float64(len(never)) / rate / 24.0)
	}
	st.Quality.WindowHours = qualityWindowHours
	st.Quality.FinishedWindow = finishedWindow
	st.Quality.LowYieldWindow = lowYield24h
	st.Quality.FinishedAll = finishedAll
	st.Quality.LowYieldAll = lowYield
	if finishedWindow > 0 {
		st.Quality.LowYieldPct = round1(float64(lowYield24h) * 100 / float64(finishedWindow))
	}
	st.Queue.Pending = pending
	st.Queue.Running = running
	st.Samples = never
	if len(st.Samples) > sampleLimit {
		st.Samples = st.Samples[:sampleLimit]
	}
	return &st, nil
}

func parseObjectIDs(ids []string) []primitive.ObjectID {
	seen := make(map[string]struct{}, len(ids))
	oids := make([]primitive.ObjectID, 0, len(ids))
	for _, hex := range ids {
		if _, dup := seen[hex]; dup {
			continue
		}
		if oid, err := primitive.ObjectIDFromHex(hex); err == nil {
			seen[hex] = struct{}{}
			oids = append(oids, oid)
		}
	}
	return oids
}

func buildRunningCountFilter(ids []string) bson.M {
	if oids := parseObjectIDs(ids); len(oids) > 0 {
		return bson.M{
			"_id":           bson.M{"$in": oids},
			"stoppedByUser": bson.M{"$ne": true},
		}
	}
	return bson.M{
		"status":        constants.TaskStatusRunning,
		"stoppedByUser": bson.M{"$ne": true},
	}
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}
