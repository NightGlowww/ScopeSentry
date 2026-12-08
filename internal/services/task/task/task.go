// Package task -----------------------------
// @file      : task.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/5/4 22:04
// -------------------------------------------
package task

import (
	"context"
	"fmt"
	"github.com/Autumn-27/ScopeSentry/internal/services/plugin"
	"github.com/Autumn-27/ScopeSentry/internal/services/project"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/tasksync"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/logger"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	dbredis "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	schedulerCore "github.com/Autumn-27/ScopeSentry/internal/scheduler"
	"github.com/Autumn-27/ScopeSentry/internal/services/node"
	commonTask "github.com/Autumn-27/ScopeSentry/internal/services/task/common"
	schedulerSvc "github.com/Autumn-27/ScopeSentry/internal/services/task/scheduler"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskstate"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskstats"
	"github.com/Autumn-27/ScopeSentry/internal/utils/eta"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Service 定义任务服务接口
type Service interface {
	List(ctx *gin.Context, search string, pageIndex, pageSize int, opt ListOptions) ([]models.Task, int64, error)
	// DeleteByFilter 按筛选（名字 + 状态 + 节点）批量删除，返回条数
	DeleteByFilter(ctx *gin.Context, search string, status *int, node string) (int, error)
	// CountTasksCreatedSince 统计某时间之后创建的任务数（防刷）
	CountTasksCreatedSince(ctx context.Context, since string) (int64, error)
	CheckTaskNameExists(ctx *gin.Context, name string) (bool, error)
	// IngestToProject 项目优先接入：按项目建/追加任务（供 HuntDeck 之类外部集成调用）
	IngestToProject(ctx *gin.Context, req IngestRequest) (*IngestResult, error)
	// AssignProject 给已有任务补录项目归属（历史任务没有 bindProject，项目页永远是空壳）
	AssignProject(ctx *gin.Context, ids []string, projectID string) (int, error)
	GetTaskDetail(ctx *gin.Context, taskID string) (*models.Task, error)
	GetTasksByIDs(ctx *gin.Context, ids []string) ([]models.Task, error)
	DeleteTasks(ctx *gin.Context, ids []string, delA bool) error
	RetestTask(ctx context.Context, id string) error
	StopTasks(ctx *gin.Context, ids []string) error
	// 目标级暂停（issue #277）
	PauseTarget(ctx *gin.Context, taskID, target string) error
	ResumeTarget(ctx *gin.Context, taskID, target string) error
	GetPausedTargets(ctx *gin.Context, taskID string) (map[string]bool, error)
	StartTasks(ctx *gin.Context, ids []string) error
	// StartTasksReport 批量开始并按 id 返回失败原因
	StartTasksReport(ctx *gin.Context, ids []string) (int, map[string]string)
	GetTaskProgress(ctx *gin.Context, taskID string, pageIndex, pageSize int) (map[string]interface{}, error)
	TaskProgressNumber(ctx *gin.Context) error
	TaskProgress(ctx context.Context) error
	// SweepStaleTasks 把长期无进度、无疑活动迹象的运行中任务判定为失败
	SweepStaleTasks(ctx context.Context, staleAfter time.Duration) (int, error)
	// ResumeRunningTasks 启动自愈：把没人消费的「运行中」任务重新投递给节点
	ResumeRunningTasks(ctx context.Context) (int, error)
	// BackfillFailCodes 给历史失败任务补 failCode/failParams（幂等，只补没有 code 的记录）
	BackfillFailCodes(ctx context.Context) (int, error)
	// BackfillHeavyModules 给历史已完成任务补 heavyModules（幂等，用完成时的进度快照判定）。
	// 不回填的话排队 ETA 的「重/轻分堆」永远只有 unknown 可用。
	BackfillHeavyModules(ctx context.Context, limit int64) (scanned, marked int, err error)
	ProcessTaskProgress(ctx context.Context, task models.Task) error
	GetAllTaskNames(ctx *gin.Context) ([]models.Task, error)
}

// service 实现Service接口
type service struct {
	// 单任务中位耗时的 5 分钟缓存：任务列表每次翻页都会用到，不能每行查一次库
	avgMu            sync.Mutex
	avgAt            time.Time
	avgSeen          durationSamples
	taskRepo         task.Repository
	commonService    commonTask.Service
	schedulerService schedulerSvc.Service
	nodeService      node.Service
	pluginService    plugin.Service
	projectService   project.Service
}

// NewService 创建任务服务实例
func NewService() Service {
	return &service{
		taskRepo:         task.NewRepository(),
		commonService:    commonTask.NewService(),
		schedulerService: schedulerSvc.NewService(),
		nodeService:      node.NewService(),
		pluginService:    plugin.NewService(),
		projectService:   project.NewService(),
	}
}

// List 获取任务列表
// ListOptions 任务列表的可选过滤，集中一处避免 List 参数无限扩张。
type ListOptions struct {
	Status      *int
	Node        string
	BindProject string
	Sort        string
	// AssetYield 产出口径：has_asset（有任意选中的产出） / no_asset（终态且全部为 0）
	AssetYield string
	// AssetTypes 产出维度（上游 1.5.2 口径）：site/domain/url/ip/vuln/wih；
	// 空 = 全部支持的维度。不支持的维度直接报错，不做「静默忽略」。
	AssetTypes []string
}

// 产出维度的名字与 stats 键的对应放在 taskstats 包里（那边同时负责写快照），
// 避免「写快照用一套键、筛选用另一套键」这种漂移。

func parseObjectIDSet(ids map[string]struct{}) []primitive.ObjectID {
	out := make([]primitive.ObjectID, 0, len(ids))
	for hex := range ids {
		if oid, err := primitive.ObjectIDFromHex(hex); err == nil {
			out = append(out, oid)
		}
	}
	return out
}

// UnassignedBindProject 用于列表筛选「未归属任何项目」的任务。
const UnassignedBindProject = "__unassigned__"

func applyBindProjectFilter(filter bson.M, bindProject string) {
	bp := strings.TrimSpace(bindProject)
	if bp == "" {
		return
	}
	if bp == UnassignedBindProject {
		filter["$or"] = []bson.M{
			{"bindProject": ""},
			{"bindProject": bson.M{"$exists": false}},
			{"bindProject": nil},
		}
		return
	}
	filter["bindProject"] = bp
}

// applyRunningStatusFilter 把「运行中」筛选条件收口到节点声明快照 + 排除 stoppedByUser=true 与终态（3/4）。
// 节点集合为空时保留 status=1 兜底，但同样排除 stoppedByUser=true。
func applyRunningStatusFilter(filter bson.M, runningIDs map[string]struct{}) {
	filter["stoppedByUser"] = bson.M{"$ne": true}
	if len(runningIDs) == 0 {
		return
	}
	in := parseObjectIDSet(runningIDs)
	if len(in) > 0 {
		// 即使节点 runningTasks 快照里残留了已收尾的任务 ID，也不能把 status=3/4 的终态任务算进「运行中」。
		filter["status"] = bson.M{"$nin": []int{constants.TaskStatusFinished, constants.TaskStatusFailed}}
		filter["_id"] = bson.M{"$in": in}
	}
}

// applyPendingStatusFilter 把「待开始」筛选条件收口到未手动停止且不在节点运行集合中的任务。
func applyPendingStatusFilter(filter bson.M, runningIDs map[string]struct{}) {
	filter["stoppedByUser"] = bson.M{"$ne": true}
	nin := parseObjectIDSet(runningIDs)
	if len(nin) == 0 {
		return
	}
	if existing, ok := filter["_id"]; ok {
		if m, isMap := existing.(bson.M); isMap {
			if prev, hasNin := m["$nin"].([]primitive.ObjectID); hasNin {
				merged := make([]primitive.ObjectID, 0, len(prev)+len(nin))
				merged = append(merged, prev...)
				merged = append(merged, nin...)
				m["$nin"] = merged
				return
			}
			if _, hasNin := m["$nin"]; !hasNin {
				m["$nin"] = nin
				return
			}
		}
		andList, _ := filter["$and"].([]bson.M)
		filter["$and"] = append(andList, bson.M{"_id": bson.M{"$nin": nin}})
		return
	}
	filter["_id"] = bson.M{"$nin": nin}
}

func effectiveTaskStatus(t models.Task, runningIDs map[string]struct{}) int {
	if t.StoppedByUser {
		if t.Status != constants.TaskStatusFinished && t.Status != constants.TaskStatusFailed {
			return constants.TaskStatusPaused
		}
		return t.Status
	}
	if t.Status == constants.TaskStatusPending && len(runningIDs) > 0 {
		if _, isRunning := runningIDs[t.ID.Hex()]; isRunning {
			return constants.TaskStatusRunning
		}
	}
	return t.Status
}

func (s *service) List(ctx *gin.Context, search string, pageIndex, pageSize int, opt ListOptions) ([]models.Task, int64, error) {
	status, node, bindProject, sortSpec := opt.Status, opt.Node, opt.BindProject, opt.Sort
	filter := bson.M{}
	applyBindProjectFilter(filter, bindProject)
	if search != "" {
		filter["name"] = bson.M{"$regex": search, "$options": "i"}
	}
	// 按节点筛选：node 是数组字段，直接等值匹配表示「包含该元素」
	if strings.TrimSpace(node) != "" {
		filter["node"] = strings.TrimSpace(node)
	}
	// 状态过滤：任务堆积时（几十个暂停任务）只靠名字搜很难找
	if status != nil && *status >= 0 {
		filter["status"] = *status
	}
	// 「运行中」这个筛选必须按节点声明来查，不能只查库里的 status，并排除 stoppedByUser=true。
	if status != nil && *status == constants.TaskStatusRunning {
		applyRunningStatusFilter(filter, s.taskRepo.NodeRunningIDs(ctx))
	} else if status != nil && *status == constants.TaskStatusPending {
		applyPendingStatusFilter(filter, s.taskRepo.NodeRunningIDs(ctx))
	}

	// 产出口径（对齐 ARL-Next 1.5.2 的 asset_yield / asset_types）：
	// 只按 stats 快照判断，不去实时数产出——列表要快，且口径必须与「产出」列一致。
	if strings.TrimSpace(opt.AssetYield) != "" {
		dims, derr := taskstats.ResolveDims(opt.AssetTypes)
		if derr != nil {
			return nil, 0, derr
		}
		and := []bson.M{}
		switch opt.AssetYield {
		case "has_asset":
			ors := make([]bson.M, 0, len(dims))
			for _, k := range dims {
				ors = append(ors, bson.M{"stats." + k: bson.M{"$gt": 0}})
			}
			and = append(and, bson.M{"$or": ors})
		case "no_asset":
			// 与上游一致：只有终态任务才谈得上「没产出」，运行中的不算
			and = append(and, bson.M{"status": bson.M{"$in": []int{
				constants.TaskStatusFinished, constants.TaskStatusFailed, constants.TaskStatusPaused,
			}}})
			for _, k := range dims {
				and = append(and, bson.M{"$or": []bson.M{
					{"stats." + k: bson.M{"$exists": false}},
					{"stats." + k: bson.M{"$lte": 0}},
				}})
			}
		default:
			return nil, 0, fmt.Errorf("%w: %s（支持 has_asset/no_asset）", taskstats.ErrUnsupportedDim, opt.AssetYield)
		}
		if prevAnd, ok := filter["$and"].([]bson.M); ok && len(prevAnd) > 0 {
			filter["$and"] = append(prevAnd, and...)
		} else {
			filter["$and"] = and
		}
	}

	// 计算总数
	total, err := s.taskRepo.Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	projection := bson.M{
		"_id":        1,
		"status":     1,
		"name":       1,
		"taskNum":    1,
		"progress":   1,
		"creatTime":  1,
		"endTime":    1,
		"failReason": 1,
		// failCode/failParams 是失败原因的机器可读形态（英文界面按它渲染）；
		// 投影里漏掉它们，后端写了前端也永远拿不到（2026-11-28 实测回填成功但列表看不到）
		"failCode":   1,
		"failParams": 1,
		"node":       1,
		"allNode":    1,
		// stoppedByUser 必须投影：读路径要用它压过节点声明的「运行中」，
		// 否则用户点过停止、但节点还没停下来的任务会一直显示在跑（2026-12-03 实测）。
		"stoppedByUser": 1,
		"startedAt":     1,
		// 终态产出快照：列表要直接显示「这个任务产出了什么」，
		// 不带这两个字段前端只能显示「—」，点进详情才知道（2026-11-28）
		"stats":         1,
		"statsFrozenAt": 1,
		// 策略套用提示同样要投影：任务创建时写进 policyWarnings（模板没有全局并发字段之类），
		// 不带上它列表里「策略提示」列永远是「-」，用户看不到自己配的策略为什么没生效。
		"policyWarnings": 1,
		// 项目归属：库里写了 bindProject，投影漏掉的话列表永远回空串，
		// 「这个任务归档到哪个项目」只能一个个点详情才能看到（2026-11-28 实测：绑定成功、
		// 项目页 taskCount 0→1、按 bindProject 过滤能命中，但列表行里是空的）。
		"bindProject": 1,
		// 扫描档位：列表要能显示「仅测绘」，否则用户看不出这条任务为什么没有漏洞结果。
		"scanProfile": 1,
		// 巡检收尾说明：status=3 但由巡检（而非节点回执）收尾的任务带这句话。
		// 投影漏掉它，界面就只能显示「已完成」，说不出「它是被收的尾、停在哪一步」
		// —— 与 failCode/bindProject 同一类错误，第三次踩（2026-11-30）。
		"reconcileNote": 1,
	}

	// 分页查询
	opts := options.Find().
		SetProjection(projection).
		SetSkip(int64((pageIndex - 1) * pageSize)).
		SetLimit(int64(pageSize)).
		SetSort(taskSort(sortSpec))

	tasks, err := s.taskRepo.Find(ctx.Request.Context(), filter, opts)
	if err != nil {
		return nil, 0, err
	}

	// 只给运行中的任务补「当前正在做什么」：长任务（目录扫描 7 分钟/目标）
	// 只显示百分比会像卡死。运行中任务通常 1-2 个，N+1 查询可接受。
	// 排队快照：位次 + 这条排队任务还会不会跑 nuclei（快照是提交时的，模板改动不回溯）
	queueSnapshots := s.taskRepo.TaskQueueSnapshot(ctx)
	runningIDs := s.taskRepo.NodeRunningIDs(ctx)
	// 只在有排队任务时才去查耗时样本（绝大多数列表请求不排队）
	var stored durationSamples
	if len(queueSnapshots) > 0 {
		stored = s.taskDurationSamples()
	}

	for i := range tasks {
		// 工具失败数对所有任务都填：它是任务「结束后」才写回的，
		// 只在运行中填等于永远看不到（2026-11-20 实测坑）。
		tasks[i].CmdFail = s.taskRepo.TaskCmdFail(ctx, tasks[i].ID.Hex())

		// 「运行中」以**节点声明**为准，不信库里的 status。
		//
		// 2026-12-03 一整天在追一个来回翻的问题：库里 status 一会儿 1 一会儿 0，
		// 节点却老老实实地声明自己在跑哪几条。修了两条写入路径（去重、进度不回退）后
		// 仍然会在别处冒出来 —— 因为「谁在跑」这件事有四个来源（队列、运行集合、status、进度键），
		// 只要它们各写各的，就永远会打架。
		//
		// 所以读路径只认一个权威源：节点自己写的 runningTasks 集合。
		// 库里的 status 降级成缓存，展示时被覆盖，但不再影响判断。
		// stoppedByUser 优先：用户点过停止的任务，即使节点还把它留在 runningTasks 里
		// （模块不响应取消，见 node-patches/README 的已知问题），也不能再显示成「运行中」——
		// 2026-12-03 实测：停止 10 分钟后库里 status=1、节点集合里还有它，界面一直显示在跑。
		// 用户点过停止 → 展示为「已暂停」，即使节点还在收尾（模块不响应取消，见 node-patches/README）。
		// 库里 status 可能仍是 1：停止接口写 2，但可能被并发写回；读路径以这个粘性标记为准。
		tasks[i].Status = effectiveTaskStatus(tasks[i], runningIDs)
		st := tasks[i].Status
		// 排队信息只给「待开始」：status=1 是节点已经领走后的运行态，
		// 它可能仍在 NodeTask:<node> 里留着一条旧消息（重投/恢复都会留），
		// 对着一条 Running 43 小时的任务显示「Queued (5 ahead)」等于自相矛盾
		// （2026-11-29 任务页实测）。
		// 但「待开始」必须给：节点一次只跑一个，待开始的任务可能已在队列里躺几十小时，
		// 只显示「待开始 0%」会让人分不清是排队还是卡死。
		if st == constants.TaskStatusPending {
			id := tasks[i].ID.Hex()
			if snap, ok := queueSnapshots[id]; ok {
				tasks[i].QueuePos = snap.Pos
				tasks[i].QueuedNuclei = snap.Nuclei
				tasks[i].QueuedHeavy = snap.Nuclei || snap.DirScan
				// 「还要等多久」= 同一节点队列里排在自己前面的任务累加，
				// 每条按自己的轻重取中位（要跑 nuclei 的十几小时，纯测绘几分钟）。
				// 与节点页同一个估算函数 eta.QueueMinutes，两个页面对同一时刻不能互相矛盾。
				// 语义是「等到它开始」，不是「等到它跑完」：位次 1 的等待就是 0。
				if snap.Pos > 0 {
					heavyAhead, lightAhead := queueWeightsAhead(queueSnapshots, snap.Node, snap.Pos)
					m := eta.QueueMinutes(heavyAhead, lightAhead, 0, stored.heavy, stored.light, stored.unknown, 1, 1440)
					// QueueMinutes 是按「一次跑一个」累加的；节点实际并发是 MAX_TASKS 个，
					// 不除这个数就会把 13 个排队任务估成 17.9 小时（2026-12-03 任务页实测）——
					// 真实等待约「排在前面的轮数 × 单条时长」。
					// 并发度取「各节点此刻真跑着的任务数」，不读 maxTaskNum：那个是模块池并发，
					// 不是取任务并发（同一个坑今天已经踩过一次）。
					if parallel := len(runningIDs); m > 0 && parallel > 1 {
						m = m / parallel
						if m < 1 {
							m = 1
						}
					}
					if m > 0 {
						tasks[i].QueueEtaMin = m
					}
				}
			}
			if queued, err := s.taskRepo.HasQueuedTask(ctx, id); err == nil && queued {
				tasks[i].Queued = true
			}
		}
		// 恢复中的任务会被 start 立刻标成 status=1，但节点可能还在队列里没领走：
		// 只有「不在任何节点 runningTasks 集合里、却还留在队列列表里」的才算排队中，
		// 集合为空（节点没上报）时一律不动，避免把真在跑的任务误标成排队（2026-11-30）。
		if st == constants.TaskStatusRunning && len(runningIDs) > 0 {
			if _, running := runningIDs[tasks[i].ID.Hex()]; !running {
				if snap, ok := queueSnapshots[tasks[i].ID.Hex()]; ok {
					tasks[i].Queued = true
					tasks[i].QueuePos = snap.Pos
				}
			}
		}
		// 「正在做什么」只有运行中的任务才有
		if st != constants.TaskStatusRunning {
			continue
		}
		id := tasks[i].ID.Hex()
		mod, tgt, since := s.taskRepo.CurrentActivity(ctx, id)
		tasks[i].CurrentModule = mod
		tasks[i].CurrentTarget = tgt
		tasks[i].CurrentSince = since
	}

	return tasks, total, nil
}

// durationSamples 已完成任务的耗时样本，按「下发时是否带重模块」分堆。
// 混在一起取中位会把队列里的轻任务估成十几小时一条（2026-11-29 线上）。
type durationSamples struct {
	heavy   []float64
	light   []float64
	unknown []float64
}

// taskDurationSamples 最近完成任务耗时样本（重/轻/未知），5 分钟缓存。
func (s *service) taskDurationSamples() durationSamples {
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

// queueWeightsAhead 同一节点队列里位次在自己的前面那些任务，按轻重分别计数。
// 用全量快照算，避免为每个排队任务再扫一次 Redis。
//
// 这里不补 unknown：位次来自同一份快照，快照没认出来的条目本来也没有位次，
// 补进来只会把「几条重任务在前」算错。
func queueWeightsAhead(snap map[string]models.TaskQueueEntry, node string, pos int) (heavy, light int) {
	for _, e := range snap {
		if e.Node != node || e.Pos >= pos {
			continue
		}
		if e.Nuclei || e.DirScan {
			heavy++
			continue
		}
		light++
	}
	return heavy, light
}

// taskSort 把 "<字段>:<asc|desc>" 解析成 Mongo 排序。
// 字段走白名单：$sort 的键由前端传入时不校验就等于把查询暴露给任意字段（也会踩到没索引的字段）。
// taskSortFields 是排序白名单的唯一真相源。
//
// 暴露成包级变量是为了让 MCP 能在调用前拒绝非法字段（AllowedSortFields），
// 而不是两处各写一份：白名单分叉的结果是「网页能排、Agent 报错」，或者更糟——
// Agent 以为按某字段排了序，其实拿到了默认顺序。
var taskSortFields = map[string]string{
	"name":      "name",
	"status":    "status",
	"progress":  "progress",
	"creatTime": "creatTime",
	"endTime":   "endTime",
	"taskNum":   "taskNum",
}

// AllowedSortFields 返回排序白名单字段（排序后稳定），给调用侧做入参校验用。
func AllowedSortFields() []string {
	out := make([]string, 0, len(taskSortFields))
	for k := range taskSortFields {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func taskSort(spec string) bson.D {
	allowed := taskSortFields
	def := bson.D{{Key: "creatTime", Value: -1}}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return def
	}
	parts := strings.SplitN(spec, ":", 2)
	field, ok := allowed[parts[0]]
	if !ok {
		return def
	}
	dir := -1
	if len(parts) == 2 && strings.EqualFold(parts[1], "asc") {
		dir = 1
	}
	// 次键用 _id 保证分页稳定：同值排序时翻页会重复/漏行
	return bson.D{{Key: field, Value: dir}, {Key: "_id", Value: -1}}
}

// CheckTaskNameExists 检查任务名是否存在
func (s *service) CheckTaskNameExists(ctx *gin.Context, name string) (bool, error) {
	return s.taskRepo.CheckTaskNameExists(ctx, name)
}

// GetTaskDetail 获取任务详情
func (s *service) GetTaskDetail(ctx *gin.Context, taskID string) (*models.Task, error) {
	// 将字符串ID转换为ObjectID
	objectID, err := primitive.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, err
	}

	// 查询任务详情
	task, err := s.taskRepo.FindByID(ctx, objectID)
	if err != nil {
		return nil, err
	}

	return task, nil
}

// GetTasksByIDs 按任务 ID 批量查询任务（同步到项目时使用，见 issue #317）。
func (s *service) GetTasksByIDs(ctx *gin.Context, ids []string) ([]models.Task, error) {
	objIDs := make([]primitive.ObjectID, 0, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		oid, err := primitive.ObjectIDFromHex(id)
		if err != nil {
			return nil, fmt.Errorf("invalid task id %q: %w", id, err)
		}
		objIDs = append(objIDs, oid)
	}
	if len(objIDs) == 0 {
		return nil, nil
	}
	return s.taskRepo.Find(ctx.Request.Context(), bson.M{"_id": bson.M{"$in": objIDs}}, nil)
}

// DeleteTasks 批量删除任务
func (s *service) DeleteTasks(ctx *gin.Context, ids []string, delA bool) error {
	// 1. 移除调度任务与配置
	// 先尝试从自定义调度器中移除任务
	for _, id := range ids {
		if id == "" {
			continue
		}
		// 移除 gocron 调度任务与 scheduled 集合记录
		_ = schedulerCore.GetGlobalScheduler().RemoveJob(id)

		// 清理 Redis 缓存
		_ = s.taskRepo.ClearTaskCache(ctx, id)

		// 还要把 id 从各节点的「运行中」集合里摘掉。
		// 2026-12-02 实测：节点上 5 个槽位有 4 个挂的是「已从库里删掉的任务」——
		// 那条循环在等一个永远不会完成的活，槽位就这么白占着，而界面上完全看不出来。
		if dbredis.Client != nil {
			if keys, kerr := dbredis.Client.Keys(ctx, "node:*:runningTasks").Result(); kerr == nil {
				for _, k := range keys {
					_ = dbredis.Client.SRem(ctx, k, id).Err()
				}
			}
		}
	}

	// 删除 ScheduledTasks 集合中的配置（顺带清掉该任务的计划任务）
	if _, err := s.schedulerService.DeleteScheduledTasks(ctx, ids); err != nil {
		logger.Error(fmt.Sprintf("error while deleting tasks: %v", err))
	}

	// 2. 可选：删除资产（依据 taskName）
	if delA {
		// 获取任务名称列表
		var objIDs []primitive.ObjectID
		for _, id := range ids {
			if oid, err := primitive.ObjectIDFromHex(id); err == nil {
				objIDs = append(objIDs, oid)
			}
		}
		if len(objIDs) > 0 {
			reqCtx := ctx.Request.Context()
			// 仅查询 name 字段
			opts := options.Find().SetProjection(bson.M{"name": 1})
			tasks, err := s.taskRepo.Find(reqCtx, bson.M{"_id": bson.M{"$in": objIDs}}, opts)
			if err != nil {
				return err
			}
			nameSet := make(map[string]struct{})
			for _, t := range tasks {
				if t.Name != "" {
					nameSet[t.Name] = struct{}{}
				}
			}
			if len(nameSet) > 0 {
				var names []string
				for n := range nameSet {
					names = append(names, n)
				}
				// 广播到所有节点进行后续清理（兼容原 refresh_config 行为）
				_ = s.nodeService.RefreshConfig(ctx, models.Message{Name: "all", Type: "delete_task", Content: strings.Join(ids, ",")})

				if err := deleteAssetsByTaskNames(reqCtx, mongodb.DB, names); err != nil {
					return err
				}
			}
		}
	} else {
		// 仍发出节点配置刷新，保持与 Python 端一致
		_ = s.nodeService.RefreshConfig(ctx, models.Message{Name: "all", Type: "delete_task", Content: strings.Join(ids, ",")})
	}

	// 3. 删除 task 集合中的任务
	var objIDs2 []primitive.ObjectID
	for _, id := range ids {
		if oid, err := primitive.ObjectIDFromHex(id); err == nil {
			objIDs2 = append(objIDs2, oid)
		}
	}
	if len(objIDs2) == 0 {
		return nil
	}
	if _, err := s.taskRepo.DeleteMany(ctx, objIDs2); err != nil {
		return err
	}
	return nil
}

func deleteAssetsByTaskNames(ctx context.Context, db *mongo.Database, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if db == nil {
		return fmt.Errorf("mongodb is not initialized")
	}

	// 按 taskName 删除各资产集合数据
	// 注意：部分集合中 taskName 为数组字段，$in 也能匹配
	collections := []string{"asset", "DirScanResult", "SensitiveResult", "SubdomainTakerResult", "UrlScan", "crawler", "subdomain", "PageMonitoring", "app", "RootDomain", "mp", "IPAsset"}
	filter := bson.M{"taskName": bson.M{"$in": names}}

	// vulnerabilityDetail 无 taskName 字段，只能按 vulnerability 的 hash 级联删。
	// 必须先取 hash 再删主表，否则留下永久孤儿明细（2026-11-19 实测）。
	hashCursor, herr := db.Collection("vulnerability").Find(ctx, filter, options.Find().SetProjection(bson.M{"hash": 1}))
	if herr != nil {
		return fmt.Errorf("find vulnerability hashes: %w", herr)
	}
	var hashes []interface{}
	for hashCursor.Next(ctx) {
		var doc struct {
			Hash string `bson:"hash"`
		}
		if derr := hashCursor.Decode(&doc); derr != nil {
			_ = hashCursor.Close(ctx)
			return fmt.Errorf("decode vulnerability hash: %w", derr)
		}
		if doc.Hash != "" {
			hashes = append(hashes, doc.Hash)
		}
	}
	if cerr := hashCursor.Err(); cerr != nil {
		_ = hashCursor.Close(ctx)
		return fmt.Errorf("iterate vulnerability hashes: %w", cerr)
	}
	if cerr := hashCursor.Close(ctx); cerr != nil {
		return fmt.Errorf("close vulnerability hash cursor: %w", cerr)
	}
	if len(hashes) > 0 {
		if _, derr := db.Collection("vulnerabilityDetail").DeleteMany(ctx, bson.M{"hash": bson.M{"$in": hashes}}); derr != nil {
			return fmt.Errorf("delete vulnerabilityDetail: %w", derr)
		}
	}
	if _, derr := db.Collection("vulnerability").DeleteMany(ctx, filter); derr != nil {
		return fmt.Errorf("delete vulnerability: %w", derr)
	}

	for _, coll := range collections {
		if _, derr := db.Collection(coll).DeleteMany(ctx, filter); derr != nil {
			return fmt.Errorf("delete %s: %w", coll, derr)
		}
	}
	return nil
}

func buildRetestUpdate(now string) bson.M {
	return bson.M{
		"$set": bson.M{
			"progress":  0,
			"creatTime": now,
			"startedAt": now,
			"endTime":   "",
			"status":    constants.TaskStatusRunning,
		},
		"$unset": bson.M{
			"stoppedByUser":   "",
			"failReason":      "",
			"failCode":        "",
			"failParams":      "",
			"reconcileNote":   "",
			"autoResumeCount": "",
			"stats":           "",
			"statsFrozenAt":   "",
		},
	}
}

func buildStopTaskFilter(oid primitive.ObjectID) bson.M {
	return bson.M{
		"_id": oid,
		"status": bson.M{"$in": []int{
			constants.TaskStatusPending,
			constants.TaskStatusRunning,
			constants.TaskStatusPaused,
		}},
	}
}

// RetestTask 重新测试任务
func (s *service) RetestTask(ctx context.Context, id string) error {
	// 获取任务
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}
	t, err := s.taskRepo.FindByID(ctx, objectID)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("task not found")
	}

	// 创建扫描任务
	if _, err := s.commonService.CreateTaskScan(ctx, *t, id, false); err != nil {
		return err
	}

	// 更新任务状态
	update := buildRetestUpdate(helper.GetNowTimeString())
	if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": objectID}, update); err != nil {
		return err
	}
	return nil
}

