package project

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	dbredis "github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	repo "github.com/Autumn-27/ScopeSentry/internal/repositories/project"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/tasksync"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/Autumn-27/ScopeSentry/internal/utils/nodetasks"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/sync/errgroup"
)

// 同步到项目时可被上层的错误（handler 用它把用户输入问题映射成 400）。
var (
	ErrProjectNotFound  = errors.New("project not found")
	ErrProjectNameTaken = errors.New("project name already exists")
	// ErrProjectNameRequired 名称为空。空名字会建出没有标题的项目卡，必须在写库前挡住。
	ErrProjectNameRequired = errors.New("project name is required")
)

type Service interface {
	GetProjectsByTag(ctx *gin.Context) ([]models.TagGroup, error)
	GetTarget(ctx *gin.Context, id string) (string, error)
	GetTargets(ctx context.Context, ids []string) (string, error)

	GetProjectsData(ctx *gin.Context, search string, pageIndex, pageSize int) (models.ProjectListResponse, error)
	GetProjectContent(ctx *gin.Context, id string) (*models.ProjectContentResponse, error)
	// FindByName 按项目名查（项目优先接入时用来判断「已有项目就追加，没有才新建」）
	FindByName(ctx context.Context, name string) (*models.Project, error)
	// FindByID 按项目 ID 查（ingest 传 projectId 时用它回填项目名，否则任务名会变成一串 ObjectID）
	FindByID(ctx context.Context, id string) (*models.Project, error)
	// ListProjectsForBind 返回所有项目的最小集（_id/name/root_domains），用于建任务时自动匹配 bindProject
	ListProjectsForBind(ctx context.Context) ([]models.Project, error)
	AddProject(ctx *gin.Context, p *models.Project) error
	ApplyProjectScope(ctx *gin.Context, p *models.Project) (id string, replaced bool, err error)
	DeleteProjects(ctx *gin.Context, ids []string, delA bool) error
	UpdateProject(ctx *gin.Context, p *models.UpdateProject) error
	UpdateAssetsProject(ctx *gin.Context, id string) error
	SyncTargets(ctx *gin.Context, option, projectID, name, tag string, targets []string) (string, int, error)
	RefreshProjectAssociations(ctx context.Context) error
	// SyncTaskTargets 任务完成后的自动同步（只用 context.Context）
	SyncTaskTargets(ctx context.Context, projectID string, targets []string) (int, error)
}

type service struct {
	projectRepo repo.Repository
	// taskColl 只读用途：给项目卡片补「任务数/最近一次扫描」。
	// 单独拿集合句柄，避免 project 服务去 import task 服务（会造成循环依赖）。
	taskColl *mongo.Collection
}

func NewService() Service {
	return &service{
		projectRepo: repo.NewRepository(),
		taskColl:    mongodb.CollectionOrNil("task"),
	}
}

func (s *service) GetProjectsByTag(ctx *gin.Context) ([]models.TagGroup, error) {
	// 在service层定义需要的字段
	projection := bson.M{
		"_id":  1,
		"name": 1,
		"tag":  1,
	}

	projects, err := s.projectRepo.GetProjectsByTag(ctx, projection)
	if err != nil {
		return nil, err
	}

	// 按tag分组
	tagMap := make(map[string][]models.TagProject)
	for _, p := range projects {
		tagProject := models.TagProject{
			Value: p.ID.Hex(),
			Label: p.Name,
		}
		tagMap[p.Tag] = append(tagMap[p.Tag], tagProject)
	}

	// 转换为响应格式并按tag排序
	var result []models.TagGroup
	for tag, projects := range tagMap {
		tagGroup := models.TagGroup{
			Label:    tag,
			Value:    "",
			Children: projects,
		}
		result = append(result, tagGroup)
	}

	// 按tag排序
	sort.Slice(result, func(i, j int) bool {
		return result[i].Label < result[j].Label
	})

	return result, nil
}

func (s *service) GetTarget(ctx *gin.Context, id string) (string, error) {
	return s.projectRepo.GetTarget(ctx, id)
}

