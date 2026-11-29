package subdomain

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	repo "github.com/Autumn-27/ScopeSentry/internal/repositories/assets/subdomain"
	"github.com/Autumn-27/ScopeSentry/internal/utils/wildcard"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.uber.org/zap"
)

// WildcardTag 泛解析伪资产的标签。用现有 tags 字段，不动 schema，界面已有按标签筛选。
const WildcardTag = "wildcard"

// sweepFlagCollection / sweepFlagID 一次性回填的幂等标记。
const (
	sweepFlagCollection = "meta"
	sweepFlagID         = "wildcardSweep3" // v3：v2 因 tags 为 null 打标全失败，改用管道更新
)

// WildcardReport 一轮泛解析扫描的结果（写日志 + 便于以后接 API）。
type WildcardReport struct {
	RootsProbed   int      `json:"rootsProbed"`   // 探测了多少个根域
	WildcardRoots int      `json:"wildcardRoots"` // 命中泛解析的根域数
	TaggedHosts   int64    `json:"taggedHosts"`   // DNS 精确匹配打上的条数（CDN 泛解析通常为 0）
	Clusters      int      `json:"clusters"`      // 命中的「根域 + 同一地址集」簇数
	ClusterHosts  int64    `json:"clusterHosts"`  // 按簇打上的条数（实际起作用的那一路）
	TotalTagged   int64    `json:"totalTagged"`   // 全库带 wildcard 标签的总条数
	MinCount      int64    `json:"minCount"`
	RootLimit     int64    `json:"rootLimit"`
	DurationMS    int64    `json:"durationMs"`
	Samples       []string `json:"samples"` // 命中的根域样本（最多 10 个，便于人工复核）
}

// WildcardService 泛解析治理。
type WildcardService interface {
	Sweep(ctx context.Context, minCount, rootLimit int64, concurrency int) (WildcardReport, error)
	SweepDone(ctx context.Context) (bool, error)
	MarkSweepDone(ctx context.Context) error
}

type wildcardService struct {
	repo   repo.Repository
	lookup wildcard.LookupFunc
}

// NewWildcardService 默认用系统解析器。
func NewWildcardService() WildcardService {
	return &wildcardService{repo: repo.NewRepository(), lookup: dnsLookup}
}

// NewWildcardServiceWithLookup 注入解析器（测试用）。
func NewWildcardServiceWithLookup(lookup wildcard.LookupFunc) WildcardService {
	return &wildcardService{repo: repo.NewRepository(), lookup: lookup}
}

// dnsLookup 用系统解析器查 A/AAAA。
//
// 注意不能在服务端用固定标签探测：固定名字可能命中真实记录，也会被 CDN 缓存。
// 随机标签由 wildcard.Detect 负责生成。
func dnsLookup(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

// Sweep 按条数取头部根域，逐个探测泛解析，命中的给子域打 tag。
//
// 为什么要按条数取头部：泛解析一次两个 DNS 查询，全库几十万个根域查不完；
// 而污染最严重的正是条数最多的那些（实测前 7 个根域占 96%）。
func (s *wildcardService) Sweep(ctx context.Context, minCount, rootLimit int64, concurrency int) (WildcardReport, error) {
	started := time.Now()
	rep := WildcardReport{MinCount: minCount, RootLimit: rootLimit, Samples: make([]string, 0, 10)}
	// 打标条数只信「前后差」：UpdateMany 的 MatchedCount 按簇累加会把同一条主机重复计，
	// 2026-11-29 首跑就报出 1,067,309 这种大于全表条数的数字。
	tagBefore, _ := s.repo.CountTag(ctx, WildcardTag)
	roots, err := s.repo.DistinctRootDomains(ctx, minCount, rootLimit)
	if err != nil {
		return rep, err
	}
	if concurrency <= 0 {
		concurrency = 4
	}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		sem    = make(chan struct{}, concurrency)
		tagSum int64
	)
	for _, stat := range roots {
		stat := stat
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			// 单个根域最多等 4 秒：DNS 卡住不能把整轮拖死
			probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			res := wildcard.Detect(probeCtx, stat.Root, s.lookup)
			mu.Lock()
			rep.RootsProbed++
			if res.Wildcard {
				rep.WildcardRoots++
				if len(rep.Samples) < 10 {
					rep.Samples = append(rep.Samples, fmt.Sprintf("%s(%d hosts) -> %v", stat.Root, stat.Count, res.IPs))
				}
			}
			mu.Unlock()
			if !res.Wildcard {
				return
			}
			marked, merr := s.repo.MarkWildcardTag(ctx, stat.Root, res.IPs, WildcardTag)
			if merr != nil {
				logger.Warn("wildcard: mark tag failed", zap.String("root", stat.Root), zap.Error(merr))
				return
			}
			mu.Lock()
			tagSum += marked
			mu.Unlock()
		}()
	}
	wg.Wait()
	rep.TaggedHosts = tagSum

	// 第二路：按「根域 + 完全相同的地址集」的簇打标。
	//
	// CDN 的泛解析地址池每次查询都不同，DNS 落点精确匹配一条也命中不了（2026-11-29 实测：
	// 9 个根域确认泛解析，taggedHosts 却是 0）。数据内部的簇才是稳定信号：同一个根域下
	// 200 个以上主机解析到同一组地址，只能是泛解析泛洪。
	clusters, cerr := s.repo.TopIPSets(ctx, 200, 200)
	if cerr != nil {
		logger.Warn("wildcard: list ip-set clusters failed", zap.Error(cerr))
	} else {
		for _, cl := range clusters {
			marked, merr := s.repo.MarkIPSet(ctx, cl, WildcardTag)
			if merr != nil {
				logger.Warn("wildcard: mark cluster failed", zap.String("root", cl.Root), zap.Error(merr))
				continue
			}
			rep.Clusters++
			rep.ClusterHosts += marked
		}
	}
	if total, cerr := s.repo.CountTag(ctx, WildcardTag); cerr == nil {
		rep.TotalTagged = total
		if total > tagBefore {
			rep.ClusterHosts = total - tagBefore // 本轮净新增（含 DNS 与簇两路）
		}
	}
	rep.DurationMS = time.Since(started).Milliseconds()
	return rep, nil
}

// SweepDone 一次性回填是否已经跑过（幂等标记，避免每次重启都去查 DNS）。
func (s *wildcardService) SweepDone(ctx context.Context) (bool, error) {
	if mongodb.DB == nil {
		return true, nil // 降级启动时当成已跑，不折腾
	}
	n, err := mongodb.DB.Collection(sweepFlagCollection).CountDocuments(ctx, bson.M{"_id": sweepFlagID})
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// MarkSweepDone 写幂等标记。
func (s *wildcardService) MarkSweepDone(ctx context.Context) error {
	if mongodb.DB == nil {
		return nil
	}
	_, err := mongodb.DB.Collection(sweepFlagCollection).UpdateOne(ctx,
		bson.M{"_id": sweepFlagID},
		bson.M{"$set": bson.M{"finishedAt": time.Now().Format("2006-01-02 15:04:05")}},
		options.Update().SetUpsert(true))
	return err
}