// StopTasks 停止任务：广播停任务并将状态置为2
func (s *service) StopTasks(ctx *gin.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		// 广播停止任务
		_ = s.nodeService.RefreshConfig(ctx, models.Message{Name: "all", Type: "stop_task", Content: id})
		// 清掉还没被节点领取的队列消息：节点若在停止后才上线，不该再把这条任务跑起来
		if removed, err := s.taskRepo.RemoveQueuedNodeTasks(ctx.Request.Context(), id); err == nil && removed > 0 {
			logger.Info(fmt.Sprintf("removed %d queued node task message(s) for stopped task %s", removed, id))
		}
		// 状态置为2
		if oid, err := primitive.ObjectIDFromHex(id); err == nil {
			// 暂停时把逐目标进度快照进 Mongo：Redis 的 TaskInfo:progress:* 会过期，
			// 之后打开「任务进度」弹窗就只剩一片 "-"（2026-11-19 实测）。
			s.snapshotTaskProgress(ctx, id)
			// stoppedByUser 是「粘性」标记：光把 status 改成 2 不够——
			// 进度轮询（ProcessTaskProgress）在停止瞬间可能把 status 写回 1，
			// 随后 SweepStaleTasks 看到「运行中但没进展」就自动重投，
			// 于是用户点了停止，任务过一会儿又自己排队（2026-11-27 实测）。
			// 所有自动状态机都必须让这个标记优先。
			if err := s.taskRepo.UpdateOne(ctx, buildStopTaskFilter(oid), bson.M{"$set": bson.M{
				"status":        constants.TaskStatusPaused,
				"stoppedByUser": true,
			}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// StartTasksReport 批量开始，返回每个 id 的结果，便于界面说清「哪几个没起来、为什么」。
// 之前的 StartTasks 只返回最后一个错误：批量 4 个里失败 1 个，用户看到的是整批失败，
// 也不知道是哪一个（2026-11-20）。
func (s *service) StartTasksReport(ctx *gin.Context, ids []string) (int, map[string]string) {
	failed := map[string]string{}
	started := 0
	for _, id := range ids {
		if err := s.startOne(ctx, id); err != nil {
			failed[id] = err.Error()
			continue
		}
		started++
	}
	return started, failed
}

// startOne 启动单个任务；返回 error 时调用方负责把原因带回界面。
func (s *service) startOne(ctx *gin.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return fmt.Errorf("任务 ID 非法")
	}
	t, err := s.taskRepo.FindByID(ctx, oid)
	if err != nil || t == nil {
		return fmt.Errorf("任务不存在")
	}
	if t.Progress == 100 {
		return fmt.Errorf("任务已完成，无需重新开始")
	}
	// stopToStart 语义是「从暂停处继续，不重建目标缓存」。
	// 新建任务（isStart=false）必须走 false，否则目标列表永远不生成，任务以 0 目标空跑。
	resume := t.IsStart
	t.IsStart = true
	// 手动开始要清掉「用户暂停过」的标记，否则巡检会一直当他没被停过/或反过来跳过它
	_ = s.taskRepo.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$unset": bson.M{"stoppedByUser": ""}})
	// 继续跑（resume）走队首：用户点「开始」要的是接着干，不是排到积压后面。
	var startErr error
	if resume {
		_, startErr = s.commonService.CreateTaskScanResume(ctx, *t, id)
	} else {
		_, startErr = s.commonService.CreateTaskScan(ctx, *t, id, false)
	}
	if startErr != nil {
		logger.Error(fmt.Sprintf("start task failed task=%s resume=%v err=%v", id, resume, startErr))
		return startErr
	}
	// startedAt 记录「本次真正开始/恢复」的时间：ETA 用它而不是创建时间，
	// 否则暂停过的任务会把暂停时长算进已用时间，估算严重偏大（2026-11-21）。
	_ = s.taskRepo.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$set": bson.M{
		"status":    1,
		"startedAt": helper.GetNowTimeString(),
	}})
	return nil
}