func (s *service) GetTargets(ctx context.Context, ids []string) (string, error) {
	return s.projectRepo.GetTargets(ctx, ids)
}

func (s *service) GetProjectsData(ctx *gin.Context, search string, pageIndex, pageSize int) (models.ProjectListResponse, error) {
	// tag 聚合统计
	tagCounts, err := s.projectRepo.AggregateTagCounts(ctx, search)
	if err != nil {
		return models.ProjectListResponse{}, err
	}
	// 计算 All 总数
	all := 0
	for _, v := range tagCounts {
		all += v
	}
	tagCounts["All"] = all

	result := make(map[string][]models.ProjectBrief)
	var mu sync.Mutex
	base := ctx.Request.Context()
	g, _ := errgroup.WithContext(base)
	for tag := range tagCounts {
		t := tag
		g.Go(func() error {
			items, err := s.projectRepo.ListProjectsByTag(ctx, search, t, pageIndex, pageSize)
			if err != nil {
				return err
			}
			mu.Lock()
			result[t] = items
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return models.ProjectListResponse{}, err
	}
	s.fillTaskStats(ctx.Request.Context(), result)
	return models.ProjectListResponse{Result: result, Tag: tagCounts}, nil
}

// fillTaskStats 给项目卡片补任务维度：任务总数 / 运行中 / 最近一次时间与状态。
//
// 一次 aggregate 搞定所有项目，避免每张卡片查一次库（项目多时是 N+1）。
// 归属看 bindProject —— 那是「任务是为哪个项目跑的」，不是 task.project（资产归属）。
// 运行中计数遵循 AGENTS.md §3.1：Redis node:*:runningTasks 为唯一权威源，
// 与项目的 bindProject 任务求交集并排除 stoppedByUser=true 与终态（status=3/4）。
func (s *service) fillTaskStats(ctx context.Context, result map[string][]models.ProjectBrief) {
	if s.taskColl == nil {
		return
	}
	ids := make([]string, 0, 32)
	seen := map[string]bool{}
	for _, list := range result {
		for _, p := range list {
			if p.ID != "" && !seen[p.ID] {
				seen[p.ID] = true
				ids = append(ids, p.ID)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	hasRedis := dbredis.Client != nil
	var runningIDs []string
	if hasRedis {
		runningIDs = nodetasks.AllRunningIDs(ctx, dbredis.Client)
	}
	runningOIDs, runningSet := parseRunningObjectIDs(runningIDs)
	cur, err := s.taskColl.Aggregate(ctx, buildTaskStatsPipeline(ids, runningOIDs, hasRedis))
	if err != nil {
		logger.Error("fillTaskStats aggregate: " + err.Error())
		return
	}
	type row struct {
		ID          string             `bson:"_id"`
		Count       int                `bson:"count"`
		Running     int                `bson:"running"`
		LastID      primitive.ObjectID `bson:"lastID"`
		LastAt      string             `bson:"lastAt"`
		LastStatus  int                `bson:"lastStatus"`
		LastStopped bool               `bson:"lastStopped"`
	}
	var rows []row
	if err := cur.All(ctx, &rows); err != nil {
		logger.Error("fillTaskStats decode: " + err.Error())
		return
	}
	stats := make(map[string]row, len(rows))
	for _, r := range rows {
		r.LastStatus = effectiveLastTaskStatus(r.LastID, r.LastStatus, r.LastStopped, runningSet)
		stats[r.ID] = r
	}
	for tag, list := range result {
		for i := range list {
			if st, ok := stats[list[i].ID]; ok {
				list[i].TaskCount = st.Count
				list[i].RunningTasks = st.Running
				list[i].LastTaskAt = st.LastAt
				list[i].LastTaskStatus = st.LastStatus
			}
		}
		result[tag] = list
	}
}

func parseRunningObjectIDs(ids []string) ([]primitive.ObjectID, map[primitive.ObjectID]struct{}) {
	if len(ids) == 0 {
		return nil, nil
	}
	oids := make([]primitive.ObjectID, 0, len(ids))
	set := make(map[primitive.ObjectID]struct{}, len(ids))
	for _, raw := range ids {
		oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		if _, dup := set[oid]; dup {
			continue
		}
		set[oid] = struct{}{}
		oids = append(oids, oid)
	}
	return oids, set
}

func buildTaskStatsPipeline(ids []string, runningOIDs []primitive.ObjectID, hasRedis bool) []bson.M {
	var runningExpr bson.M
	if hasRedis {
		if len(runningOIDs) > 0 {
			runningExpr = bson.M{"$sum": bson.M{"$cond": []interface{}{
				bson.M{"$and": []interface{}{
					bson.M{"$in": []interface{}{"$_id", runningOIDs}},
					bson.M{"$ne": []interface{}{"$stoppedByUser", true}},
					bson.M{"$ne": []interface{}{"$status", constants.TaskStatusFinished}},
					bson.M{"$ne": []interface{}{"$status", constants.TaskStatusFailed}},
				}},
				1,
				0,
			}}}
		} else {
			// Redis 可用但节点运行集合为空时，禁止与 Mongo status=1 做并集或回退。
			runningExpr = bson.M{"$sum": 0}
		}
	} else {
		runningExpr = bson.M{"$sum": bson.M{"$cond": []interface{}{
			bson.M{"$and": []interface{}{
				bson.M{"$eq": []interface{}{"$status", constants.TaskStatusRunning}},
				bson.M{"$ne": []interface{}{"$stoppedByUser", true}},
			}},
			1,
			0,
		}}}
	}
	return []bson.M{
		{"$match": bson.M{"bindProject": bson.M{"$in": ids}}},
		{"$sort": bson.M{"creatTime": -1}},
		{"$group": bson.M{
			"_id":         "$bindProject",
			"count":       bson.M{"$sum": 1},
			"running":     runningExpr,
			"lastID":      bson.M{"$first": "$_id"},
			"lastAt":      bson.M{"$first": "$creatTime"},
			"lastStatus":  bson.M{"$first": "$status"},
			"lastStopped": bson.M{"$first": "$stoppedByUser"},
		}},
	}
}

func effectiveLastTaskStatus(lastID primitive.ObjectID, status int, stoppedByUser bool, runningSet map[primitive.ObjectID]struct{}) int {
	if stoppedByUser {
		if status != constants.TaskStatusFinished && status != constants.TaskStatusFailed {
			return constants.TaskStatusPaused
		}
		return status
	}
	if status == constants.TaskStatusPending && len(runningSet) > 0 {
		if _, ok := runningSet[lastID]; ok {
			return constants.TaskStatusRunning
		}
	}
	return status
}

// ListProjectsForBind 返回所有项目的最小集（_id/name/root_domains），用于自动绑定扫描任务。
func (s *service) ListProjectsForBind(ctx context.Context) ([]models.Project, error) {
	if s == nil || s.projectRepo == nil {
		return nil, nil
	}
	return s.projectRepo.GetProjectsByTag(ctx, bson.M{"_id": 1, "name": 1, "root_domains": 1})
}

// FindByName 按项目名精确查；不存在返回 (nil, nil)，交给调用方决定新建。
func (s *service) FindByName(ctx context.Context, name string) (*models.Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	return s.projectRepo.FindByName(ctx, name)
}

// FindByID 按 ID 查项目；不存在返回 (nil, nil)。
func (s *service) FindByID(ctx context.Context, id string) (*models.Project, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, nil
	}
	return s.projectRepo.FindByID(ctx, id)
}

func (s *service) GetProjectContent(ctx *gin.Context, id string) (*models.ProjectContentResponse, error) {
	p, err := s.projectRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, nil
	}
	target, err := s.projectRepo.GetTarget(ctx, id)
	if err != nil {
		return nil, err
	}
	resp := &models.ProjectContentResponse{
		Name:           p.Name,
		Tag:            p.Tag,
		Target:         target,
		Node:           p.Node,
		Logo:           p.Logo,
		ScheduledTasks: p.ScheduledTasks,
		Hour:           p.Hour,
		AllNode:        p.AllNode,
		Duplicates:     p.Duplicates,
		Template:       p.Template,
		Ignore:         p.Ignore,
	}
	return resp, nil
}

func projectScopeEmpty(target, ignore string) bool {
	if strings.TrimSpace(target) == "" {
		return true
	}
	list, err := helper.GetTargetList(target, ignore)
	if err != nil || len(list) == 0 {
		return true
	}
	return false
}

func (s *service) ApplyProjectScope(ctx *gin.Context, p *models.Project) (string, bool, error) {
	if p == nil || p.Name == "" {
		return "", false, fmt.Errorf("name 和 target 不能为空")
	}
	existing, err := s.projectRepo.FindByName(ctx, p.Name)
	if err != nil {
		return "", false, err
	}
	ignore := p.Ignore
	if existing != nil {
		ignore = existing.Ignore
	}
	if projectScopeEmpty(p.Target, ignore) {
		return "", false, fmt.Errorf("资产范围不能为空")
	}
	if existing == nil {
		if err := s.AddProject(ctx, p); err != nil {
			return "", false, err
		}
		created, err := s.projectRepo.FindByName(ctx, p.Name)
		if err != nil {
			return "", false, err
		}
		if created == nil {
			return "", false, fmt.Errorf("创建项目失败")
		}
		return created.ID.Hex(), false, nil
	}
	updated := &models.UpdateProject{
		ID:             existing.ID.Hex(),
		Name:           existing.Name,
		Tag:            existing.Tag,
		Logo:           existing.Logo,
		Target:         p.Target,
		ScheduledTasks: existing.ScheduledTasks,
		Hour:           existing.Hour,
		AllNode:        existing.AllNode,
		Node:           existing.Node,
		Duplicates:     existing.Duplicates,
		Ignore:         existing.Ignore,
		Template:       existing.Template,
		Tp:             existing.Tp,
		RootDomains:    existing.RootDomains,
		AssetCount:     existing.AssetCount,
	}
	if err := s.UpdateProject(ctx, updated); err != nil {
		return "", false, err
	}
	return existing.ID.Hex(), true, nil
}

func (s *service) AddProject(ctx *gin.Context, p *models.Project) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return ErrProjectNameRequired
	}
	// 名称唯一
	exists, err := s.projectRepo.ExistsByName(ctx, p.Name)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("name already exists")
	}
	p.Tp = "project"
	p.Target = strings.TrimSpace(p.Target)
	targetList, err := helper.GetTargetList(p.Target, p.Ignore)
	if err != nil {
		return err
	}
	rootDomains := BuildRootDomains(targetList)
	p.RootDomains = rootDomains
	rawTarget := p.Target
	p.Target = ""
	projectId, err := s.projectRepo.InsertProject(ctx, p)
	if err != nil {
		return err
	}
	err = s.projectRepo.UpsertProjectTarget(ctx, projectId, rawTarget)
	if err != nil {
		return err
	}
	go func() {
		err = s.projectRepo.UpdateAssetsProject(context.Background(), rootDomains, projectId, false)
		if err != nil {
			logger.Error(err.Error())
		}
		if err := s.recalcAssetCount(context.Background(), projectId); err != nil {
			logger.Error(err.Error())
		}
	}()
	//id, err := s.projectRepo.InsertProject(ctx, p)
	//if err != nil {
	//	return err
	//}
	//if err := s.projectRepo.UpsertProjectTarget(ctx, id, p.Target); err != nil {
	//	return err
	//}
	// 调度
	//if p.ScheduledTasks {
	//	if err := s.projectRepo.CreateOrUpdateProjectSchedule(ctx, id, p.Hour, true, p.Name); err != nil {
	//		return err
	//	}
	//}
	// runNow 可后续接入任务系统
	return nil
}

