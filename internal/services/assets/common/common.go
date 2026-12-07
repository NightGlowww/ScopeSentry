package common

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/services/assets/asset"

	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/assets/common"
	commonrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/common"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"github.com/Autumn-27/ScopeSentry/internal/utils/random"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.uber.org/zap"
)

var (
	validCollections = []string{
		"asset", "DirScanResult", "SensitiveResult", "SubdomainTakerResult",
		"UrlScan", "crawler", "subdomain", "vulnerability", "PageMonitoring",
		"app", "RootDomain", "mp", "IPAsset",
	}
)

// Service 定义通用服务接口
type Service interface {
	DeleteData(ctx *gin.Context, req *models.DeleteRequest) error
	// DeleteDataCount 与 DeleteData 同一条路径，额外返回真实删除条数。
	// 只回 error 的话，调用方分不清「删了 1 条」和「参数里 100 条只有 3 条存在」——
	// MCP 的 delete_assets 需要这个数才能如实回报（2026-11-30）。
	DeleteDataCount(ctx *gin.Context, req *models.DeleteRequest) (int64, error)
	AddTag(ctx *gin.Context, req *models.TagRequest) error
	DeleteTag(ctx *gin.Context, req *models.TagRequest) error
	UpdateStatus(ctx *gin.Context, req *models.StatusRequest) error
	TotalData(ctx context.Context, req *models.SearchRequest) (int64, error)
	DeleteBySearch(ctx *gin.Context, req *models.DeleteBySearchRequest) (int64, error)
}

type service struct {
	repo         common.Repository
	assetService asset.Service
	commonRepo   commonrepo.Repository
}

// NewService 创建新的service实例
func NewService() Service {
	return &service{
		repo:         common.NewRepository(),
		assetService: asset.NewService(),
		commonRepo:   commonrepo.NewRepository(),
	}
}

// DeleteData 删除数据（REST 面用：只要 ok/err）
func (s *service) DeleteData(ctx *gin.Context, req *models.DeleteRequest) error {
	_, err := s.DeleteDataCount(ctx, req)
	return err
}

// DeleteDataCount 删除数据并回报真实删除条数（MCP 面用）。
func (s *service) DeleteDataCount(ctx *gin.Context, req *models.DeleteRequest) (int64, error) {
	if !isValidCollection(req.Index) {
		return 0, ErrInvalidCollection
	}

	var objIDs []primitive.ObjectID
	for _, id := range req.IDs {
		if id != "" && !strings.HasPrefix(id, "http://") && !strings.HasPrefix(id, "https://") && len(id) > 6 {
			if objID, err := primitive.ObjectIDFromHex(id); err == nil {
				objIDs = append(objIDs, objID)
			}
		}
	}
	var filter bson.M
	if len(objIDs) > 0 {
		filter = bson.M{"_id": bson.M{"$in": objIDs}}
	} else {
		return 0, ErrNoValidIDs
	}
	var vulHashesToDelete []string
	if req.Index == "vulnerability" {
		var vulnerabilities []models.Vulnerability
		err := s.repo.Find(context.Background(), req.Index, filter, -1, []string{"hash"}, &vulnerabilities)
		if err != nil {
			return 0, err
		}
		for _, vulnerability := range vulnerabilities {
			if vulnerability.Hash != "" {
				vulHashesToDelete = append(vulHashesToDelete, vulnerability.Hash)
			}
		}
	}

	var bodyHashesToCheck []string
	if req.Index == "asset" {
		var assets []models.Asset
		err := s.repo.Find(context.Background(), req.Index, filter, -1, []string{"bodyhash"}, &assets)
		if err != nil {
			return 0, err
		}
		// 收集所有 bodyhash，去重并过滤空值
		hashMap := make(map[string]bool)
		for _, asset := range assets {
			if asset.ResponseBodyHash != "" {
				hashMap[asset.ResponseBodyHash] = true
			}
		}
		for hash := range hashMap {
			bodyHashesToCheck = append(bodyHashesToCheck, hash)
		}
	}

	filter = bson.M{"_id": bson.M{"$in": objIDs}}

	count, err := s.repo.DeleteMany(ctx.Request.Context(), req.Index, filter)
	if err != nil {
		return 0, err
	}

	if count == 0 {
		return 0, ErrNoDocumentsDeleted
	}

	// 删除漏洞成功后再清理对应的 vulnerabilityDetail，避免主删除失败/0条时误删正文
	if req.Index == "vulnerability" && len(vulHashesToDelete) > 0 {
		go s.deleteVulnerabilityDetails(vulHashesToDelete)
	}

	// 删除资产后，检查并清理不再使用的 HttpBody 数据
	if req.Index == "asset" && len(bodyHashesToCheck) > 0 {
		go s.cleanupUnusedBodyHashes(bodyHashesToCheck)
	}

	return count, nil
}