// StartTasks 开始任务：从暂停恢复继续扫描
func (s *service) StartTasks(ctx *gin.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var lastErr error
	for _, id := range ids {
		if err := s.startOne(ctx, id); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

// GetTaskProgress 获取任务进度信息
func (s *service) GetTaskProgress(ctx *gin.Context, taskID string, pageIndex, pageSize int) (map[string]interface{}, error) {
	// 1. 获取任务基本信息
	objectID, err := primitive.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, fmt.Errorf("invalid task ID: %w", err)
	}

	task, err := s.taskRepo.FindByID(ctx, objectID)
	if err != nil {
		return nil, fmt.Errorf("failed to find task: %w", err)
	}
	if task == nil {
		return nil, fmt.Errorf("task not found")
	}

	// 2. 处理目标列表和分页
	targets, err := s.processTargetsWithPagination(ctx, task.Target, task.Ignore, pageIndex, pageSize)
	if err != nil {
		return nil, fmt.Errorf("failed to process targets: %w", err)
	}

	// 3. 从Redis获取进度数据
	progressData, err := s.getProgressFromRedis(ctx, taskID, targets)
	if err != nil {
		return nil, fmt.Errorf("failed to get progress data: %w", err)
	}

	// 4. 标记被暂停（跳过）的目标（issue #277）
	if paused, err := s.GetPausedTargets(ctx, taskID); err == nil && len(paused) > 0 {
		for i := range progressData {
			if paused[progressData[i].Target] {
				progressData[i].Paused = true
			}
		}
	}

	spend := AggregateModuleMinutes(progressData)
	return map[string]interface{}{
		"list":  progressData,
		"total": task.TaskNum,
		// 任务期间外部工具失败次数：弹窗顶部据此显示红色告警。
		// 走接口返回而不是前端从列表行传参，避免 keep-alive 缓存导致的陈旧值。
		"cmdFail": s.taskRepo.TaskCmdFail(ctx, taskID),
		// 任务产出统计：终态任务用完成时冻结的快照（不会再变、也不用每次打 4 次 count）；
		// 运行中/历史任务回退到实时统计。
		"outcome": s.taskOutcomeFor(ctx, task),
		// 时间花在哪：把当前页每格的 [start, end] 按模块累加。
		// 只算当前页 —— 弹窗 5 秒轮询一次，按全量目标算等于把 Redis 请求放大 N 倍，
		// 而「哪个模块吃时间」看一页（默认 10 个目标）已经足够，返回体里带 targets 让前端标注样本量。
		"timeSpend": spend,
		// 墙钟 vs 真正在扫：一条 47 小时的任务可能只有 24 分钟在扫，
		// 只报「已用 47 小时」会让人误以为扫描慢（2026-11-29 现场）。
		"wallClock": wallClock(taskStartedAt(task), task.EndTime, time.Now(),
			spend.SpanMinutes, task.TaskNum, len(progressData), task.Status == constants.TaskStatusPaused),
	}, nil
}

// taskStartedAt 开始时间：优先 startedAt（本次真正开始/恢复的时刻），
// 历史任务没有这个字段，退回 creatTime（含排队等待，属于上限）。
func taskStartedAt(task *models.Task) string {
	if task == nil {
		return ""
	}
	if task.StartedAt != "" {
		return task.StartedAt
	}
	return task.CreatTime
}

// processTargetsWithPagination 处理目标列表并分页
func (s *service) processTargetsWithPagination(ctx *gin.Context, targetStr, ignoreStr string, pageIndex, pageSize int) ([]string, error) {
	if targetStr == "" {
		return []string{}, nil
	}

	// 分割目标字符串
	targetLines := strings.Split(targetStr, "\n")
	var allTargets []string

	// 处理每个目标行
	for _, line := range targetLines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// 使用 helper 获取目标列表（处理忽略规则）
		targets, err := helper.GetTargetList(line, ignoreStr)
		if err != nil {
			continue
		}
		allTargets = append(allTargets, targets...)
	}

	// 分页处理
	startIndex := (pageIndex - 1) * pageSize
	endIndex := startIndex + pageSize

	if startIndex >= len(allTargets) {
		return []string{}, nil
	}

	if endIndex > len(allTargets) {
		endIndex = len(allTargets)
	}

	return allTargets[startIndex:endIndex], nil
}

