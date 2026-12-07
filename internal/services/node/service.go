// Package node -----------------------------
// @file      : service.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/4/30 15:01
// -------------------------------------------
package node

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/config"
	"github.com/Autumn-27/ScopeSentry/internal/logger"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/node"
	taskrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	"github.com/Autumn-27/ScopeSentry/internal/services/watchdog"
	"github.com/Autumn-27/ScopeSentry/internal/utils/eta"
	"go.uber.org/zap"
)

type Service interface {
	GetNodeData(ctx context.Context, online bool) ([]models.NodeData, error)
	RefreshConfig(ctx context.Context, msg models.Message) error
	DeleteNodes(ctx context.Context, names []string) error
	GetNodeLogs(ctx context.Context, name string) (string, error)
	GetNodePlugin(ctx context.Context, nodeName string) ([]models.NodePluginInfo, error)
	RestartNode(ctx context.Context, nodeName string) error
	// ClearNodeQueue 清空节点待领取队列，返回清掉的条数
	ClearNodeQueue(ctx context.Context, nodeName string) (int64, error)
	// MoveQueuedTasks 把待开始任务从积压节点迁到空闲节点
	MoveQueuedTasks(ctx context.Context, from, to string, limit int) (int, error)
	// EnsureMemSample 惰性写入内存采样
	EnsureMemSample(ctx context.Context, name string, mem, running float64)
	// MemPeaks 最近一小时每个节点的峰值/均值
	MemPeaks(ctx context.Context) map[string][2]float64
	// MemHighMinutes 每个节点连续高压（≥90%）的分钟数
	MemHighMinutes(ctx context.Context) map[string]int
}

// ClearNodeQueue 清空节点待领取队列。
// 场景：任务洪泛把队列堆满，真实任务永远排不上；此前只能登服务器 redis-cli 手工 DEL。
func (s *service) ClearNodeQueue(ctx context.Context, nodeName string) (int64, error) {
	if nodeName == "" {
		return 0, fmt.Errorf("node name is required")
	}
	return s.nodeRepo.ClearNodeQueue(ctx, nodeName)
}

type service struct {
	nodeRepo node.Repository
	taskRepo taskrepo.Repository

	// 单任务耗时样本只用于估算排队时长，没必要每次轮询（15s）都查一次库
	avgMu   sync.Mutex
	avgAt   time.Time
	avgSeen durationSamples
}

// durationSamples 已完成任务的耗时样本，按「下发时是否带重模块」分堆。
// 混在一起算中位会把「6 条纯资产测绘任务」估成两天（2026-11-29 线上）。
type durationSamples struct {
	heavy   []float64
	light   []float64
	unknown []float64
}

// all 全量样本，只用于「轻重都还没标记」时的兜底中位。
func (d durationSamples) all() []float64 {
	out := make([]float64, 0, len(d.heavy)+len(d.light)+len(d.unknown))
	out = append(out, d.heavy...)
	out = append(out, d.light...)
	out = append(out, d.unknown...)
	return out
}

func NewService() Service {
	return &service{
		nodeRepo: node.NewRepository(),
		taskRepo: taskrepo.NewRepository(),
	}
}