// AddTag 添加标签
func (s *service) AddTag(ctx *gin.Context, req *models.TagRequest) error {
	if !isValidCollection(req.Type) || req.ID == "" || req.Tag == "" {
		return ErrInvalidRequest
	}

	objID, err := primitive.ObjectIDFromHex(req.ID)
	if err != nil {
		return ErrInvalidID
	}

	doc, err := s.repo.FindOne(ctx.Request.Context(), req.Type, bson.M{"_id": objID})
	if err != nil {
		return err
	}

	if doc.Tags == nil {
		doc.Tags = []string{req.Tag}
	} else {
		doc.Tags = append(doc.Tags, req.Tag)
	}

	return s.repo.UpdateOne(ctx.Request.Context(), req.Type, bson.M{"_id": objID}, bson.M{"$set": bson.M{"tags": doc.Tags}})
}

// DeleteTag 删除标签
func (s *service) DeleteTag(ctx *gin.Context, req *models.TagRequest) error {
	if !isValidCollection(req.Type) || req.ID == "" || req.Tag == "" {
		return ErrInvalidRequest
	}

	objID, err := primitive.ObjectIDFromHex(req.ID)
	if err != nil {
		return ErrInvalidID
	}

	doc, err := s.repo.FindOne(ctx.Request.Context(), req.Type, bson.M{"_id": objID})
	if err != nil {
		return err
	}

	if doc.Tags == nil {
		return nil
	}

	newTags := make([]string, 0)
	for _, tag := range doc.Tags {
		if tag != req.Tag {
			newTags = append(newTags, tag)
		}
	}

	return s.repo.UpdateOne(ctx.Request.Context(), req.Type, bson.M{"_id": objID}, bson.M{"$set": bson.M{"tags": newTags}})
}

// UpdateStatus 更新状态
func (s *service) UpdateStatus(ctx *gin.Context, req *models.StatusRequest) error {
	validTypes := []string{"SensitiveResult", "vulnerability"}
	if !contains(validTypes, req.Type) || req.ID == "" {
		return ErrInvalidRequest
	}

	objID, err := primitive.ObjectIDFromHex(req.ID)
	if err != nil {
		return ErrInvalidID
	}

	return s.repo.UpdateOne(ctx.Request.Context(), req.Type, bson.M{"_id": objID}, bson.M{"$set": bson.M{"status": req.Status}})
}

// TotalData 获取总数
func (s *service) TotalData(ctx context.Context, req *models.SearchRequest) (int64, error) {
	if !isValidCollection(req.Index) {
		return 0, ErrInvalidCollection
	}
	searchQuery, useEstimated, err := s.buildTotalDataQuery(req)
	if err != nil {
		return 0, err
	}
	if useEstimated {
		// 使用estimatedDocumentCount获取估计的文档数量
		return s.repo.EstimatedDocumentCount(ctx, req.Index)
	}
	filter := bson.M(searchQuery)
	return s.repo.CountDocuments(ctx, req.Index, filter)
}

func (s *service) buildTotalDataQuery(req *models.SearchRequest) (map[string]interface{}, bool, error) {
	var searchQuery map[string]interface{}
	var err error
	if req.Index == "asset" {
		searchQuery, err = s.assetService.BuildSearchQuery(*req)
	} else {
		searchQuery, err = helper.GetSearchQuery(*req)
	}
	if err != nil {
		return nil, false, err
	}
	if req.Index == "PageMonitoring" {
		if searchQuery == nil {
			searchQuery = map[string]interface{}{}
		}
		searchQuery["hash"] = map[string]interface{}{"$size": 2}
	}
	if len(searchQuery) == 0 {
		return searchQuery, true, nil
	}
	return searchQuery, false, nil
}