// autoSyncToProject 把已完成任务的目标并入绑定项目（tasksync.AutoBindRequest 产出）。
// 失败只记日志：自动同步是附带动作，不能让任务完成状态回滚。
func (s *service) autoSyncToProject(req tasksync.Request) {
	ctx := context.Background()
	ids := make([]primitive.ObjectID, 0, len(req.IDS))
	for _, id := range req.IDS {
		if oid, err := primitive.ObjectIDFromHex(id); err == nil {
			ids = append(ids, oid)
		}
	}
	if len(ids) == 0 {
		return
	}
	tasks, err := s.taskRepo.Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, nil)
	if err != nil {
		logger.Error(fmt.Sprintf("auto sync: failed to load tasks: %v", err))
		return
	}
	targets, err := tasksync.ExtractTargets(tasks)
	if err != nil {
		logger.Error(fmt.Sprintf("auto sync: %v", err))
		return
	}
	added, err := s.projectService.SyncTaskTargets(ctx, req.Project, targets)
	if err != nil {
		logger.Error(fmt.Sprintf("auto sync to project %s failed: %v", req.Project, err))
		return
	}
	logger.Info(fmt.Sprintf("auto sync to project %s: %d new target(s)", req.Project, added))
}

// snapshotTaskProgress 把完成任务的逐目标进度明细落库（issue #278）。
// 失败只记日志：快照是补充数据，不能让任务状态更新跟着失败。
func (s *service) snapshotTaskProgress(ctx context.Context, taskID string) {
	rows, err := s.taskRepo.CollectProgressSnapshot(ctx, taskID)
	if err != nil {
		logger.Error(fmt.Sprintf("failed to collect progress snapshot for task %s: %v", taskID, err))
		return
	}
	if len(rows) == 0 {
		return
	}
	if err := s.taskRepo.SaveProgressSnapshot(ctx, taskID, rows); err != nil {
		logger.Error(fmt.Sprintf("failed to save progress snapshot for task %s: %v", taskID, err))
	}
}