func (s *service) UpdateProject(ctx *gin.Context, p *models.UpdateProject) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return ErrProjectNameRequired
	}
	p.Tp = "project"
	p.Target = strings.TrimSpace(p.Target)
	targetList, err := helper.GetTargetList(p.Target, p.Ignore)
	if err != nil {
		return err
	}
	rootDomains := BuildRootDomains(targetList)
	p.RootDomains = rootDomains
	rawTarget := p.Target
	p.Target = ""
	if err := s.projectRepo.UpdateProject(ctx, p); err != nil {
		// 项目不存在时不要再往下走：以前 repo 吞掉 MatchedCount=0，service 会继续
		// UpsertProjectTarget 并起 goroutine 重算资产数（对着一个不存在的项目）。
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrProjectNotFound
		}
		return err
	}

	if err = s.projectRepo.UpsertProjectTarget(ctx, p.ID, rawTarget); err != nil {
		return err
	}
	go func() {
		err = s.projectRepo.UpdateAssetsProject(context.Background(), rootDomains, p.ID, true)
		if err != nil {
			logger.Error(err.Error())
		}
		if err := s.recalcAssetCount(context.Background(), p.ID); err != nil {
			logger.Error(err.Error())
		}
	}()
	return nil
}

func (s *service) DeleteProjects(ctx *gin.Context, ids []string, delA bool) error {

	// 删除项目
	if err := s.projectRepo.DeleteProjects(ctx, ids); err != nil {
		return err
	}
	if err := s.projectRepo.DeleteProjectTargets(ctx, ids); err != nil {
		return err
	}
	if delA {
		go func() {
			s.projectRepo.DeleteProjectAsset(context.Background(), ids)
		}()
	} else {
		// 保留资产时把 project 字段清空：否则资产会指向一个已删除的项目（幽灵归属）
		if err := s.projectRepo.UnsetProjectAssets(ctx, ids); err != nil {
			return err
		}
	}
	return nil
}

