package statistics

import (
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/assets/common"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/assets/statistics"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/asset"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"sync"
)

type Service interface {
	GetStatisticsData(ctx *gin.Context) (*models.StatisticsData, error)
	GetPortStatistics(ctx *gin.Context, req *models.SearchRequest) (*models.PortStatisticsResponse, error)
	GetTitleStatistics(ctx *gin.Context, req *models.SearchRequest) (*models.TitleStatisticsResponse, error)
	GetTypeStatistics(ctx *gin.Context, req *models.SearchRequest) (*models.TypeStatisticsResponse, error)
	GetIconStatistics(ctx *gin.Context, req *models.SearchRequest) (*models.IconStatisticsResponse, error)
	GetAppStatistics(ctx *gin.Context, req *models.SearchRequest) (*models.AppStatisticsResponse, error)
}

type service struct {
	repo         statistics.Repository
	commonRepo   common.Repository
	assetService asset.Service
}

func NewService() Service {
	return &service{
		repo:         statistics.NewRepository(),
		commonRepo:   common.NewRepository(),
		assetService: asset.NewService(),
	}
}

func (s *service) GetStatisticsData(ctx *gin.Context) (*models.StatisticsData, error) {
	var wg sync.WaitGroup
	errs := make([]error, 5)

	// 创建变量来存储每个查询的结果
	var assetCount, subdomainCount, sensitiveCount, urlCount, vulnerabilityCount int64

	// 查询并发执行
	wg.Add(5) // 添加五个任务到WaitGroup

	// 查询资产数量
	go func() {
		defer wg.Done()
		assetCount, errs[0] = s.commonRepo.EstimatedDocumentCount(ctx, "asset")
	}()

	// 查询子域数量
	go func() {
		defer wg.Done()
		subdomainCount, errs[1] = s.commonRepo.EstimatedDocumentCount(ctx, "subdomain")
	}()

	// 查询敏感信息数量
	go func() {
		defer wg.Done()
		sensitiveCount, errs[2] = s.commonRepo.EstimatedDocumentCount(ctx, "SensitiveResult")
	}()

	// 查询URL扫描数量
	go func() {
		defer wg.Done()
		urlCount, errs[3] = s.commonRepo.EstimatedDocumentCount(ctx, "UrlScan")
	}()

	// 查询漏洞数量
	//
	// 这里必须用精确计数，不能用 EstimatedDocumentCount：后者读集合元数据，
	// 删过文档后会滞后。2026-11-26 实测：集合实际 3 条，概览显示 2 条，
	// 而漏洞列表（精确查询）返回 3 条——用户看到的就是「概览和列表对不上」。
	// 漏洞集合规模很小（几十到几百），精确计数的成本可以忽略。
	go func() {
		defer wg.Done()
		vulnerabilityCount, errs[4] = s.commonRepo.CountDocuments(ctx, "vulnerability", nil)
	}()

	// 等待所有 goroutine 完成
	wg.Wait()

	// 如果有错误，返回第一个非 nil 错误
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	// 返回结果
	return &models.StatisticsData{
		AssetCount:         assetCount,
		SubdomainCount:     subdomainCount,
		SensitiveCount:     sensitiveCount,
		UrlCount:           urlCount,
		VulnerabilityCount: vulnerabilityCount,
	}, nil
}