// queueDurationSamples 已完成任务的耗时样本（重/轻/未知三堆）。5 分钟缓存。
//
// 边界按线上真实分布定：prod 的已完成任务从 1 分钟（注册即完成）到 21 小时（完整狩猎）都有。
// 更窄的过滤会把「最近 10 条恰好都是长任务」全丢掉 → 样本 0 → ETA 永远未知。
func (s *service) queueDurationSamples() durationSamples {
	s.avgMu.Lock()
	defer s.avgMu.Unlock()
	if !s.avgAt.IsZero() && time.Since(s.avgAt) < 5*time.Minute {
		return s.avgSeen
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	heavy, light, unknown := s.taskRepo.RecentTaskDurationSamples(ctx, 20)
	s.avgSeen = durationSamples{heavy: heavy, light: light, unknown: unknown}
	s.avgAt = time.Now()
	return s.avgSeen
}

// GetNodeData 获取所有节点数据。
//
// 存活判定见 ClassifyLiveness：容忍节点与服务器之间的时区/时钟差异，
// 解析失败时保留节点而不是把它从列表里抹掉（#254）。
func (s *service) GetNodeData(ctx context.Context, online bool) ([]models.NodeData, error) {
	nodes, err := s.nodeRepo.GetAllNodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get node keys: %w", err)
	}

	loc, err := time.LoadLocation(config.GlobalConfig.System.Timezone)
	if err != nil {
		logger.Warn("Failed to load timezone, fall back to UTC",
			zap.String("timezone", config.GlobalConfig.System.Timezone), zap.Error(err))
		loc = time.UTC
	}
	now := time.Now().In(loc)
	timeout := NodeTimeout()

	result := make([]models.NodeData, 0, len(nodes))
	// 上下线通知：和存活判定共用同一次计算，避免出现「列表说离线、通知说在线」两套口径
	aliveNow := make(map[string]bool, len(nodes))
	aliveDetail := make(map[string]string, len(nodes))
	for _, nodeData := range nodes {
		lv := ClassifyLiveness(nodeData.State, nodeData.UpdateTime, now, loc, timeout)
		aliveNow[nodeData.Name] = lv.Alive
		if !lv.Alive && strings.TrimSpace(nodeData.UpdateTime) != "" {
			aliveDetail[nodeData.Name] = fmt.Sprintf("最后心跳 %s（超过 %s 未更新）",
				nodeData.UpdateTime, lv.TimeDiff.Round(time.Minute).String())
		}
		switch {
		case lv.ParseFailed:
			logger.Warn("Node heartbeat timestamp unparsable, keeping node",
				zap.String("node", nodeData.Name), zap.String("time", nodeData.UpdateTime))
		case lv.ClockSkew:
			logger.Debug("Node clock is ahead of server",
				zap.String("node", nodeData.Name), zap.Duration("skew", -lv.TimeDiff))
		case lv.UsedUTC:
			logger.Debug("Node heartbeat matched UTC interpretation",
				zap.String("node", nodeData.Name))
		}

		if nodeData.State == "1" && !lv.Alive {
			// 心跳刚过期（<2 倍超时）不判定离线：服务端忙一下、节点 GC 抖一下都会让
			// 单次心跳晚几秒，直接把 state 改成 3 会来回闪（2026-11-20 实测：节点容器
			// 健康、任务在跑，列表却短暂显示「离线」）。这段时间只标 stale。
			if lv.TimeDiff > 2*timeout {
				go s.updateNodeState(context.Background(), nodeData.Name)
				nodeData.State = "3"
			} else {
				nodeData.Stale = true
			}
		}

		if online && nodeData.State != "1" {
			continue
		}
		// 先拉一次运行态列表：既用于折算并发槽位下的队列 ETA，也用于填充下方 CurrentTasks。
		rts := s.nodeRepo.NodeRuntimes(ctx, nodeData.Name)
		// 队列长度：让界面能看出这个节点积压了多少任务
		if q, qerr := s.nodeRepo.NodeQueueLen(ctx, nodeData.Name); qerr == nil {
			nodeData.QueueLen = q
			// 队列构成（含几条 nuclei）：逐条读队列不便宜，30 秒缓存一次
			entries := queueEntriesFor(s.queueSnapshotCached(ctx), nodeData.Name)
			for _, e := range entries {
				if e.Nuclei {
					nodeData.QueueNuclei++
				}
				if e.Nuclei || e.DirScan {
					nodeData.QueueHeavy++
				}
			}
			// 排队多久：按每条任务自己的重量累加 —— 要跑 nuclei 的一条十几小时，
			// 纯资产测绘几分钟，用同一个中位数乘队列长度得到的是上限而不是预期。
			// 只在有历史样本时给数，没有就不猜（0 = 未知）。
			if q > 0 {
				samples := s.queueDurationSamples()
				if len(entries) == 0 {
					// 快照读失败（Redis 抖动）时退回队列长度 × 全量中位，别让 ETA 直接消失
					for i := int64(0); i < q; i++ {
						entries = append(entries, models.TaskQueueEntry{Pos: int(i) + 1})
					}
				}
				heavyN, lightN := 0, 0
				for _, e := range entries {
					if e.Nuclei || e.DirScan {
						heavyN++
						continue
					}
					lightN++
				}
				// queueLen 是 LLEN（实时），条目来自 30 秒快照：刚入队那几条快照里可能还没出现。
				// 差出来的按 unknown 计（走兜底中位），别让 ETA 少算一条。
				unknownN := int(q) - heavyN - lightN
				if unknownN < 0 {
					unknownN = 0
				}
				est := eta.EstimateQueue(heavyN, lightN, unknownN, samples.heavy, samples.light, samples.unknown, 1, 1440)
				slots := effectiveConcurrentSlots(len(rts), nodeData.Running)
				nodeData.QueueEtaMinutes = scaleQueueEtaMinutes(est.Minutes, slots)
				// 口径一起下发：轻任务池当时只有两条 1 分钟的冒烟夹具，中位 1 分钟被当成实测值
				// 展示，看着像「轻任务只要一分钟」（2026-11-29 线上）。样本条数 + 低可信标记
				// 一起给，界面才能说「样本不足」而不是把轶事当分布。
				nodeData.QueueEtaLowConfidence = est.LowConfidence
				nodeData.QueueHeavySamples = est.Heavy.Samples
				nodeData.QueueLightSamples = est.Light.Samples
				nodeData.QueueUnknown = unknownN
				nodeData.QueueHeavyAvgMin = int(math.Round(est.Heavy.Minutes))
				nodeData.QueueLightAvgMin = int(math.Round(est.Light.Minutes))
				nodeData.QueueAvgMinutes = int(math.Round(estTaskMinutes(samples.all(), 1, 1440)))
			}
		}
		// 惰性采样：把容器内存写进趋势（4 分钟一条）
		if rv, perr := strconv.ParseFloat(nodeData.Running, 64); perr == nil {
			s.nodeRepo.EnsureMemSample(ctx, nodeData.Name, nodeData.ContainerMem, rv)
		}
		// 「此刻在跑什么、多久没产出」：队列不动的根因就在这里。
		// 阈值与巡检共用 StalledAfterMinutes()，避免界面说卡住、巡检判正常。
		// 并发节点上「在跑什么」是列表：单值字段只报第一个（兼容），currentTasks 报全量。
		// 卡死判定取最「不活跃」的那个：只要有一个任务没进度，就该报警，
		// 而不是被另一个正常推进的任务掩过去（这正是 11-29 队列卡住的那次）。
		if len(rts) > 0 {
			rt := rts[0]
			nodeData.CurrentTaskID = rt.TaskID
			nodeData.CurrentTaskName = rt.TaskName
			nodeData.CurrentModule = rt.Module
			nodeData.CurrentTarget = rt.Target
			nodeData.CurrentSince = rt.Since
			nodeData.CurrentSinceMinutes = rt.SinceMinutes
			nodeData.IdleMinutes = rt.IdleMinutes
			nodeData.Stalled = rt.IdleMinutes >= watchdog.StalledAfterMinutes()
			for _, one := range rts {
				nodeData.CurrentTasks = append(nodeData.CurrentTasks, models.NodeRunningTask{
					ID: one.TaskID, Name: one.TaskName, Module: one.Module, Target: one.Target,
					Since: one.Since, SinceMinutes: one.SinceMinutes, IdleMinutes: one.IdleMinutes,
				})
				if one.IdleMinutes > nodeData.IdleMinutes {
					nodeData.IdleMinutes = one.IdleMinutes
				}
				if one.IdleMinutes >= watchdog.StalledAfterMinutes() {
					nodeData.Stalled = true
				}
			}
		}
		result = append(result, nodeData)
	}

	// 观测完一轮再判上下线：列表页与节点领取任务都会调这里，变化才发通知（内部去重）
	observeLiveness(aliveNow, aliveDetail)

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	return result, nil
}