// getProgressFromRedis 从Redis获取进度数据
func (s *service) getProgressFromRedis(ctx *gin.Context, taskID string, targets []string) ([]models.TaskProgressDetail, error) {
	var progressList []models.TaskProgressDetail

	// issue #278：任务完成后 Redis 明细会被清理，这时回放 Mongo 快照。
	// 只有真在 Redis 读不到数据时才查一次库，避免每轮进度轮询都打 Mongo。
	var snapshot map[string]map[string]string
	snapshotLoaded := false
	loadSnapshot := func() map[string]map[string]string {
		if snapshotLoaded {
			return snapshot
		}
		snapshotLoaded = true
		rows, err := s.taskRepo.GetProgressSnapshot(ctx.Request.Context(), taskID)
		if err != nil {
			logger.Error(fmt.Sprintf("failed to load progress snapshot for task %s: %v", taskID, err))
			return nil
		}
		snapshot = rows
		return snapshot
	}

	for _, target := range targets {
		progress := s.createProgressResult(target)

		// 从Redis获取该目标的进度信息
		redisKey := fmt.Sprintf("TaskInfo:progress:%s:%s", taskID, target)
		progressData, err := s.taskRepo.GetProgressFromRedis(ctx, redisKey)
		if err == nil && len(progressData) > 0 {
			s.populateProgressFromRedis(progress, progressData)
		} else if data := loadSnapshot()[target]; len(data) > 0 {
			s.populateProgressFromRedis(progress, data)
		}

		progressList = append(progressList, *progress)
	}

	return progressList, nil
}

// createProgressResult 创建进度结果结构
func (s *service) createProgressResult(target string) *models.TaskProgressDetail {
	return &models.TaskProgressDetail{
		ID:                  primitive.NewObjectID(),
		TargetHandler:       []string{"", ""},
		SubdomainScan:       []string{"", ""},
		SubdomainSecurity:   []string{"", ""},
		PortScanPreparation: []string{"", ""},
		PortScan:            []string{"", ""},
		PortFingerprint:     []string{"", ""},
		AssetMapping:        []string{"", ""},
		AssetHandle:         []string{"", ""},
		URLScan:             []string{"", ""},
		WebCrawler:          []string{"", ""},
		URLSecurity:         []string{"", ""},
		DirScan:             []string{"", ""},
		VulnerabilityScan:   []string{"", ""},
		All:                 []string{"", ""},
		Target:              target,
		Node:                "",
	}
}

// populateProgressFromRedis 从Redis数据填充进度信息
func (s *service) populateProgressFromRedis(progress *models.TaskProgressDetail, redisData map[string]string) {
	// 映射Redis字段到进度结构
	fieldMappings := map[string]*[]string{
		"TargetHandler_start":       &progress.TargetHandler,
		"SubdomainScan_start":       &progress.SubdomainScan,
		"SubdomainSecurity_start":   &progress.SubdomainSecurity,
		"PortScanPreparation_start": &progress.PortScanPreparation,
		"PortScan_start":            &progress.PortScan,
		"PortFingerprint_start":     &progress.PortFingerprint,
		"AssetMapping_start":        &progress.AssetMapping,
		"AssetHandle_start":         &progress.AssetHandle,
		"URLScan_start":             &progress.URLScan,
		"WebCrawler_start":          &progress.WebCrawler,
		"URLSecurity_start":         &progress.URLSecurity,
		"DirScan_start":             &progress.DirScan,
		"VulnerabilityScan_start":   &progress.VulnerabilityScan,
		"scan_start":                &progress.All,
	}

	// 填充开始时间
	for redisField, progressField := range fieldMappings {
		if startTime, exists := redisData[redisField]; exists {
			(*progressField)[0] = startTime
		}
	}

	// 填充结束时间
	endFieldMappings := map[string]*[]string{
		"TargetHandler_end":       &progress.TargetHandler,
		"SubdomainScan_end":       &progress.SubdomainScan,
		"SubdomainSecurity_end":   &progress.SubdomainSecurity,
		"PortScanPreparation_end": &progress.PortScanPreparation,
		"PortScan_end":            &progress.PortScan,
		"PortFingerprint_end":     &progress.PortFingerprint,
		"AssetMapping_end":        &progress.AssetMapping,
		"AssetHandle_end":         &progress.AssetHandle,
		"URLScan_end":             &progress.URLScan,
		"WebCrawler_end":          &progress.WebCrawler,
		"URLSecurity_end":         &progress.URLSecurity,
		"DirScan_end":             &progress.DirScan,
		"VulnerabilityScan_end":   &progress.VulnerabilityScan,
		"scan_end":                &progress.All,
	}

	for redisField, progressField := range endFieldMappings {
		if endTime, exists := redisData[redisField]; exists {
			(*progressField)[1] = endTime
		}
	}

	// 设置节点信息
	if node, exists := redisData["node"]; exists {
		progress.Node = node
	}
}

