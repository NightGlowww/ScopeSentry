package subdomain

import (
	"context"
	"fmt"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Repository 定义子域名仓库接口
type Repository interface {
	BuildSearchQuery(query map[string]interface{}) (bson.M, error)
	CountDocuments(ctx context.Context, query bson.M) (int64, error)
	FindWithPagination(ctx context.Context, query bson.M, opts *options.FindOptions) ([]models.Subdomain, error)
	// 泛解析治理（2026-11-29）：根域分布、打标、按标签计数
	DistinctRootDomains(ctx context.Context, minCount, limit int64) ([]RootStat, error)
	MarkWildcardTag(ctx context.Context, root string, ips []string, tag string) (int64, error)
	CountTag(ctx context.Context, tag string) (int64, error)
}

type repository struct {
	collection *mongo.Collection
}

// NewRepository 创建子域名仓库实例
func NewRepository() Repository {
	return &repository{
		collection: mongodb.DB.Collection("subdomain"),
	}
}

// BuildSearchQuery 构建搜索查询条件
func (r *repository) BuildSearchQuery(query map[string]interface{}) (bson.M, error) {
	if len(query) == 0 {
		return bson.M{"_id": bson.M{"$exists": true}}, nil
	}

	// 构建查询条件
	searchQuery := bson.M{}
	for key, value := range query {
		searchQuery[key] = value
	}

	return searchQuery, nil
}

// CountDocuments 统计文档数量
func (r *repository) CountDocuments(ctx context.Context, query bson.M) (int64, error) {
	return r.collection.CountDocuments(ctx, query)
}

// FindWithPagination 分页查询文档
func (r *repository) FindWithPagination(ctx context.Context, query bson.M, opts *options.FindOptions) ([]models.Subdomain, error) {
	// 执行查询
	cursor, err := r.collection.Find(ctx, query, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to find documents: %w", err)
	}
	defer cursor.Close(ctx)

	// 解析结果
	var results []models.Subdomain
	if err := cursor.All(ctx, &results); err != nil {
		return nil, fmt.Errorf("failed to decode documents: %w", err)
	}

	return results, nil
}
// RootStat 一个根域及其子域条数（泛解析探测的输入）。
type RootStat struct {
	Root  string `bson:"_id" json:"root"`
	Count int64  `bson:"n" json:"count"`
}

// DistinctRootDomains 按子域条数倒序取根域。
//
// 泛解析探测一次要花两个 DNS 查询，170 万个根域是查不完的；先按条数取头部，
// 因为污染严重的根域正是条数最多的那些（2026-11-29 实测：前 7 个根域占 96%）。
func (r *repository) DistinctRootDomains(ctx context.Context, minCount, limit int64) ([]RootStat, error) {
	if limit <= 0 {
		limit = 100
	}
	cur, err := r.collection.Aggregate(ctx, []bson.M{
		{"$match": bson.M{"rootDomain": bson.M{"$nin": []interface{}{nil, ""}}}},
		{"$group": bson.M{"_id": "$rootDomain", "n": bson.M{"$sum": 1}}},
		{"$match": bson.M{"n": bson.M{"$gte": minCount}}},
		{"$sort": bson.M{"n": -1}},
		{"$limit": limit},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate root domains: %w", err)
	}
	defer cur.Close(ctx)
	var out []RootStat
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("failed to decode root stat: %w", err)
	}
	return out, nil
}

// MarkWildcardTag 给「地址完全落在泛解析落点里」的子域打上 wildcard 标签。
//
// 条件用 $not + $elemMatch + $nin 表达「ip 数组里每个元素都在 ips 里」：
// 真实子域通常还解析到自己的源站地址，地址集不完全一致，不会被误伤。
// 返回匹配到的条数（已经打过标签的也算，便于统计影响面）。
func (r *repository) MarkWildcardTag(ctx context.Context, root string, ips []string, tag string) (int64, error) {
	if root == "" || len(ips) == 0 {
		return 0, nil
	}
	res, err := r.collection.UpdateMany(ctx,
		bson.M{
			"rootDomain": root,
			"ip.0":       bson.M{"$exists": true},
			"ip":         bson.M{"$not": bson.M{"$elemMatch": bson.M{"$nin": ips}}},
		},
		bson.M{"$addToSet": bson.M{"tags": tag}})
	if err != nil {
		return 0, fmt.Errorf("failed to mark wildcard tag: %w", err)
	}
	return res.MatchedCount, nil
}

// CountTag 统计带某个标签的子域条数（汇报影响面用）。
func (r *repository) CountTag(ctx context.Context, tag string) (int64, error) {
	return r.collection.CountDocuments(ctx, bson.M{"tags": tag})
}
