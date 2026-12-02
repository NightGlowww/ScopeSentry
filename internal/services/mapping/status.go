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
	"sort"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/utils/rootdomain"
	"go.mongodb.org/mongo-driver/bson"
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
		FinishedAll int64   `json:"finishedAll"`
		LowYield    int64   `json:"lowYield"`
		LowYieldPct float64 `json:"lowYieldPct"`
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
	scannedSet, _ := rootdomain.Normalize(targets)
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
	st.Quality.FinishedAll = finishedAll
	st.Quality.LowYield = lowYield
	if finishedAll > 0 {
		st.Quality.LowYieldPct = round1(float64(lowYield) * 100 / float64(finishedAll))
	}
	st.Queue.Pending = pending
	st.Queue.Running = running
	st.Samples = never
	if len(st.Samples) > sampleLimit {
		st.Samples = st.Samples[:sampleLimit]
	}
	return &st, nil
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}