func (s *service) TaskProgressNumber(ctx *gin.Context) error {
	filter := bson.M{
		"progress": bson.M{"$ne": 100},
		"status":   1,
	}
	// 调用 repository
	tasks, err := s.taskRepo.Find(ctx.Request.Context(), filter, nil)
	if err != nil {
		return err
	}

	for _, task := range tasks {
		fmt.Printf("任务ID: %s, 进度: %d, 状态: %d\n", task.ID.Hex(), task.Progress, task.Status)
		id := task.ID.Hex()
		key := fmt.Sprintf("TaskInfo:tmp:%s", id)
		fmt.Printf("<UNK>ID: %s\n", key)
	}
	return nil
}

// TaskProgress 更新任务进度
func (s *service) TaskProgress(ctx context.Context) error {
	// 查询所有进度不为100的任务：既包含运行中（1），也包含待开始（0）。
	// 待开始的任务必须一起轮询，否则节点产出进度后无法从待开始转为运行中。
	filter := bson.M{
		"progress": bson.M{"$ne": 100},
		"status":   bson.M{"$in": []int{constants.TaskStatusPending, constants.TaskStatusRunning}},
	}

	tasks, err := s.taskRepo.Find(ctx, filter, nil)
	if err != nil {
		return fmt.Errorf("failed to find running tasks: %w", err)
	}

	// 如果没有运行中的任务，直接返回
	if len(tasks) == 0 {
		return nil
	}

	// 处理每个任务
	for _, task := range tasks {
		if err := s.ProcessTaskProgress(ctx, task); err != nil {
			logger.Error(fmt.Sprintf("failed to process task progress for task %s: %v", task.ID.Hex(), err))
			continue
		}
	}

	return nil
}

// processTaskProgress 处理单个任务的进度更新
func (s *service) ProcessTaskProgress(ctx context.Context, task models.Task) error {
	taskID := task.ID.Hex()
	tmpKey := fmt.Sprintf("TaskInfo:tmp:%s", taskID)
	timeKey := fmt.Sprintf("TaskInfo:time:%s", taskID)

	// 检查Redis中是否存在临时统计键
	exists, err := s.taskRepo.Exists(ctx, tmpKey)
	if err != nil {
		return fmt.Errorf("failed to check tmp key existence: %w", err)
	}

	if exists {
		// 获取集合中元素的数量
		count, err := s.taskRepo.SCard(ctx, tmpKey)
		if err != nil {
			return fmt.Errorf("failed to get set cardinality: %w", err)
		}

		// 计算进度与下一个状态：出现进度后待开始的任务转为运行中，
		// 进度达到 100 时转为运行完成（状态3）。见 issue #288。
		progress, nextStatus := taskstate.Derive(task.Status, count, int64(task.TaskNum))

		// 如果进度达到100，更新任务状态为完成
		if nextStatus == constants.TaskStatusFinished {
			// 获取结束时间
			endTime, err := s.taskRepo.Get(ctx, timeKey)
			if err != nil {
				return fmt.Errorf("failed to get end time: %w", err)
			}
			// 节点没有写 TaskInfo:time 时用当前时间兜底。
			//
			// 2026-12-04 实测：多目标任务（播种/多行 target）收尾后 endTime 为空，
			// 而 dashboard 趋势、测绘状态、导出时间范围全都按 endTime 过滤 —— 这些任务在统计里等于不存在。
			// 与其等节点补写，不如在服务端保证「进终态必有结束时间」：这只是个记账字段，
			// 缺了就是数据丢失，用当前时间兜底不会比空着更糟。
			if strings.TrimSpace(endTime) == "" {
				endTime = helper.GetNowTimeString()
			}

			// 终态统计：完成瞬间统计一次并冻结（对齐 ARL-Next 1.5.2）。
			// 冻结实现收敛在 taskstats 包里，与巡检判死 / 对账收尾共用，
			// 否则总有一条终态路径没有快照，列表上就会看到「终态任务显示 —」。
			set := bson.M{
				"endTime":  endTime,
				"status":   constants.TaskStatusFinished,
				"progress": progress,
			}
			set = taskstats.Merge(set, taskstats.Freeze(ctx, task.Name))

			// 更新任务状态为完成（状态3）并设置结束时间
			update := bson.M{"$set": set}
			if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, update); err != nil {
				return fmt.Errorf("failed to update task status: %w", err)
			}
			// 写成功之后再发通知：先发后写会把「没落库的完成」通知出去
			taskstats.NotifyTerminal(task.Name, set)

			// issue #278：完成即删 tmp/time，逐目标明细随后也可能被清理。
			// 先把 Redis 里的明细快照进 Mongo，接口在 Redis 读不到时回放这份快照。
			s.snapshotTaskProgress(ctx, taskID)

			// 删除Redis统计信息
			if err := s.taskRepo.Del(ctx, tmpKey, timeKey); err != nil {
				logger.Error(fmt.Sprintf("failed to delete redis keys for completed task %s: %v", taskID, err))
			}

			// 任务创建时如果绑定了项目（BindProject），完成后自动把目标并入该项目。
			// 之前这个字段只有 MCP 在建任务时写，没有任何代码消费，等于“填了也没用”。
			if req, ok := tasksync.AutoBindRequest(task); ok {
				go s.autoSyncToProject(req)
			}

			// 调用服务端插件
			go func() {
				err := s.pluginService.RunTaskEnd(task)
				if err != nil {
					return
				}
			}()

		} else {
			// 进度快照不能作为「状态后退」的证据。
			//
			// 2026-12-03 实测：某个任务（atolls.com）每 2 分钟被对账提升成运行中、又被写回待开始，
			// 库里找不到任何「主动置 0」的痕迹（failReason / reconcileNote / autoResumeCount 都是空）。
			// 这类来回翻最可能的来源就是这里：本函数的 `task.Status` 是在循环开始时读的快照，
			// 如果那一刻恰好读到 0，就把 0 原样写回去，覆盖掉对账刚写的 1 —— 典型的丢失更新。
			// 进度轮询的职责是「往前推」，不是「往回写」，所以不允许它降级状态。
			if nextStatus < task.Status {
				nextStatus = task.Status
			}
			set := bson.M{
				"progress": progress,
				"status":   nextStatus,
			}
			// 首次进入运行态时落一次 startedAt：节点队列的「还要等多久」靠它估。
			// 这个字段以前只有模型定义、没有任何写入方 —— 于是 RecentTaskDurationSamples
			// 的过滤条件（startedAt != ""）永远命中 0 条，ETA 一直是「未知」。
			if nextStatus == constants.TaskStatusRunning && task.Status != constants.TaskStatusRunning && task.StartedAt == "" {
				set["startedAt"] = helper.GetNowTimeString()
			}
			update := bson.M{"$set": set}
			if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, update); err != nil {
				return fmt.Errorf("failed to update task progress: %w", err)
			}
		}
	} else {
		// 没有 tmp 集合时不要直接把进度归零：节点实际把进度写在
		// TaskInfo:progress:<taskId>:<target> 的 hash 里（各模块 _start/_end 时间戳）。
		// 之前只认 tmp 集合，导致真实扫描跑完进度仍显示 0%。
		targets, completedTargets, partial, lastEnd, perr := s.taskRepo.ProgressSummary(ctx, taskID)
		if perr != nil {
			logger.Error(fmt.Sprintf("failed to summarise progress for task %s: %v", taskID, perr))
		}
		if targets > 0 {
			// 进度 = (已完成目标数 + 进行中目标的完成比例) / 任务目标总数。
			// 必须按「目标」而非「模块总数」算：模块总数会随新目标出现而变大，
			// 导致进度回退（实测 19% → 8%）。这个公式只增不减。
			// 分母只认任务声明的目标数。多节点并行时，子目标（www.x.com 这类）
			// 也会各自写一个 hash，用「hash 数量」做分母会让进度回退（实测 61%→33%）。
			expectedTargets := task.TaskNum
			if expectedTargets <= 0 {
				expectedTargets = targets
			}
			done := float64(completedTargets) + partial
			if done > float64(expectedTargets) {
				done = float64(expectedTargets)
			}
			progress := int(done * 100 / float64(expectedTargets))
			if progress > 100 {
				progress = 100
			}
			// 未全部完成时不超过 99%，避免「看着 100% 但其实还在跑」
			if completedTargets < expectedTargets && progress >= 100 {
				progress = 99
			}
			// 进度不回退：节点重启/更新后当前目标会从头再跑一遍，
			// 目标级完成数下降会让百分比倒退（实测 81% → 50%，看着像任务重来一遍）。
			// 用户关心「还剩多少」，不是「这一轮跑到哪」，所以保留历史高水位。
			if task.Progress > progress {
				progress = task.Progress
			}
			// 进度不能反过来决定状态。
			// 这一步以前无条件写 status=Running，于是「有历史进度哈希残留」的任务
			// 每轮都被翻成运行中——实测 29 条任务在待开始/运行中之间反复跳。
			// 现在：状态保持不变，只有「全部目标完成」才改成已完成；
			// 待开始→运行中的唯一入口是节点声明 currentTask（见 reconcile 包）。
			redisStart := ""
			if task.StartedAt == "" && (progress > 0 || completedTargets >= expectedTargets) {
				if v, gerr := s.taskRepo.Get(ctx, "TaskInfo:start:"+taskID); gerr == nil {
					redisStart = v
				}
			}
			set, isTerminal := buildProgressSummaryUpdate(task, progress, completedTargets, expectedTargets, lastEnd, redisStart, helper.GetNowTimeString())
			if isTerminal {
				set = taskstats.Merge(set, taskstats.Freeze(ctx, task.Name))
			}
			if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, bson.M{"$set": set}); err != nil {
				return fmt.Errorf("failed to update task progress from redis hashes: %w", err)
			}
			if isTerminal {
				taskstats.NotifyTerminal(task.Name, set)
				s.snapshotTaskProgress(ctx, taskID)
				if req, ok := tasksync.AutoBindRequest(task); ok {
					go s.autoSyncToProject(req)
				}
				go func() { _ = s.pluginService.RunTaskEnd(task) }()
			}
		} else {
			// 完全没有进度数据：保持 0，交给 SweepStaleTasks 处理僵尸任务
			update := bson.M{"$set": bson.M{"progress": 0}}
			if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, update); err != nil {
				return fmt.Errorf("failed to reset task progress: %w", err)
			}
		}
	}

	return nil
}

