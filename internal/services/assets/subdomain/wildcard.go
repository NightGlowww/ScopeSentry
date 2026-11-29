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
	sweepFlagID         = "wildcardSweep"
)

// WildcardReport 一轮泛解析扫描的结果（写日志 + 便于以后接 API）。
type WildcardReport struct {
	RootsProbed   int      `json:"rootsProbed"`   // 探测了多少个根域
	WildcardRoots int      `json:"wildcardRoots"` // 命中泛解析的根域数
	TaggedHosts   int64    `json:"taggedHosts"`   // 本轮打上标签的子域条数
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
	if total, cerr := s.repo.CountTag(ctx, WildcardTag); cerr == nil {
		rep.TotalTagged = total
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
