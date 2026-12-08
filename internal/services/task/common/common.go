// common-------------------------------------
// @file      : common.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/6/9 21:03
// -------------------------------------------

package common

import (
	"context"
	"errors"
	"fmt"
	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	rootdomainrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/assets/root_domain"
	pocrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/poc"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/resultset"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/asset"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/subdomain"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/url"
	"github.com/Autumn-27/ScopeSentry/internal/services/dictionary"
	"github.com/Autumn-27/ScopeSentry/internal/services/node"
	"github.com/Autumn-27/ScopeSentry/internal/services/project"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/scanprofile"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskpolicy"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/taskstats"
	"github.com/Autumn-27/ScopeSentry/internal/utils/diskguard"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/Autumn-27/ScopeSentry/internal/utils/memguard"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Service 定义任务服务接口
type Service interface {
	Insert(ctx context.Context, task *models.Task) (string, error)
	CreateTaskScan(ctx context.Context, task models.Task, id string, stopToStart bool) (int64, error)
	// CreateTaskScanResume 把「被打断、要继续跑」的任务送回队首，并跳过新任务的排队配额。
	// 新任务才需要排在同前缀/队列上限后面；继续跑的任务再排一次队，等于让一次发布
	// 把正在跑的任务往后推几十小时（2026-11-29 实测一个 24 分钟的活跑了 47 小时）。
	CreateTaskScanResume(ctx context.Context, task models.Task, id string) (int64, error)
	GetScanTemplate(ctx context.Context, task *models.Task) (*models.ScanTemplate, error)
	ParameterParser(ctx context.Context, parameters models.Parameters) (models.Parameters, error)
}

type rootDomainTargetService interface {
	GetTaskTarget(ctx context.Context, query models.SearchRequest) (string, error)
	GetTaskTargetByIDs(ctx context.Context, ids []string) (string, error)
}

// rootDomainTargetAdapter 直接读 RootDomain 仓库而不引入 services/assets/root_domain，
// 避免把 internal/bootstrap（init 阶段强连 Mongo）带入 task/common 的离线单测图。
type rootDomainTargetAdapter struct{}

func (rootDomainTargetAdapter) GetTaskTarget(ctx context.Context, query models.SearchRequest) (string, error) {
	if mongodb.DB == nil {
		return "", errors.New("mongodb is not initialized")
	}
	query.Index = "RootDomain"
	searchQuery, err := helper.GetSearchQuery(query)
	if err != nil {
		return "", err
	}
	opts := options.Find().SetProjection(bson.M{"domain": 1})
	if query.PageSize != 0 {
		opts = opts.SetLimit(int64(query.PageSize))
	}
	rootDomains, err := rootdomainrepo.NewRepository().FindWithPagination(ctx, bson.M(searchQuery), opts)
	if err != nil {
		return "", err
	}
	var builder strings.Builder
	for i, rd := range rootDomains {
		builder.WriteString(rd.Domain)
		if i != len(rootDomains)-1 {
			builder.WriteString("\n")
		}
	}
	return builder.String(), nil
}

func (rootDomainTargetAdapter) GetTaskTargetByIDs(ctx context.Context, ids []string) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	if mongodb.DB == nil {
		return "", errors.New("mongodb is not initialized")
	}
	objectIDs := make([]primitive.ObjectID, 0, len(ids))
	for _, id := range ids {
		oid, err := primitive.ObjectIDFromHex(id)
		if err != nil {
			return "", err
		}
		objectIDs = append(objectIDs, oid)
	}
	opts := options.Find().SetProjection(bson.M{"domain": 1})
	rootDomains, err := rootdomainrepo.NewRepository().FindWithPagination(ctx, bson.M{"_id": bson.M{"$in": objectIDs}}, opts)
	if err != nil {
		return "", err
	}
	var builder strings.Builder
	for i, rd := range rootDomains {
		builder.WriteString(rd.Domain)
		if i != len(rootDomains)-1 {
			builder.WriteString("\n")
		}
	}
	return builder.String(), nil
}