// buildProgressSummaryUpdate 构造 ProgressSummary 分支的更新文档：
// progress > 0（含一次性完成）且 startedAt 为空时，优先用 Redis TaskInfo:start:<id> 回填，缺失退回 now；
// 全部目标完成时收口为 Finished 并补齐 endTime。
func buildProgressSummaryUpdate(task models.Task, progress, completedTargets, expectedTargets int, lastEnd, redisStart, now string) (bson.M, bool) {
	isTerminal := completedTargets >= expectedTargets
	set := bson.M{
		"progress": progress,
		"status":   task.Status,
	}
	if task.StartedAt == "" && (progress > 0 || isTerminal) {
		startAt := strings.TrimSpace(redisStart)
		if startAt == "" {
			startAt = now
		}
		set["startedAt"] = startAt
	}
	if isTerminal {
		endTime := strings.TrimSpace(lastEnd)
		if endTime == "" {
			endTime = now
		}
		set["progress"] = 100
		set["status"] = constants.TaskStatusFinished
		set["endTime"] = endTime
	}
	return set, isTerminal
}

// buildAutoResumeUpdate 构造僵尸任务自动重投成功后的更新：
// 原因记入 reconcileNote 并清空 failReason，避免把恢复说明当成失败原因。
func buildAutoResumeUpdate(reason string) bson.M {
	return bson.M{
		"$set": bson.M{
			"status":        constants.TaskStatusPending,
			"reconcileNote": reason,
			"failReason":    "",
		},
		"$inc":   bson.M{"autoResumeCount": 1},
		"$unset": bson.M{"endTime": ""},
	}
}

// GetAllTaskNames 获取所有任务名称，按 id 倒序
func (s *service) GetAllTaskNames(ctx *gin.Context) ([]models.Task, error) {
	filter := bson.M{}

	// 只查询 id 和 name 字段
	projection := bson.M{
		"_id":  1,
		"name": 1,
	}

	// 按 id 倒序排序
	opts := options.Find().
		SetProjection(projection).
		SetSort(bson.D{{Key: "_id", Value: -1}})

	tasks, err := s.taskRepo.Find(ctx.Request.Context(), filter, opts)
	if err != nil {
		return nil, err
	}

	return tasks, nil
}

// SweepStaleTasks 巡检僵尸任务：状态仍是运行中、进度未满，但创建时间已超过 staleAfter，
// 且 Redis 里既没有待处理目标队列（TaskInfo:<id>）也没有进度集合（TaskInfo:tmp:<id>），
// 判定为 failed。此前没有 failed 态，节点挂掉后任务会永久停在「运行中」。
// maxAutoResume 同一个任务因「重启打断」被自动重投的上限：
// 超过就落 failed，避免某条永远跑不完的任务被无限重投（2026-11-24）。
const maxAutoResume = 3

func (s *service) SweepStaleTasks(ctx context.Context, staleAfter time.Duration) (int, error) {
	filter := bson.M{
		"status":   constants.TaskStatusRunning,
		"progress": bson.M{"$ne": 100},
		// 用户主动停止的任务不参与「僵尸任务自动重投」：
		// 停止瞬间状态可能被进度轮询写回 1，这里再按标记挡一次，避免「停了又自己跑」。
		"stoppedByUser": bson.M{"$ne": true},
	}
	tasks, err := s.taskRepo.Find(ctx, filter, nil)
	if err != nil {
		return 0, fmt.Errorf("sweep stale tasks: %w", err)
	}

	now := time.Now()
	swept := 0
	// 节点声明的运行中任务（在线节点才有）——见下面 before 判定的注释。
	hosts := map[string]string{}
	if dbredis.Client != nil {
		hosts = nodetasks.Hosts(ctx, dbredis.Client)
	}
	for _, task := range tasks {
		id := task.ID.Hex()

		// 「有人可能还在跑」的信号有两个，缺一不可：
		//  1. 还在某个节点的队列里（排队中）；
		//  2. 被某个**在线**节点声明为运行中（runningTasks）。
		//
		// 2026-12-02 实测：节点 LPOP 取出任务后就不再在 NodeTask 列表里了，于是第 1 条对
		// 「正在跑」的任务永远不成立；而进度键只在目标完成时刷新，长模块（nuclei/子域枚举
		// 动辄 30~90 分钟）期间看起来毫无进展 —— 结果每轮巡检都把在跑的任务判成僵尸，
		// 日志里 `stale->failed=5/6` 反复出现，任务被反复杀掉重投。
		// 运行中声明是节点自己写的，比进度键更能代表「此刻有人在跑」。
		if queued, err := s.taskRepo.HasQueuedTask(ctx, id); err == nil && queued {
			continue
		}
		if _, running := hosts[id]; running {
			continue
		}

		// 参考时间取「创建时间」与「最后一次模块结束时间」里较晚的那个：
		// 长任务会持续刷新 lastEnd，不会因为创建早而被误杀。
		ref := time.Time{}
		if t, perr := time.ParseInLocation("2006-01-02 15:04:05", task.CreatTime, time.Local); perr == nil {
			ref = t
		} else {
			ref = task.ID.Timestamp()
		}
		if _, _, _, lastEnd, perr := s.taskRepo.ProgressSummary(ctx, id); perr == nil && lastEnd != "" {
			if t, terr := time.ParseInLocation("2006-01-02 15:04:05", lastEnd, time.Local); terr == nil && t.After(ref) {
				ref = t
			}
		}
		// 关键：单个模块跑 20-60 分钟是常态（nuclei 全量模板），这段时间里没有「模块结束」事件。
		// 只看 lastEnd 会把「正在正常扫描」误判成「无进展」——2026-11-21 下午就是这么
		// 一次性把十几条任务打成失败的。用「当前模块的开始时间」作为存活信号。
		if _, _, since := s.taskRepo.CurrentActivity(ctx, id); since != "" {
			if t, terr := time.ParseInLocation("2006-01-02 15:04:05", since, time.Local); terr == nil && t.After(ref) {
				ref = t
			}
		}
		if now.Sub(ref) < staleAfter {
			continue
		}

		reason := fmt.Sprintf("超过 %s 无进展，且不在任何节点队列里（最后活动 %s）；多半是节点重启/更新打断了执行",
			staleAfter, ref.Format("2006-01-02 15:04:05"))

		// 2026-11-24：这类「没进展、也没人排队」绝大多数是发布/重启打断，不是扫描本身失败。
		// 以前直接落 failed（实测一次攒了 61 条），用户只能手动重开。
		// 现在先自动重投，沿用已有目标列表（IsStart=true 不重建），
		// 只有连续 maxAutoResume 次都没跑起来才判失败，避免无限循环。
		if task.AutoResumeCount < maxAutoResume {
			task.IsStart = true
			// 队首重投：发布/重启打断的任务本来就在这台节点上跑，再排到队尾等于
			// 让一次发布把它往后推几十小时（2026-11-29 实测：24 分钟的活跑了 47 小时）。
			if _, rerr := s.commonService.CreateTaskScanResume(ctx, task, id); rerr != nil {
				// 进不了队列（背压/同前缀上限）不等于任务有问题：回落成「待开始」，
				// 让界面显示真实状态，下一轮巡检还能再试。原来会一路落到 failed，
				// 界面上就出现「36 个运行中实际只跑 1 个」的假象（2026-11-24）。
				_ = s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, bson.M{
					"$set": bson.M{"status": constants.TaskStatusPending, "failReason": rerr.Error()},
				})
				logger.Info(fmt.Sprintf("auto-resume task %s deferred to pending: %v", id, rerr))
			} else {
				// 重投后是「排队待跑」，不等于「运行中」——节点真正开始时会用进度把它翻成 running。
				// 以前这里写 Running，结果每次巡检都把几十条排队任务刷成运行中，
				// 界面出现「33 个运行中、实际 1 个在跑」（2026-11-25 实测）。
				if uerr := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, buildAutoResumeUpdate(reason)); uerr != nil {
					logger.Error(fmt.Sprintf("mark auto-resume %s failed: %v", id, uerr))
					continue
				}
				swept++
				logger.Info(fmt.Sprintf("stale task auto-resumed (%d/%d): %s (%s), last activity %s",
					task.AutoResumeCount+1, maxAutoResume, task.Name, id, ref.Format("2006-01-02 15:04:05")))
				continue
			}
		}

		reason = fmt.Sprintf("%s；已自动重投 %d 次仍未跑起来", reason, task.AutoResumeCount)
		// 判死同样是终态：冻结一次产出快照，否则这条任务在列表里永远是「—」
		deadSet := bson.M{
			"status":     constants.TaskStatusFailed,
			"endTime":    helper.GetNowTimeString(),
			"failReason": reason,
			// 同一个句子的机器可读形态：英文界面靠它按当前语言渲染
			"failCode": "staleNoProgress",
			"failParams": bson.M{
				"after":      staleAfter.String(),
				"last":       ref.Format("2006-01-02 15:04:05"),
				"autoResume": fmt.Sprintf("%d", task.AutoResumeCount),
			},
		}
		deadSet = taskstats.Merge(deadSet, taskstats.Freeze(ctx, task.Name))
		if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, bson.M{"$set": deadSet}); err != nil {
			logger.Error(fmt.Sprintf("sweep task %s failed: %v", id, err))
			continue
		}
		taskstats.NotifyTerminal(task.Name, deadSet)
		// 判死之后要让节点真的停手。
		// 2026-12-02：节点并不监听服务端的终态，判失败后它仍会把任务跑完（数据照样落库），
		// 于是 6 个槽位里可能有好几个在跑「库里已经 failed 的任务」，界面上完全看不出来。
		// stop_task 是这个系统里已有的停任务通道，判死路径复用它。
		if err := s.nodeService.RefreshConfig(ctx, models.Message{Name: "all", Type: "stop_task", Content: id}); err != nil {
			logger.Error(fmt.Sprintf("broadcast stop_task for swept task %s: %v", id, err))
		}
		swept++
		logger.Info(fmt.Sprintf("stale task marked failed after %d auto-resumes: %s (%s)", task.AutoResumeCount, task.Name, id))
	}
	return swept, nil
}