func (s *service) GetPortStatistics(ctx *gin.Context, query *models.SearchRequest) (*models.PortStatisticsResponse, error) {
	query.Index = "asset"
	searchQuery, err := s.assetService.BuildSearchQuery(*query)
	if err != nil {
		return nil, err
	}
	filter := bson.M(searchQuery)

	pipeline := []bson.M{
		{
			"$match": filter,
		},
		{
			"$group": bson.M{
				"_id":    "$port",
				"number": bson.M{"$sum": 1},
			},
		},
		{
			"$match": bson.M{
				"_id": bson.M{"$ne": nil},
			},
		},
		{
			"$sort": bson.M{
				"number": -1,
			},
		},
		{
			"$limit": 200,
		},
	}

	// 返回 *mongo.Cursor
	cursor, err := s.repo.Aggregate(ctx, "asset", pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	// 直接将结果写入结构体切片
	var items []models.PortItem
	if err := cursor.All(ctx, &items); err != nil {
		return nil, err
	}

	return &models.PortStatisticsResponse{
		Port: items,
	}, nil
}

func (s *service) GetTitleStatistics(ctx *gin.Context, req *models.SearchRequest) (*models.TitleStatisticsResponse, error) {
	// 原来整个函数体是注释掉的，直接 return nil, nil ——
	// 前端「标题」面板因此永远空着（2026-11-27 实测：接口 200 但 data=null）。
	// 必须走 BuildSearchQuery：项目作用域（filter.project）要靠它翻译成实际的 Mongo 条件，
	// 手写 $match 拿到的 filter.project 是原始 id 数组，匹配不到任何文档（实测一直空）。
	req.Index = "asset"
	searchQuery, err := s.assetService.BuildSearchQuery(*req)
	if err != nil {
		return nil, err
	}
	filter := bson.M(searchQuery)
	filter["title"] = bson.M{"$nin": []interface{}{nil, ""}}
	pipeline := []bson.M{
		{"$match": filter},
		{"$group": bson.M{"_id": "$title", "number": bson.M{"$sum": 1}}},
		{"$sort": bson.M{"number": -1}},
		{"$limit": 50},
	}
	cursor, err := s.repo.Aggregate(ctx, "asset", pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var rows []struct {
		Value  string `bson:"_id"`
		Number int64  `bson:"number"`
	}
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	items := make([]models.TitleItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, models.TitleItem{Value: r.Value, Number: r.Number})
	}
	return &models.TitleStatisticsResponse{Title: items}, nil
}

func (s *service) GetTypeStatistics(ctx *gin.Context, query *models.SearchRequest) (*models.TypeStatisticsResponse, error) {
	query.Index = "asset"
	searchQuery, err := s.assetService.BuildSearchQuery(*query)
	if err != nil {
		return nil, err
	}
	filter := bson.M(searchQuery)
	pipeline := []bson.M{
		{
			"$match": filter,
		},
		{
			"$group": bson.M{
				"_id":    "$service",
				"number": bson.M{"$sum": 1},
			},
		},
		{
			"$match": bson.M{
				"_id": bson.M{"$ne": nil},
			},
		},
		{
			"$sort": bson.M{
				"number": -1,
			},
		},
	}

	// 返回 *mongo.Cursor
	cursor, err := s.repo.Aggregate(ctx, "asset", pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	// 直接将结果写入结构体切片
	var items []models.TypeItem
	if err := cursor.All(ctx, &items); err != nil {
		return nil, err
	}

	return &models.TypeStatisticsResponse{
		Service: items,
	}, nil
}

func (s *service) GetIconStatistics(ctx *gin.Context, query *models.SearchRequest) (*models.IconStatisticsResponse, error) {
	// 分页参数必须在这里补默认值：$limit 收到 0 会被 Mongo 直接拒（the limit must be positive），
	// 而调用方（MCP 工具、只想看 TopN 的前端面板）通常不会传 pageSize —— 之前这条链路整条 500。
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	pageIndex := query.PageIndex
	if pageIndex <= 0 {
		pageIndex = 1
	}
	skip := (pageIndex - 1) * pageSize
	searchQuery, err := s.assetService.BuildSearchQuery(*query)
	if err != nil {
		return nil, err
	}
	filter := bson.M(searchQuery)
	pipeline := []bson.M{
		{"$match": filter},
		{"$project": bson.M{
			"faviconmmh3": 1,
			"iconcontent": 1,
		}},
		{"$group": bson.M{
			"_id":         "$faviconmmh3",
			"number":      bson.M{"$sum": 1},
			"iconcontent": bson.M{"$first": "$iconcontent"},
		}},
		{"$match": bson.M{
			"$and": []bson.M{
				{"_id": bson.M{"$ne": ""}},
				{"_id": bson.M{"$ne": nil}},
			},
		}},
		{"$sort": bson.M{"number": -1}},
		{"$skip": skip},
		{"$limit": pageSize},
	}

	// 返回 *mongo.Cursor
	cursor, err := s.repo.Aggregate(ctx, "asset", pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	// 直接将结果写入结构体切片
	var items []models.IconItem
	if err := cursor.All(ctx, &items); err != nil {
		return nil, err
	}

	return &models.IconStatisticsResponse{
		Icon: items,
	}, nil
}

func (s *service) GetAppStatistics(ctx *gin.Context, query *models.SearchRequest) (*models.AppStatisticsResponse, error) {
	query.Index = "asset"
	searchQuery, err := s.assetService.BuildSearchQuery(*query)
	if err != nil {
		return nil, err
	}
	filter := bson.M(searchQuery)

	// 定义管道（只处理 technologies）
	pipeline := []bson.M{
		{"$match": filter}, // 基于过滤条件匹配数据
		{"$project": bson.M{
			"technologies": 1, // 只保留必要的字段
		}},
		{"$unwind": "$technologies"}, // 展开 technologies 数组
		{"$group": bson.M{
			"_id":    "$technologies",   // 按技术栈分组
			"number": bson.M{"$sum": 1}, // 统计数量
		}},
		{"$sort": bson.M{"number": -1}}, // 按数量倒序排序
		{
			"$limit": 200,
		},
	}

	// 执行聚合查询
	cursor, err := s.repo.Aggregate(ctx, "asset", pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	// 直接将结果写入结构体切片
	var items []models.AppItem
	if err := cursor.All(ctx, &items); err != nil {
		return nil, err
	}

	// 返回统计结果
	return &models.AppStatisticsResponse{
		Product: items,
	}, nil
}
