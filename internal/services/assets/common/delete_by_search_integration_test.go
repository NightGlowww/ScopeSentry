//go:build integration

package common

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// issue #258 / #191：按筛选批量删除是破坏性操作，空筛选必须显式确认；
// 非法集合直接拒绝。这里只验证“危险情况一定被挡住”，不做真实删除。
func TestDeleteBySearchGuards(t *testing.T) {
	if mongodb.DB == nil {
		t.Skip("mongo not initialized")
	}
	svc := NewService()

	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/api/assets/common/delete_by_search", nil)
		return c
	}

	t.Run("empty filter requires confirmAll", func(t *testing.T) {
		deleted, err := svc.DeleteBySearch(newCtx(), &models.DeleteBySearchRequest{Index: "DirScanResult"})
		if !errors.Is(err, ErrNeedConfirmAll) {
			t.Fatalf("err = %v, want ErrNeedConfirmAll", err)
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
	})

	t.Run("invalid collection rejected", func(t *testing.T) {
		deleted, err := svc.DeleteBySearch(newCtx(), &models.DeleteBySearchRequest{Index: "not_a_collection", ConfirmAll: true})
		if !errors.Is(err, ErrInvalidCollection) {
			t.Fatalf("err = %v, want ErrInvalidCollection", err)
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
	})

	// 条件写错 ≠ 没条件。2026-11-30 线上探针实测：search=zzz=1（字段名不存在）时 helper 安静返回空 map，
	// 若只按「空筛选需要 confirmAll」判断，调用方传了 confirmAll=true 就会执行 deleteMany({}) ——
	// 一次拼写错误清空整个集合。这里用一条真文档钉住「绝不退化成删全部」。
	t.Run("search that parses to nothing must not delete everything", func(t *testing.T) {
		col := mongodb.DB.Collection("DirScanResult")
		oid := primitive.NewObjectID()
		ctx := context.Background()
		if _, err := col.InsertOne(ctx, bson.M{"_id": oid, "url": "it-guard.example.com/" + oid.Hex(), "taskName": "it-guard"}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		t.Cleanup(func() { _, _ = col.DeleteOne(context.Background(), bson.M{"_id": oid}) })

		deleted, err := svc.DeleteBySearch(newCtx(), &models.DeleteBySearchRequest{
			Index: "DirScanResult", Search: "zzz=1", ConfirmAll: true,
		})
		if err == nil {
			t.Fatal("条件解析不出来时必须拒绝，不能按「清空集合」执行")
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
		n, cerr := col.CountDocuments(ctx, bson.M{"_id": oid})
		if cerr != nil || n != 1 {
			t.Fatalf("筛选没生效却删掉了文档（剩 %d 条, err=%v）", n, cerr)
		}
	})

	t.Run("unknown filter key must not delete everything", func(t *testing.T) {
		deleted, err := svc.DeleteBySearch(newCtx(), &models.DeleteBySearchRequest{
			Index: "DirScanResult", Filter: map[string][]interface{}{"no_such_key": {"x"}}, ConfirmAll: true,
		})
		if err == nil {
			t.Fatal("filter key 不在白名单时必须拒绝，不能退化成删全部")
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
	})
}