// queueSnapshotCached 缓存整份「任务 → 队列位次 + 重模块」快照（30 秒）。
//
// 节点页几秒轮询一次，而扫队列要 LRANGE 全量载荷，没必要每次都做。
// 以前只缓存「含 nuclei 的条数」，ETA 需要每条自己的重量，所以缓存整份快照：
// 一次 Redis 扫描同时供两个数字（含 nuclei 条数、按轻重累加的 ETA）使用。
var (
	queueSnapMu sync.Mutex
	queueSnapAt time.Time
	queueSnap   map[string]models.TaskQueueEntry
)

func (s *service) queueSnapshotCached(ctx context.Context) map[string]models.TaskQueueEntry {
	queueSnapMu.Lock()
	if !queueSnapAt.IsZero() && time.Since(queueSnapAt) < 30*time.Second {
		out := queueSnap
		queueSnapMu.Unlock()
		return out
	}
	queueSnapMu.Unlock()

	snap := s.taskRepo.TaskQueueSnapshot(ctx)
	queueSnapMu.Lock()
	queueSnap, queueSnapAt = snap, time.Now()
	queueSnapMu.Unlock()
	return snap
}

// queueEntriesFor 取某个节点队列里的条目，按位次升序。
func queueEntriesFor(snap map[string]models.TaskQueueEntry, node string) []models.TaskQueueEntry {
	out := make([]models.TaskQueueEntry, 0, len(snap))
	for _, e := range snap {
		if e.Node == node {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pos < out[j].Pos })
	return out
}