func (s *service) UpdateAssetsProject(ctx *gin.Context, id string) error {
	// 获取项目信息
	project, err := s.projectRepo.FindByID(ctx.Request.Context(), id)
	if err != nil {
		return fmt.Errorf("failed to find project: %w", err)
	}
	if project == nil {
		return fmt.Errorf("project not found")
	}

	// 获取项目目标
	target, err := s.projectRepo.GetTarget(ctx.Request.Context(), id)
	if err != nil {
		return fmt.Errorf("failed to get project target: %w", err)
	}

	// 解析目标获取根域名列表
	targetList, err := helper.GetTargetList(target, project.Ignore)
	if err != nil {
		return fmt.Errorf("failed to parse target list: %w", err)
	}

	rootDomains := BuildRootDomains(targetList)

	// 更新资产项目关联
	err = s.projectRepo.UpdateAssetsProject(ctx.Request.Context(), rootDomains, id, true)
	if err != nil {
		return fmt.Errorf("failed to update assets project: %w", err)
	}

	return s.recalcAssetCount(ctx.Request.Context(), id)
}

// SyncTargets 把一批扫描目标同步到项目，并立即重算项目与资产的关联。
//
// 对应前端任务列表的"同步到项目"按钮（issue #317：前端调用 POST /api/task/sync，
// 但后端没有该路由，按钮必然 404）。两种模式：
//   - existing：把目标并入指定项目已有 target，去重后保存并重算资产；
//   - new：以 name/tag 新建项目，写入目标后重算资产。
//
// 返回项目 ID 与真正新增的目标数量。
func (s *service) SyncTargets(ctx *gin.Context, option, projectID, name, tag string, targets []string) (string, int, error) {
	if len(targets) == 0 {
		return "", 0, fmt.Errorf("任务目标为空，无法同步到项目")
	}

	switch strings.TrimSpace(option) {
	case tasksync.OptionExisting:
		existing, err := s.projectRepo.FindByID(ctx.Request.Context(), projectID)
		if err != nil {
			return "", 0, err
		}
		if existing == nil {
			return "", 0, fmt.Errorf("项目不存在: %w", ErrProjectNotFound)
		}

		current, err := s.projectRepo.GetTarget(ctx.Request.Context(), projectID)
		if err != nil {
			if !errors.Is(err, mongo.ErrNoDocuments) {
				return "", 0, err
			}
			// 老项目可能还没有 ProjectTargetData 记录，按空目标处理
			current = ""
		}

		merged := tasksync.MergeExisting(current, targets)
		updated := &models.UpdateProject{
			ID:             existing.ID.Hex(),
			Name:           existing.Name,
			Tag:            existing.Tag,
			Logo:           existing.Logo,
			Target:         strings.Join(merged, "\n"),
			ScheduledTasks: existing.ScheduledTasks,
			Hour:           existing.Hour,
			AllNode:        existing.AllNode,
			Node:           existing.Node,
			Duplicates:     existing.Duplicates,
			Ignore:         existing.Ignore,
			Template:       existing.Template,
			Tp:             existing.Tp,
			RootDomains:    existing.RootDomains,
			AssetCount:     existing.AssetCount,
		}
		if err := s.UpdateProject(ctx, updated); err != nil {
			return "", 0, err
		}
		// UpdateProject 里的资产关联是异步的，这里同步再做一次，保证接口返回时结果已生效
		if err := s.UpdateAssetsProject(ctx, projectID); err != nil {
			return "", 0, err
		}
		return projectID, tasksync.CountNew(current, targets), nil

	case tasksync.OptionNew:
		projectName := strings.TrimSpace(name)
		if projectName == "" {
			return "", 0, fmt.Errorf("项目名称不能为空")
		}
		exists, err := s.projectRepo.ExistsByName(ctx, projectName)
		if err != nil {
			return "", 0, err
		}
		if exists {
			return "", 0, fmt.Errorf("项目名称已存在: %w", ErrProjectNameTaken)
		}

		p := &models.Project{
			Name:   projectName,
			Tag:    strings.TrimSpace(tag),
			Target: strings.Join(targets, "\n"),
		}
		if err := s.AddProject(ctx, p); err != nil {
			return "", 0, err
		}
		created, err := s.projectRepo.FindByName(ctx.Request.Context(), projectName)
		if err != nil {
			return "", 0, err
		}
		if created == nil {
			return "", 0, fmt.Errorf("创建项目失败")
		}
		id := created.ID.Hex()
		if err := s.UpdateAssetsProject(ctx, id); err != nil {
			return "", 0, err
		}
		return id, len(targets), nil

	default:
		return "", 0, fmt.Errorf("不支持的同步方式: %q", option)
	}
}