type service struct {
	taskRepo          task.Repository
	projectService    project.Service
	assetService      asset.Service
	rootDomainService rootDomainTargetService
	subdomainService  subdomain.Service
	urlService        url.Service
	nodeService       node.Service
	dictionaryService dictionary.ManageService
	portsService      dictionary.PortService
	// policyTasks 扫描策略消费端（docs/audit/SCAN_POLICY.md）：未选策略时整条链路不触达
	policyTasks *taskpolicy.Service
	// pocRepo 只用来查「哪些模板被停用了」（扫描载荷组装时必须剔除）
	pocRepo pocrepo.Repository
}

// NewService 创建任务服务实例
func NewService() Service {
	return &service{
		taskRepo:          task.NewRepository(),
		projectService:    project.NewService(),
		assetService:      asset.NewService(),
		rootDomainService: rootDomainTargetAdapter{},
		subdomainService:  subdomain.NewService(),
		urlService:        url.NewService(),
		nodeService:       node.NewService(),
		dictionaryService: dictionary.NewManageService(),
		portsService:      dictionary.NewPortService(),
		policyTasks:       taskpolicy.NewService(),
		pocRepo:           pocrepo.NewRepository(),
	}
}

func (s *service) Insert(ctx context.Context, task *models.Task) (string, error) {
	// task.TargetSource 分为普通、从资产选择数据进行创建（支持资产、根域名、子域名、url 这里修改原始逻辑 统一为后边的情况）、从项目、从资产、从根域名、从子域名、从url
	task.BindProject = strings.TrimSpace(task.BindProject)
	task.Project = CleanProjectSlice(task.Project)
	if strings.TrimSpace(task.TargetSource) == "project" {
		if len(task.Project) == 1 && task.BindProject == "" {
			task.BindProject = task.Project[0]
		} else if len(task.Project) == 0 && task.BindProject != "" {
			task.Project = []string{task.BindProject}
		}
	}
	var query models.SearchRequest
	var target string
	var err error
	query.PageSize = task.TargetNumber
	query.SearchExpression = task.Search
	query.Filter = make(map[string][]interface{})
	if len(task.Filter) > 0 {
		for k, v := range task.Filter {
			query.Filter[k] = v
		}
	}
	if len(task.Project) > 0 {
		projects := make([]interface{}, len(task.Project))
		for i, v := range task.Project {
			projects[i] = v
		}
		query.Filter["project"] = projects
	}
	if task.ResultSetID != "" {
		// 结果集优先：计划任务的 ResultSetID 是落库的，每轮都重新读一次，
		// 所以结果集里加了新目标，下一轮就会带上（不是在创建那一刻冻结）。
		rs, rsErr := resultset.NewRepository().GetByID(ctx, task.ResultSetID)
		if rsErr != nil {
			return "", fmt.Errorf("结果集 %s 读取失败: %w", task.ResultSetID, rsErr)
		}
		target = strings.Join(rs.Items, "\n")
	} else if task.TargetSource == "general" {
		//普通的情况不需要做改变
	} else if task.TargetSource == "project" {
		// 从项目中获取数据，读取projet的目标
		target, err = s.projectService.GetTargets(ctx, task.Project)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "asset" || (task.TargetSource == "assetSource" && task.TargetTp == "search") {
		// 从资产处创建
		target, err = s.assetService.GetTaskTarget(ctx, query)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "RootDomain" || (task.TargetSource == "RootDomainSource" && task.TargetTp == "search") {
		// 从根域名创建
		target, err = s.rootDomainService.GetTaskTarget(ctx, query)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "subdomain" || (task.TargetSource == "subdomainSource" && task.TargetTp == "search") {
		// 从子域名处创建
		target, err = s.subdomainService.GetTaskTarget(ctx, query)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "UrlScan" || (task.TargetSource == "UrlScanSource" && task.TargetTp == "search") {
		// 从url扫描处创建
		target, err = s.urlService.GetTaskTarget(ctx, query)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "assetSource" && task.TargetTp == "select" {
		target, err = s.assetService.GetTaskTargetByIDs(ctx, task.TargetIds)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "RootDomainSource" && task.TargetTp == "select" {
		target, err = s.rootDomainService.GetTaskTargetByIDs(ctx, task.TargetIds)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "subdomainSource" && task.TargetTp == "select" {
		target, err = s.subdomainService.GetTaskTargetByIDs(ctx, task.TargetIds)
		if err != nil {
			return "", err
		}
	} else if task.TargetSource == "UrlScanSource" && task.TargetTp == "select" {
		target, err = s.urlService.GetTaskTargetByIDs(ctx, task.TargetIds)
		if err != nil {
			return "", err
		}
	}
	if task.Target == "" {
		task.Target = target
	}
	var result []string
	result, _ = helper.GetTargetList(task.Target, task.Ignore)
	task.Target = strings.Join(result, "\n")
	task.TaskNum = len(result)
	if task.TaskNum == 0 {
		return "", errors.New("Target is null")
	}
	var projects []models.Project
	if task.BindProject == "" && s.projectService != nil {
		if list, perr := s.projectService.ListProjectsForBind(ctx); perr != nil {
			logger.Warn(fmt.Sprintf("autoBindProject list projects failed: %v", perr))
		} else {
			projects = list
		}
	}
	ApplyProjectConsistency(task, projects)
	task.Progress = 0
	task.CreatTime = helper.GetNowTimeString()
	task.EndTime = ""
	// 任务刚入库时扫描节点还没有领取，先标记为待开始（0），
	// 等节点产出进度后由 TaskProgress 转为运行中（1）。见 issue #288。
	task.Status = constants.TaskStatusPending
	task.Type = task.TargetSource
	// 扫描策略接入：任务带了 policyId 才消费。任务没填模板时用策略的 templateId 兜底并随任务落库；
	// 任务已填模板则以任务为准（用户选择优先）。策略缺失 / 停用只记日志、按模板默认值继续。
	s.applyTaskPolicy(ctx, task)
	// 扫描档位：入库前归一化，并把「这次跳过了什么」写进 policyWarnings，
	// 让任务列表里能直接看到为什么没有漏洞/目录结果（不然只能靠猜）。
	task.ScanProfile = scanprofile.Normalize(task.ScanProfile)
	if task.ScanProfile == scanprofile.Recon {
		note := scanprofile.Describe([]string{"VulnerabilityScan", "DirScan"})
		if note != "" {
			task.PolicyWarnings = append(task.PolicyWarnings, note)
		}
	}
	insertId, err := s.taskRepo.Insert(ctx, task)
	if err != nil {
		return "", err
	}
	go func() {
		_, err = s.CreateTaskScan(context.Background(), *task, insertId, false)
		if err != nil {
			logger.Error(fmt.Sprintf("CreateTaskScan %v", err))
		}
	}()
	hex, err := primitive.ObjectIDFromHex(insertId)
	if err != nil {
		return "", err
	}
	return hex.Hex(), nil
}

func (s *service) CreateTaskScan(ctx context.Context, task models.Task, id string, stopToStart bool) (int64, error) {
	return s.createScan(ctx, task, id, stopToStart, false)
}

// CreateTaskScanResume 继续跑：队首 + 跳过新任务配额（磁盘/内存闸仍然生效）。
func (s *service) CreateTaskScanResume(ctx context.Context, task models.Task, id string) (int64, error) {
	return s.createScan(ctx, task, id, true, true)
}

// rejectTask 把「入队被拒」的任务标成失败：任务文档在调用 createScan 之前就建好了，
// 如果只 return 错误，库里会留下一条 status=0 的僵尸任务，永远等不到执行
// （2026-12-04 实测：前缀上限拒绝入队后积了 30+ 条 status=0，最老的挂了 5 小时）。
func (s *service) rejectTask(ctx context.Context, task models.Task, reason string) {
	if task.ID.IsZero() || s.taskRepo == nil {
		return
	}
	set := bson.M{
		"status":     constants.TaskStatusFailed,
		"endTime":    helper.GetNowTimeString(),
		"failReason": reason,
		"failCode":   "queueRejected",
	}
	if mongodb.DB != nil {
		set = taskstats.Merge(set, taskstats.Freeze(ctx, task.Name))
	}
	if err := s.taskRepo.UpdateOne(ctx, bson.M{"_id": task.ID}, bson.M{"$set": set}); err != nil {
		logger.Warn(fmt.Sprintf("rejectTask update %s failed: %v", task.ID.Hex(), err))
		return
	}
	taskstats.NotifyTerminal(task.Name, set)
}
func (s *service) createScan(ctx context.Context, task models.Task, id string, stopToStart bool, resume bool) (int64, error) {
	logger.Info(fmt.Sprintf("CreateTaskScan task:%v %v resume=%v", id, task.Name, resume))
	task.ID, _ = primitive.ObjectIDFromHex(id)
	if err := diskguard.Check("/"); err != nil {
		logger.Warn(fmt.Sprintf("CreateTaskScan rejected task %s: %v", id, err))
		if !resume {
			s.rejectTask(ctx, task, err.Error())
		}
		return 0, err
	}
	// 内存闸：2026-11-19 事故中两个 nuclei 并发把主机打到 swap 抖动 4.5 小时；
	// 磁盘闸之外的第二道防线，主机可用内存不足时不再叠加扫描负载。
	if err := memguard.Check(); err != nil {
		logger.Warn(fmt.Sprintf("CreateTaskScan rejected task %s: %v", id, err))
		if !resume {
			s.rejectTask(ctx, task, err.Error())
		}
		return 0, err
	}
	task.IsStart = stopToStart
	if task.AllNode {
		// 选择自动加入后 获取所有节点
		allNode, err := s.nodeService.GetNodeData(ctx, false)
		if err != nil {
			if !resume {
				s.rejectTask(ctx, task, err.Error())
			}
			return 0, err
		}
		var nameMap = make(map[string]struct{})
		for _, n := range task.Node {
			nameMap[n] = struct{}{}
		}
		for _, n := range allNode {
			if _, exists := nameMap[n.Name]; !exists {
				nameMap[n.Name] = struct{}{}
				task.Node = append(task.Node, n.Name)
			}
		}
	}

	// 没解析出任何节点就直接失败，不要静默成功。
	//
	// 2026-11-29 实测：用 API 建任务（allNode=true、node 为空）时，如果这一刻没拿到节点列表，
	// 下面的派发循环根本不会执行，函数却照样返回 nil 并打一条 "CreateTaskScan success" ——
	// 任务留在库里 status=0，界面上看着「建好了」，实际上从来没进过任何队列。
	// 这类「假成功」比报错难查得多，所以在这里直接返回错误，让创建接口把原因说出来。
	if len(task.Node) == 0 {
		err := fmt.Errorf("没有可用节点，任务未派发：allNode=%v node=%v（请检查节点是否在线）", task.AllNode, task.Node)
		if !resume {
			s.rejectTask(ctx, task, err.Error())
		}
		return 0, err
	}

	// 如果是暂停之后再开始的，则不需要删除缓存和填入目标
	if !stopToStart {
		// 删除缓存
		err := s.taskRepo.ClearTaskCache(ctx, id)
		if err != nil {
			if !resume {
				s.rejectTask(ctx, task, err.Error())
			}
			return 0, err
		}
		// 生成原始target
		targets, err := helper.GetTargetList(task.Target, task.Ignore)
		if err != nil {
			if !resume {
				s.rejectTask(ctx, task, err.Error())
			}
			return 0, err
		}
		err = s.taskRepo.PushTaskInfoList(ctx, id, targets)
		if err != nil {
			if !resume {
				s.rejectTask(ctx, task, err.Error())
			}
			return 0, err
		}
	}
	template, err := s.GetScanTemplate(ctx, &task)
	if err != nil {
		if !resume {
			s.rejectTask(ctx, task, err.Error())
		}
		return 0, err
	}
	// 背压：节点一次只跑一个任务，队列堆太深只会让后面的任务一直「排队中」。
	// 2026-11-20 实测：某个 MCP key 每分钟建 3-4 个任务并立即 start，
	// 队列瞬间堆到 16 个，真实任务永远排不上。这里直接拒绝而不是静默排队。
	// 单节点排队上限：默认 5（节点一次跑 1~2 个任务，堆太深会让后面的永远等）。
	// 批量派发场景（外部集成一次推很多）可用 TASK_QUEUE_MAX_PER_NODE 调高。
	maxQueuedPerNode := 5
	if v := strings.TrimSpace(os.Getenv("TASK_QUEUE_MAX_PER_NODE")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 && n <= 50 {
			maxQueuedPerNode = n
		}
	}
	// 同名前缀公平性：外部集成批量派发会霸占整个队列，真实任务永远排不上
	// （2026-11-20 实测：huntdeck-* 占满三台节点队列，手动建的 smoke 任务等半小时）。
	// 限制「同一前缀在单节点排队数」，超了就拒绝这一批。
	maxPerPrefix := 3
	if v := strings.TrimSpace(os.Getenv("TASK_QUEUE_MAX_PER_PREFIX")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 && n <= 50 {
			maxPerPrefix = n
		}
	}
	namePrefix := ""
	if i := strings.Index(task.Name, "-"); i > 0 {
		namePrefix = task.Name[:i+1]
	}

	// 容器内存压力：节点容器被 cgroup 限住时会被压死（心跳停、任务卡住）。
	// 宿主 memNum 看不出来（实测宿主 24% / 容器 82%），所以按节点的 containerMem 判断：
	// 已接近上限且还在跑任务，就不要再往里塞（2026-11-20）。
	const containerMemLimit = 90.0
	nodeMem := map[string]float64{}
	nodeRunning := map[string]float64{}
	if nodes, nerr := s.nodeService.GetNodeData(ctx, false); nerr == nil {
		for _, nd := range nodes {
			nodeMem[nd.Name] = nd.ContainerMem
			if v, perr := strconv.ParseFloat(nd.Running, 64); perr == nil {
				nodeRunning[nd.Name] = v
			}
		}
	}

	pushed := 0
	var lastPushErr error
	for _, n := range task.Node {
		// 「继续跑」不是新增负载：它本来就该在这台节点上，跳过配额检查直接插队首。
		if resume {
			template.Target = ""
			if lerr := s.taskRepo.LPushNodeTask(ctx, n, template); lerr != nil {
				logger.Error(fmt.Sprintf("CreateTaskScan resume task:%v error:%v", n, lerr))
				lastPushErr = lerr
				continue
			}
			pushed++
			continue
		}
		// 同前缀占用检查（见上）：队列里已有 maxPerPrefix 个同前缀任务就拒绝
		if namePrefix != "" {
			if same, cerr := s.taskRepo.CountQueuedByPrefix(ctx, n, namePrefix); cerr == nil && same >= maxPerPrefix {
				s.rejectTask(ctx, task, fmt.Sprintf("节点 %s 队列同前缀已排满（上限 %d）", n, maxPerPrefix))
				noteReject(RejectPrefix, n, task.Name, fmt.Sprintf("同前缀已排队 %d 个", same))
				return 0, fmt.Errorf("节点 %s 队列里已有 %d 个「%s*」任务（上限 %d），为避免单一来源占满队列，请稍后再提交或换节点", n, same, namePrefix, maxPerPrefix)
			}
		}
		if mem := nodeMem[n]; mem >= containerMemLimit && nodeRunning[n] >= 1 {
			s.rejectTask(ctx, task, fmt.Sprintf("节点 %s 容器内存 %.1f%% 接近上限", n, mem))
			noteReject(RejectMemory, n, task.Name, fmt.Sprintf("容器内存 %.1f%%", mem))
			return 0, fmt.Errorf("节点 %s 容器内存已用 %.1f%%（接近上限）且正在执行任务，为避免压死节点本次不派发；可换节点或等当前任务结束", n, mem)
		}
		if q, qerr := s.taskRepo.NodeQueueLen(ctx, n); qerr == nil && q >= int64(maxQueuedPerNode) {
			s.rejectTask(ctx, task, fmt.Sprintf("节点 %s 队列已积压 %d（上限 %d）", n, q, maxQueuedPerNode))
			noteReject(RejectQueue, n, task.Name, fmt.Sprintf("队列 %d", q))
			return 0, fmt.Errorf("节点 %s 队列已积压 %d 个任务（上限 %d），请等待当前任务完成后再提交", n, q, maxQueuedPerNode)
		}
		template.Target = ""
		// 大根域（feeder 慢车道创建，名字以 giant- 开头）插队首。
		//
		// 依据是单位槽位产出：300+ 档实测 243 资产/46 分钟 ≈ 5.3 资产每槽位分钟，
		// 当前主力档位约 1.1。让大活排在 20 条快任务后面等 100 分钟，是纯亏损。
		//
		// 注意：这条路径是**创建时**入队，和 checkNodeTask 的重投路径是两条；
		// 我第一版只改了重投那条，冒烟测试里任务照样排在队尾（2026-12-03 实测）。
		if strings.HasPrefix(task.Name, "giant-") {
			if lerr := s.taskRepo.LPushNodeTask(ctx, n, template); lerr != nil {
				logger.Error(fmt.Sprintf("CreateTaskScan task:%v giant push error:%v", n, lerr))
				lastPushErr = lerr
				continue
			}
			pushed++
			continue
		}
		err := s.taskRepo.RPushNodeTask(ctx, n, template)
		if err != nil {
			logger.Error(fmt.Sprintf("CreateTaskScan task:%v error:%v", n, err))
			lastPushErr = err
			continue
		}
		pushed++
	}
	if pushed == 0 {
		if lastPushErr == nil {
			lastPushErr = errors.New("所有节点入队失败")
		}
		err := fmt.Errorf("所有节点入队失败: %w", lastPushErr)
		if !resume {
			s.rejectTask(ctx, task, err.Error())
		}
		return 0, err
	}
	logger.Info(fmt.Sprintf("CreateTaskScan task:%v success", task.ID.Hex()))
	return 0, nil
}

func (s *service) GetScanTemplate(ctx context.Context, task *models.Task) (*models.ScanTemplate, error) {
	// 扫描策略消费端：策略的 plugins 收窄各阶段插件清单；任务没填模板时用策略模板兜底
	// （任务已填模板则以任务为准，见 taskpolicy.ApplyToTask 的优先级说明）。
	policyCfg, _ := s.taskPolicyConfig(ctx, task)
	templateID := strings.TrimSpace(task.Template)
	if templateID == "" && policyCfg != nil {
		templateID = strings.TrimSpace(policyCfg.TemplateID)
	}
	if templateID == "" {
		return &models.ScanTemplate{}, fmt.Errorf("task %s has no scan template", task.Name)
	}
	scanTemplate, err := s.taskRepo.FindTemplateByID(ctx, templateID)
	if err != nil {
		return &models.ScanTemplate{}, err
	}
	if scanTemplate == nil {
		// FindTemplateByID 找不到时返回 (nil, nil)；原实现会紧接着解引用 panic，这里改成明确报错。
		return &models.ScanTemplate{}, fmt.Errorf("scan template not found: %s", templateID)
	}
	if policyCfg != nil {
		applied, warnings := taskpolicy.ApplyToTemplate(scanTemplate, *policyCfg)
		for _, w := range warnings {
			logger.Warn(fmt.Sprintf("task policy %s: %s (%s)", task.PolicyID, w.Message, w.Code))
		}
		if len(applied) > 0 {
			logger.Info(fmt.Sprintf("task policy %s applied on template %s: %v", task.PolicyID, templateID, applied))
		}
	}
	if dropped := scanprofile.Apply(scanTemplate, task.ScanProfile); len(dropped) > 0 {
		logger.Info(fmt.Sprintf("task %s scan_profile=recon：跳过 %v", task.Name, dropped))
	}
	if len(scanTemplate.VulList) != 0 {
		if helper.StringInSlice("ed93b8af6b72fe54a60efdb932cf6fbc", scanTemplate.VulnerabilityScan) {
			vulTmp := ""
			if helper.StringInSlice("All Poc", scanTemplate.VulList) {
				vulTmp = "*"
				// 「All Poc」是让扫描端自己遍历模板目录，我们这边的停用标记影响不到它。
				// 不静默：留一条日志，免得有人以为停用了就不跑。
				logger.Info(fmt.Sprintf("task %s 使用 All Poc：模板停用标记对本次扫描不生效（扫描端遍历全部模板）", task.Name))
			} else {
				enabled := scanTemplate.VulList
				if s.pocRepo != nil {
					disabled, derr := s.pocRepo.DisabledTemplateIDs(ctx, scanTemplate.VulList)
					if derr != nil {
						// 查不到停用状态不该让任务失败：按原清单下发，但把异常记下来
						logger.Error(fmt.Sprintf("task %s 读取模板停用状态失败，按原清单下发：%v", task.Name, derr))
					} else if len(disabled) > 0 {
						enabled = make([]string, 0, len(scanTemplate.VulList))
						for _, vul := range scanTemplate.VulList {
							if disabled[vul] {
								continue
							}
							enabled = append(enabled, vul)
						}
						logger.Info(fmt.Sprintf("task %s 剔除 %d 个停用模板（原 %d）", task.Name, len(disabled), len(scanTemplate.VulList)))
					}
				}
				if len(enabled) == 0 {
					// 全被停用：把 nuclei 从漏洞扫描阶段摘掉。
					// 不能「什么都不加」——那等于让插件按默认跑全部模板，与停用意图正相反。
					kept := make([]string, 0, len(scanTemplate.VulnerabilityScan))
					for _, h := range scanTemplate.VulnerabilityScan {
						if h != "ed93b8af6b72fe54a60efdb932cf6fbc" {
							kept = append(kept, h)
						}
					}
					scanTemplate.VulnerabilityScan = kept
					logger.Warn(fmt.Sprintf("task %s 的 VulList 全部模板已停用，本次跳过 nuclei 漏洞扫描", task.Name))
				} else {
					for _, vul := range enabled {
						vulTmp += vul + ".yaml" + ","
					}
					vulTmp = strings.TrimRight(vulTmp, ",")
				}
			}
			if vulTmp == "" {
				// 已在上面摘掉插件；这里直接跳过后面的 -t 追加
				goto afterVulList
			}
			if _, exists := scanTemplate.Parameters.VulnerabilityScan["ed93b8af6b72fe54a60efdb932cf6fbc"]; exists {
				scanTemplate.Parameters.VulnerabilityScan["ed93b8af6b72fe54a60efdb932cf6fbc"] = scanTemplate.Parameters.VulnerabilityScan["ed93b8af6b72fe54a60efdb932cf6fbc"] + " -t " + vulTmp
			} else {
				scanTemplate.Parameters.VulnerabilityScan["ed93b8af6b72fe54a60efdb932cf6fbc"] = "-t " + vulTmp
			}
		}
	}
afterVulList:
	scanTemplate.Parameters, err = s.ParameterParser(ctx, scanTemplate.Parameters)
	if err != nil {
		return &models.ScanTemplate{}, err
	}
	scanTemplate.VulList = []string{}
	scanTemplate.ID = task.ID.Hex()
	scanTemplate.Ignore = task.Ignore
	scanTemplate.Type = task.Type
	scanTemplate.Duplicates = task.Duplicates
	scanTemplate.IsStart = task.IsStart
	scanTemplate.TaskName = task.Name
	return scanTemplate, err
}

// applyTaskPolicy 把策略参数落到待入库的任务上（当前只有扫描模板会随任务持久化）。
// 策略读不到只记日志并返回：建任务不能因为策略被删掉而失败。
func (s *service) applyTaskPolicy(ctx context.Context, task *models.Task) {
	cfg, err := s.taskPolicyConfig(ctx, task)
	if err != nil {
		// 策略被删除/停用：任务按模板默认值继续，但必须留下可见提示
		task.PolicyWarnings = append(task.PolicyWarnings,
			"policy_unavailable: 策略不存在或已停用，本次任务按模板默认值执行")
		return
	}
	if cfg == nil {
		return
	}
	applied, warnings := taskpolicy.ApplyToTask(task, *cfg)
	for _, w := range warnings {
		logger.Warn(fmt.Sprintf("task policy %s: %s (%s)", task.PolicyID, w.Message, w.Code))
		task.PolicyWarnings = append(task.PolicyWarnings, w.Code+": "+w.Message)
	}
	if len(applied) > 0 {
		logger.Info(fmt.Sprintf("task policy %s applied on task %s: %v", task.PolicyID, task.Name, applied))
	}
}

// taskPolicyConfig 读任务上挂的策略参数；未选策略返回 (nil, nil)，调用方按「无策略」处理。
func (s *service) taskPolicyConfig(ctx context.Context, task *models.Task) (*models.ScanPolicyConfig, error) {
	if task == nil || s.policyTasks == nil {
		return nil, nil
	}
	id := strings.TrimSpace(task.PolicyID)
	if id == "" {
		return nil, nil
	}
	cfg, err := s.policyTasks.Config(ctx, id)
	if err != nil {
		logger.Warn(fmt.Sprintf("task policy %s ignored: %v", id, err))
		return nil, err
	}
	return &cfg, nil
}

var placeholderRegex = regexp.MustCompile(`\{(.*?)\}`)

// ParameterParser 解析参数中的字典和端口引用
func (s *service) ParameterParser(ctx context.Context, parameters models.Parameters) (models.Parameters, error) {
	// 1. 获取字典数据
	dictList := make(map[string]string)
	dicts, err := s.dictionaryService.List(ctx)
	if err != nil {
		return models.Parameters{}, err
	}
	for _, dict := range dicts {
		dictList[strings.ToLower(dict.Category+"."+dict.Name)] = dict.ID.Hex()
	}

	// 2. 获取端口数据
	portList := make(map[string]string)
	ports, _, err := s.portsService.Get(ctx, "", 1, 1000)
	if err != nil {
		return models.Parameters{}, err
	}
	for _, port := range ports {
		portList[strings.ToLower(port.Name)] = port.Value
	}

	// 公共处理函数
	processMap := func(m map[string]string) {
		for k, v := range m {
			newValue := placeholderRegex.ReplaceAllStringFunc(v, func(match string) string {
				// match 就是 {dict.xxx} 或 {port.xxx}
				inner := strings.Trim(match, "{}")
				parts := strings.SplitN(inner, ".", 2)
				if len(parts) != 2 {
					return match
				}

				tp := strings.ToLower(parts[0])
				val := strings.ToLower(parts[1])

				switch tp {
				case "dict":
					if real, ok := dictList[val]; ok {
						return real
					}
					logger.Error(fmt.Sprintf("未找到字典参数: %s", val))
				case "port":
					if real, ok := portList[val]; ok {
						return real
					}
					logger.Error(fmt.Sprintf("未找到端口参数: %s", val))
				}
				return match
			})
			m[k] = newValue
		}
	}

	// 3. 自动批量处理所有字段（集中在一个 slice 中，方便以后加字段）
	allMaps := []*map[string]string{
		&parameters.TargetHandler,
		&parameters.SubdomainScan,
		&parameters.SubdomainSecurity,
		&parameters.PortScanPreparation,
		&parameters.PortScan,
		&parameters.PortFingerprint,
		&parameters.AssetMapping,
		&parameters.AssetHandle,
		&parameters.URLScan,
		&parameters.WebCrawler,
		&parameters.URLSecurity,
		&parameters.DirScan,
		&parameters.VulnerabilityScan,
	}

	for _, mp := range allMaps {
		processMap(*mp)
	}

	return parameters, nil
}