// 辅助函数
func isValidCollection(collection string) bool {
	return contains(validCollections, collection)
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// getSearchQuery 获取搜索查询条件
func getSearchQuery(index string, body io.ReadCloser) (bson.M, error) {
	// TODO: 实现搜索查询条件的解析逻辑
	return bson.M{}, nil
}

// 错误定义
var (
	ErrInvalidCollection  = errors.New("invalid collection")
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidID          = errors.New("invalid id")
	ErrNoValidIDs         = errors.New("no valid ids")
	ErrNoDocumentsDeleted = errors.New("no documents deleted")
	ErrNeedConfirmAll     = errors.New("empty filter requires confirmAll")
	// ErrSearchIgnored 调用方给了 search / filter，但一条条件都没解析出来。
	//
	// 这不是「空筛选」，而是「筛选完全没生效」：字段名写错、filter key 不在白名单、
	// 表达式语法对不上，helper 都会安静地返回空 map。若此时按「空筛选 + confirmAll=true」
	// 放行，执行的其实是 deleteMany({}) —— 一次拼写错误就把整个集合清空。
	// 所以这类情况一律拒绝，且永不退化成「全部」。
	ErrSearchIgnored = errors.New("search expression matched no conditions")
)

// ---------------------------------------------
// 资产去重服务（从 Python 的 do_asset_deduplication/asset_data_dedup 重构）
// ---------------------------------------------

// DedupService 定义资产去重相关接口
type DedupService interface {
	// AssetDataDedup 针对单集合执行去重
	AssetDataDedup(ctx context.Context, collection string, filters bson.M, groups []string, subdomain bool) error
	// DoAssetDeduplication 读取配置并批量触发去重
	DoAssetDeduplication() error
}

type dedupService struct {
	repo commonrepo.Repository
}

func NewDedupService() DedupService {
	return &dedupService{repo: commonrepo.NewRepository()}
}

// DoAssetDeduplication 读取 config.name=deduplication 的配置并按集合执行去重
func (s *dedupService) DoAssetDeduplication() error {
	// 读取 deduplication 配置
	ctx := context.Background()
	cfg, err := s.repo.FindOne(ctx, "config", bson.M{"name": "deduplication"}, nil)
	if err != nil {
		return err
	}

	// 移除不参与判断的字段
	delete(cfg, "_id")
	delete(cfg, "name")
	delete(cfg, "hour")
	delete(cfg, "flag")

	// 预设各集合的 filters 与 groups
	fgk := map[string]struct {
		Filters bson.M
		Groups  []string
	}{
		"DirScanResult":        {Filters: bson.M{}, Groups: []string{"url", "status", "msg"}},
		"SubdomainTakerResult": {Filters: bson.M{}, Groups: []string{"input", "value"}},
		"UrlScan":              {Filters: bson.M{}, Groups: []string{"output"}},
		"crawler":              {Filters: bson.M{}, Groups: []string{"url", "body"}},
		"subdomain":            {Filters: bson.M{}, Groups: []string{"host", "type", "sorted_ip"}},
		"vulnerability":        {Filters: bson.M{}, Groups: []string{"url", "vulnid", "matched"}},
		// PageMonitoring / SensitiveResult 可按需开启
	}

	for key, val := range cfg {
		enabled, ok := val.(bool)
		if !ok || !enabled {
			continue
		}

		switch key {
		case "asset":
			logger.Info("dedup start", zap.String("collection", "asset"))
			// http 资产去重（type != other）
			if err := s.AssetDataDedup(ctx, "asset", bson.M{"type": bson.M{"$ne": "other"}}, []string{"url", "statuscode", "hashes.body_mmh3"}, false); err != nil {
				logger.Error("dedup failed", zap.String("collection", "asset"), zap.Error(err))
				return err
			}
			// other 资产去重（type == other）
			if err := s.AssetDataDedup(ctx, "asset", bson.M{"type": "other"}, []string{"host", "ip", "protocol"}, false); err != nil {
				logger.Error("dedup failed", zap.String("collection", "asset"), zap.Error(err))
				return err
			}
			logger.Info("dedup done", zap.String("collection", "asset"))
		// 下面两类在配置里可以勾，但去重对它们没有安全语义 —— 以前是「静默不做」，
		// 用户勾了以为去重了。现在明确跳过并说明原因（界面同步禁用这两个开关）。
		case "SensitiveResult":
			// 同 (url, sid, match) 的多条记录各自带研判状态 status（未处理/确认/忽略…），
			// 按「保留最新」去重会把这些状态一起丢掉 —— 那是删数据，不是去重。
			logger.Info("dedup skipped",
				zap.String("collection", "SensitiveResult"),
				zap.String("reason", "重复行带研判状态，按最新保留会丢掉研判结果，不在去重范围"))
		case "PageMonitoring":
			// 每个 URL 只有一条文档（content/hash 是数组，按 URL upsert），不存在重复行。
			logger.Info("dedup skipped",
				zap.String("collection", "PageMonitoring"),
				zap.String("reason", "每个 URL 仅一条记录，无重复可去"))
		case "subdomain":
			conf := fgk["subdomain"]
			logger.Info("dedup start", zap.String("collection", "subdomain"))
			if err := s.AssetDataDedup(ctx, "subdomain", conf.Filters, conf.Groups, true); err != nil {
				logger.Error("dedup failed", zap.String("collection", "subdomain"), zap.Error(err))
				return err
			}
			logger.Info("dedup done", zap.String("collection", "subdomain"))
		default:
			if conf, ok := fgk[key]; ok {
				logger.Info("dedup start", zap.String("collection", key))
				if err := s.AssetDataDedup(ctx, key, conf.Filters, conf.Groups, false); err != nil {
					logger.Error("dedup failed", zap.String("collection", key), zap.Error(err))
					return err
				}
				logger.Info("dedup done", zap.String("collection", key))
			}
		}
	}

	return nil
}

// AssetDataDedup 执行与 Python 逻辑一致的聚合去重
func (s *dedupService) AssetDataDedup(ctx context.Context, collection string, filters bson.M, groups []string, subdomain bool) error {
	// 标记批次
	processFlag := random.GenerateString(12)

	// 1) 批量打上 process_flag
	updatedFlagCount, err := s.repo.UpdateMany(ctx, collection, filters, bson.M{"$set": bson.M{"process_flag": processFlag}})
	if err != nil {
		logger.Error("set process_flag failed", zap.String("collection", collection), zap.Error(err))
		return err
	}
	logger.Info("set process_flag", zap.String("collection", collection), zap.Int64("matched", updatedFlagCount))

	// 2) 组合匹配条件（包含 process_flag 与原 filters）
	match := bson.M{"process_flag": processFlag}
	for k, v := range filters {
		match[k] = v
	}

	// 3) 构造 group _id 字段（将键名中的 '.' 去掉）
	idGroup := bson.M{}
	for _, g := range groups {
		cleaned := strings.ReplaceAll(g, ".", "")
		idGroup[cleaned] = "$" + g
	}

	// 4) 管道
	pipeline := mongo.Pipeline{
		bson.D{{Key: "$match", Value: match}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: -1}}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: idGroup},
			{Key: "latestId", Value: bson.D{{Key: "$first", Value: "$_id"}}},
		}}},
		bson.D{{Key: "$project", Value: bson.D{{Key: "_id", Value: 0}, {Key: "latestId", Value: 1}}}},
	}

	if subdomain {
		matchStage := bson.D{{Key: "$match", Value: match}}
		addFieldsStage := bson.D{{Key: "$addFields", Value: bson.M{
			"sorted_ip": bson.M{
				"$sortArray": bson.M{"input": "$ip", "sortBy": 1},
			},
		}}}
		sortStage := bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: -1}}}}
		groupStage := bson.D{{Key: "$group", Value: bson.M{"_id": idGroup, "latestId": bson.M{"$first": "$_id"}}}}
		projectStage := bson.D{{Key: "$project", Value: bson.M{"_id": 0, "latestId": 1}}}
		pipeline = mongo.Pipeline{matchStage, addFieldsStage, sortStage, groupStage, projectStage}
	}

	cur, err := s.repo.Aggregate(ctx, collection, pipeline)
	if err != nil {
		logger.Error("aggregate failed", zap.String("collection", collection), zap.Error(err))
		return err
	}
	defer cur.Close(ctx)

	type latest struct {
		LatestID primitive.ObjectID `bson:"latestId"`
	}
	ids := make([]primitive.ObjectID, 0)
	for cur.Next(ctx) {
		var l latest
		if err := cur.Decode(&l); err != nil {
			return err
		}
		ids = append(ids, l.LatestID)
	}
	if err := cur.Err(); err != nil {
		logger.Error("cursor error", zap.String("collection", collection), zap.Error(err))
		return err
	}

	// 5) 标记最新记录 latest=true
	if len(ids) > 0 {
		setLatestCount, err := s.repo.UpdateMany(ctx, collection, bson.M{"_id": bson.M{"$in": ids}}, bson.M{"$set": bson.M{"latest": true}})
		if err != nil {
			logger.Error("set latest failed", zap.String("collection", collection), zap.Error(err))
			return err
		}
		logger.Info("set latest", zap.String("collection", collection), zap.Int("ids", len(ids)), zap.Int64("modified", setLatestCount))
	}

	// 6) 删除非最新的重复项
	deletedCount, err := s.repo.DeleteMany(ctx, collection, bson.M{"process_flag": processFlag, "latest": bson.M{"$ne": true}})
	if err != nil {
		logger.Error("delete duplicates failed", zap.String("collection", collection), zap.Error(err))
		return err
	}
	logger.Info("delete duplicates", zap.String("collection", collection), zap.Int64("deleted", deletedCount))

	// 7) 清理标记字段
	unsetCount, err := s.repo.UpdateMany(ctx, collection, bson.M{"process_flag": processFlag}, bson.M{"$unset": bson.M{"process_flag": "", "latest": ""}})
	if err != nil {
		logger.Error("unset flags failed", zap.String("collection", collection), zap.Error(err))
		return err
	}
	logger.Info("unset flags", zap.String("collection", collection), zap.Int64("modified", unsetCount))

	return nil
}