// recalcAssetCount 重新统计项目的资产总数并写回 AssetCount 字段。
func (s *service) recalcAssetCount(ctx context.Context, projectID string) error {
	count, err := s.projectRepo.CountProjectAssets(ctx, projectID)
	if err != nil {
		return err
	}
	return s.projectRepo.SetAssetCount(ctx, projectID, count)
}

// RefreshProjectAssociations 重新盖章所有项目的资产关联并回填 AssetCount。
//
// 背景(见 issue #338):扫描结果入库不携带 project 字段,资产关联只在项目
// 增/改时通过 UpdateAssetsProject 回填,任务结束后无人触发——导致 MCP/API
// 按项目过滤(list_assets filter[project])拿不到数据、AssetCount 恒 0。
// 本方法在任务结束事件处调用作为自愈:对每个项目执行 add/remove 两个方向
// 的盖章,再统计回填。幂等,可重复调用。
func (s *service) RefreshProjectAssociations(ctx context.Context) error {
	projects, err := s.projectRepo.GetProjectsByTag(ctx, bson.M{"_id": 1, "root_domains": 1, "AssetCount": 1})
	if err != nil {
		return err
	}
	for _, p := range projects {
		id := p.ID.Hex()
		if err := s.projectRepo.UpdateAssetsProject(ctx, p.RootDomains, id, true); err != nil {
			logger.Error(fmt.Sprintf("refresh project %s association failed: %v", id, err))
			continue
		}
		if err := s.recalcAssetCount(ctx, id); err != nil {
			logger.Error(fmt.Sprintf("refresh project %s recalc count failed: %v", id, err))
		}
	}
	return nil
}