// ResumeRunningTasks 服务端启动自愈：把「状态＝运行中但实际没人跑」的任务重新投递给节点。
//
// 场景：发布/重启服务端时，运行中的任务在 Redis 队列里的消息可能已过期，
// 或节点重启后没再收到任务；此时任务会停在 progress<100 且没人消费，
// 用户在页面上只看到「运行中 0%」，只能手动暂停再开始。
// 这里在启动时判定一次：没有进度、也不在队列里 → 重新投递（沿用已有目标列表，不重建）。
func (s *service) ResumeRunningTasks(ctx context.Context) (int, error) {
	filter := bson.M{
		"status":   constants.TaskStatusRunning,
		"progress": bson.M{"$lt": 100},
	}
	tasks, err := s.taskRepo.Find(ctx, filter, nil)
	if err != nil {
		return 0, fmt.Errorf("resume running tasks: %w", err)
	}

	// 启动时打一条总览：候选多少、最后恢复多少。没有这条日志时
	// 无法判断自愈到底有没有执行（2026-11-20 一开始就是"看不出跑没跑"）。
	logger.Info(fmt.Sprintf("resume scan: %d running task(s) to check", len(tasks)))
	resumed := 0
	for _, task := range tasks {
		id := task.ID.Hex()
		// 不能因为 TaskInfo:<id> 还在就跳过：目标列表残留 ≠ 有节点会来取。
		// 节点重启/发布打断后列表会留着，但没人消费（2026-11-20 实测停在 8%）。
		// 可靠判据只有两个：队列里有没有这条任务、最近有没有进度写入。
		// 有进度 hash 不代表有人在跑：节点重启/发布打断后 hash 会留下，
		// 但没人再更新它（2026-11-20 实测：etoro 任务停在 8%，4 个 hash 静止）。
		// 用「最后一次模块结束时间」判断新鲜度，超过 10 分钟视为停滞。
		_, _, _, lastEnd, perr := s.taskRepo.ProgressSummary(ctx, id)
		if perr == nil && lastEnd != "" {
			if t, terr := time.ParseInLocation("2006-01-02 15:04:05", lastEnd, time.Local); terr == nil {
				if time.Since(t) < 10*time.Minute {
					continue // 最近还有写入，节点确实在跑
				}
			}
		}
		if queued, err := s.taskRepo.HasQueuedTask(ctx, id); err == nil && queued {
			continue // 队列里还有，等节点来取
		}
		// 真正的孤儿：状态是运行中，但没有目标、没有进度、也没人排队
		task.IsStart = true // 沿用已有目标列表继续跑，而不是重建
		if _, err := s.commonService.CreateTaskScanResume(ctx, task, id); err != nil {
			logger.Error(fmt.Sprintf("resume task %s failed: %v", id, err))
			continue
		}
		resumed++
		logger.Info(fmt.Sprintf("resumed task after restart: %s (%s)", task.Name, id))
	}
	return resumed, nil
}

// buildDeleteFilter 构造批量删除的筛选条件。
//
// 单独抽出来是为了能单测：这个函数决定了「点一次删除会删掉哪些任务」，
// 少一个条件就意味着多删（2026-11-28 实测：界面按节点筛选后删除，后端只按名字+状态删，
// 节点条件被前端白传，等于跨节点多删）。
func buildDeleteFilter(search string, status *int, node string) bson.M {
	filter := bson.M{}
	if strings.TrimSpace(search) != "" {
		filter["name"] = bson.M{"$regex": strings.TrimSpace(search), "$options": "i"}
	}
	if status != nil && *status >= 0 {
		filter["status"] = *status
	}
	if strings.TrimSpace(node) != "" {
		// node 是数组字段，等值匹配表示「包含该节点」
		filter["node"] = strings.TrimSpace(node)
	}
	return filter
}

// DeleteByFilter 按当前筛选（名字 + 状态 + 节点）批量删除任务，返回删除条数。
// 场景：外部队列刷出几十个暂停任务，一页页勾选太慢（2026-11-20）。
// 安全边界：必须至少有一个筛选条件，且单次最多 200 条，避免误操作清空全库。
func (s *service) DeleteByFilter(ctx *gin.Context, search string, status *int, node string) (int, error) {
	filter := buildDeleteFilter(search, status, node)
	if len(filter) == 0 {
		return 0, fmt.Errorf("拒绝执行：未提供任何筛选条件（会造成全量删除）")
	}
	opts := options.Find().SetProjection(bson.M{"_id": 1}).SetLimit(200)
	tasks, err := s.taskRepo.Find(ctx, filter, opts)
	if err != nil {
		return 0, fmt.Errorf("failed to query tasks: %w", err)
	}
	if len(tasks) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.ID.Hex())
	}
	if err := s.DeleteTasks(ctx, ids, true); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// CountTasksCreatedSince 统计某时间之后创建的任务数。
func (s *service) CountTasksCreatedSince(ctx context.Context, since string) (int64, error) {
	return s.taskRepo.CountTasksCreatedSince(ctx, since)
}

// taskOutcomeFor 终态任务优先用冻结的产出快照，其它情况回退到实时统计。
// 为什么要冻结：完成后再统计会跟着后续清理/去重漂移，历史任务的战果就不可复现了；
// 顺带把详情弹窗每 5 秒轮询的 4 次 count 省掉。
func (s *service) taskOutcomeFor(ctx context.Context, task *models.Task) map[string]int64 {
	if task == nil {
		return map[string]int64{"subdomain": 0, "url": 0, "asset": 0, "vulnerability": 0}
	}
	// 判定放在 taskstate 包里（纯函数），这样这条「冻结优先」的规则能在不连库的情况下被单测覆盖。
	return taskstate.OutcomeFor(task.Status, task.Stats, func() map[string]int64 {
		return s.taskRepo.TaskOutcome(ctx, task.Name)
	})
}

// progressWatch 记录「上次巡检时看到的任务进度」，用来区分两种「节点说在跑」：
//
//   - 进度还在动 → 真的在跑，别杀；
//   - 进度长时间不动 → 节点那条循环卡住了，声明并不可信。
//
// 2026-12-02：只按「节点声明在跑」放行会把卡死任务永久保护起来（实测有任务在 90% 停了
// 四小时、autoResumeCount 已到上限 3，仍然每轮都被放行）。所以要有上界。
type progressMark struct {
	value int
	at    time.Time
}

var (
	progressWatchMu sync.Mutex
	progressWatch   = map[string]progressMark{}
)

// runningStillActive 判断「节点声明在跑」是否还值得采信。
//
// 第一次见到只记录不判断（返回 true）；之后进度有变化就续命；
// 超过 protectFor 没有任何变化则不再保护，交给原本的 stale 判定。
func runningStillActive(id string, progress int, now time.Time, protectFor time.Duration) bool {
	progressWatchMu.Lock()
	defer progressWatchMu.Unlock()
	prev, ok := progressWatch[id]
	if !ok || prev.value != progress {
		progressWatch[id] = progressMark{value: progress, at: now}
		return true
	}
	if now.Sub(prev.at) > protectFor {
		return false
	}
	return true
}