// updateNodeState 更新节点状态
func (s *service) updateNodeState(ctx context.Context, nodeID string) {
	err := s.nodeRepo.UpdateNodeState(ctx, nodeID, "3")
	if err != nil {
		logger.Error("Failed to update node state",
			zap.String("node_id", nodeID),
			zap.Error(err))
	}
}

func (s *service) RefreshConfig(ctx context.Context, msg models.Message) error {
	jsonBytes, err := json.Marshal(msg)
	if err != nil {

		return fmt.Errorf("models.Message转换失败: %v", err)
	}

	msgStr := string(jsonBytes)
	if msg.Name == "all" {
		nodes, err := s.nodeRepo.GetAllNodes(ctx)
		if err != nil {
			return fmt.Errorf("failed to get node keys: %w", err)
		}
		for _, nodeData := range nodes {
			err := s.nodeRepo.RefreshConfig(ctx, nodeData.Name, msgStr)
			if err != nil {
				return err
			}
		}
	} else {
		err := s.nodeRepo.RefreshConfig(ctx, msg.Name, msgStr)
		if err != nil {
			return err
		}
	}
	return nil
}

// requireNodes 校验节点存在。
//
// 节点数据在 Redis 的 node:<name> 里，删/重启一个不存在的名字以前也是「成功」：
// 界面弹「操作成功」，实际什么都没有发生（2026-11-28 实测 /api/node/delete、/api/node/restart）。
func (s *service) requireNodes(ctx context.Context, names []string) error {
	list, err := s.GetNodeData(ctx, false)
	if err != nil {
		return err
	}
	exist := make(map[string]bool, len(list))
	for _, n := range list {
		exist[n.Name] = true
	}
	var missing []string
	for _, n := range names {
		if n != "" && !exist[n] {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	avail := make([]string, 0, len(exist))
	for n := range exist {
		avail = append(avail, n)
	}
	sort.Strings(avail)
	return fmt.Errorf("节点不存在: %s（当前节点: %s）", strings.Join(missing, ", "), strings.Join(avail, ", "))
}

// DeleteNodes 删除多个节点
func (s *service) DeleteNodes(ctx context.Context, names []string) error {
	if err := s.requireNodes(ctx, names); err != nil {
		return err
	}
	return s.nodeRepo.DeleteNodes(ctx, names)
}

// GetNodeLogs 获取节点日志
func (s *service) GetNodeLogs(ctx context.Context, name string) (string, error) {
	return s.nodeRepo.GetNodeLogs(ctx, name)
}

// GetNodePlugin 获取节点插件信息
func (s *service) GetNodePlugin(ctx context.Context, nodeName string) ([]models.NodePluginInfo, error) {
	return s.nodeRepo.GetNodePlugin(ctx, nodeName)
}

// RestartNode 重启节点
func (s *service) RestartNode(ctx context.Context, nodeName string) error {
	if err := s.requireNodes(ctx, []string{nodeName}); err != nil {
		return err
	}
	msg := models.Message{
		Name:    nodeName,
		Type:    "restart",
		Content: "",
	}
	return s.RefreshConfig(ctx, msg)
}

// MoveQueuedTasks 把待开始任务从一个节点迁到另一个节点（缓解队列积压）。
func (s *service) MoveQueuedTasks(ctx context.Context, from, to string, limit int) (int, error) {
	return s.nodeRepo.MoveQueuedTasks(ctx, from, to, limit)
}

// EnsureMemSample 惰性写入内存采样
func (s *service) EnsureMemSample(ctx context.Context, name string, mem, running float64) {
	s.nodeRepo.EnsureMemSample(ctx, name, mem, running)
}

// MemPeaks 最近一小时每个节点的峰值/均值
func (s *service) MemPeaks(ctx context.Context) map[string][2]float64 {
	return s.nodeRepo.MemPeaks(ctx)
}

// MemHighMinutes 每个节点连续高压（≥90%）的分钟数
func (s *service) MemHighMinutes(ctx context.Context) map[string]int {
	return s.nodeRepo.MemHighMinutes(ctx)
}
