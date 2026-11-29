package resultset

import (
	"context"
	"fmt"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const collection = "result_set"

// Repository 结果集的存取。没有单独的 service：逻辑就是「存一条、按 id 取、列最近几条」，
// 多一层只会有更多地方要同步。
type Repository interface {
	Create(ctx context.Context, rs *models.ResultSet) (string, error)
	GetByID(ctx context.Context, id string) (*models.ResultSet, error)
	List(ctx context.Context, limit int) ([]models.ResultSet, error)
	DeleteByID(ctx context.Context, id string) (bool, error)
}

type repository struct{}

func NewRepository() Repository { return &repository{} }

func (r *repository) Create(ctx context.Context, rs *models.ResultSet) (string, error) {
	doc := bson.M{
		"items":     rs.Items,
		"type":      rs.Type,
		"total":     rs.Total,
		"note":      rs.Note,
		"createdBy": rs.CreatedBy,
		"createdAt": rs.CreatedAt,
	}
	res, err := mongodb.DB.Collection(collection).InsertOne(ctx, doc)
	if err != nil {
		return "", fmt.Errorf("insert result_set: %w", err)
	}
	id, _ := res.InsertedID.(primitive.ObjectID)
	return id.Hex(), nil
}

func (r *repository) GetByID(ctx context.Context, id string) (*models.ResultSet, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, fmt.Errorf("invalid result set id: %w", err)
	}
	var doc struct {
		ItemList  []string           `bson:"items"`
		Type      string             `bson:"type"`
		Total     int                `bson:"total"`
		Note      string             `bson:"note"`
		CreatedBy string             `bson:"createdBy"`
		CreatedAt primitive.DateTime `bson:"createdAt"`
	}
	if err := mongodb.DB.Collection(collection).FindOne(ctx, bson.M{"_id": oid}).Decode(&doc); err != nil {
		return nil, fmt.Errorf("result set not found: %w", err)
	}
	return &models.ResultSet{
		ID:        id,
		Items:     doc.ItemList,
		Type:      doc.Type,
		Total:     doc.Total,
		Note:      doc.Note,
		CreatedBy: doc.CreatedBy,
		CreatedAt: doc.CreatedAt.Time(),
	}, nil
}

func (r *repository) List(ctx context.Context, limit int) ([]models.ResultSet, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(int64(limit))
	cur, err := mongodb.DB.Collection(collection).Find(ctx, bson.M{}, opts)
	if err != nil {
		return nil, fmt.Errorf("list result_set: %w", err)
	}
	defer cur.Close(ctx)
	var docs []struct {
		ID        primitive.ObjectID `bson:"_id"`
		ItemList  []string           `bson:"items"`
		Type      string             `bson:"type"`
		Total     int                `bson:"total"`
		Note      string             `bson:"note"`
		CreatedBy string             `bson:"createdBy"`
		CreatedAt primitive.DateTime `bson:"createdAt"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode result_set: %w", err)
	}
	out := make([]models.ResultSet, 0, len(docs))
	for _, d := range docs {
		out = append(out, models.ResultSet{
			ID: d.ID.Hex(), Type: d.Type, Total: d.Total, Note: d.Note,
			CreatedBy: d.CreatedBy, CreatedAt: d.CreatedAt.Time(),
			// 列表只回元信息：items 可能上千条，列出来会把响应撑爆
		})
	}
	return out, nil
}

func (r *repository) DeleteByID(ctx context.Context, id string) (bool, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return false, fmt.Errorf("invalid result set id: %w", err)
	}
	res, err := mongodb.DB.Collection(collection).DeleteOne(ctx, bson.M{"_id": oid})
	if err != nil {
		return false, fmt.Errorf("delete result_set: %w", err)
	}
	return res.DeletedCount > 0, nil
}
