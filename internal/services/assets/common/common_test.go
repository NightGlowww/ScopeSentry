package common

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	commonrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/assets/common"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type stubCommonRepo struct {
	commonrepo.Repository
	mu              sync.Mutex
	estimatedCalls  []string
	countCalls      []string
	lastCountFilter bson.M
	findHashes      []string
	deleteCalls     []string
	deleteCount     int64
	deleteErr       error
	detailDeleted   chan []string
}

func (m *stubCommonRepo) EstimatedDocumentCount(_ context.Context, collection string) (int64, error) {
	m.mu.Lock()
	m.estimatedCalls = append(m.estimatedCalls, collection)
	m.mu.Unlock()
	return 42, nil
}

func (m *stubCommonRepo) CountDocuments(_ context.Context, collection string, filter bson.M) (int64, error) {
	m.mu.Lock()
	m.countCalls = append(m.countCalls, collection)
	m.lastCountFilter = filter
	m.mu.Unlock()
	return 7, nil
}

func (m *stubCommonRepo) Find(_ context.Context, _ string, _ bson.M, _ int64, _ []string, result interface{}) error {
	ptr, ok := result.(*[]models.Vulnerability)
	if !ok {
		return nil
	}
	docs := make([]models.Vulnerability, 0, len(m.findHashes))
	for _, h := range m.findHashes {
		docs = append(docs, models.Vulnerability{Hash: h})
	}
	*ptr = docs
	return nil
}

func (m *stubCommonRepo) DeleteMany(_ context.Context, collection string, filter bson.M) (int64, error) {
	m.mu.Lock()
	m.deleteCalls = append(m.deleteCalls, collection)
	m.mu.Unlock()
	if collection == "vulnerabilityDetail" {
		if m.detailDeleted != nil {
			var hashes []string
			if hm, ok := filter["hash"].(bson.M); ok {
				if in, ok := hm["$in"].([]string); ok {
					hashes = in
				}
			}
			m.detailDeleted <- hashes
		}
		return 1, nil
	}
	return m.deleteCount, m.deleteErr
}

func TestTotalDataPageMonitoringUsesHashSize2(t *testing.T) {
	repo := &stubCommonRepo{}
	svc := &service{repo: repo}

	got, err := svc.TotalData(context.Background(), &models.SearchRequest{
		Index: "PageMonitoring",
	})
	if err != nil {
		t.Fatalf("TotalData failed: %v", err)
	}
	if got != 7 {
		t.Fatalf("got %d, want 7", got)
	}
	if len(repo.estimatedCalls) != 0 {
		t.Fatalf("PageMonitoring must not use EstimatedDocumentCount, got %v", repo.estimatedCalls)
	}
	wantHash := map[string]interface{}{"$size": 2}
	if !reflect.DeepEqual(repo.lastCountFilter["hash"], wantHash) {
		t.Fatalf("hash filter = %#v, want %#v", repo.lastCountFilter["hash"], wantHash)
	}
}

func TestDeleteDataCountDeletesVulnerabilityDetailOnlyOnSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	idHex := primitive.NewObjectID().Hex()

	t.Run("delete_error_skips_detail", func(t *testing.T) {
		repo := &stubCommonRepo{
			findHashes:    []string{"h1"},
			deleteErr:     errors.New("delete failed"),
			detailDeleted: make(chan []string, 1),
		}
		svc := &service{repo: repo}
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest("POST", "/", nil)

		if _, err := svc.DeleteDataCount(ctx, &models.DeleteRequest{Index: "vulnerability", IDs: []string{idHex}}); err == nil {
			t.Fatal("expected error, got nil")
		}
		select {
		case hashes := <-repo.detailDeleted:
			t.Fatalf("vulnerabilityDetail must not be deleted on error, got %v", hashes)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("zero_count_skips_detail", func(t *testing.T) {
		repo := &stubCommonRepo{
			findHashes:    []string{"h1"},
			deleteCount:   0,
			detailDeleted: make(chan []string, 1),
		}
		svc := &service{repo: repo}
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest("POST", "/", nil)

		if _, err := svc.DeleteDataCount(ctx, &models.DeleteRequest{Index: "vulnerability", IDs: []string{idHex}}); !errors.Is(err, ErrNoDocumentsDeleted) {
			t.Fatalf("expected ErrNoDocumentsDeleted, got %v", err)
		}
		select {
		case hashes := <-repo.detailDeleted:
			t.Fatalf("vulnerabilityDetail must not be deleted when count == 0, got %v", hashes)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("success_deletes_detail", func(t *testing.T) {
		repo := &stubCommonRepo{
			findHashes:    []string{"h1", ""},
			deleteCount:   1,
			detailDeleted: make(chan []string, 1),
		}
		svc := &service{repo: repo}
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest("POST", "/", nil)

		count, err := svc.DeleteDataCount(ctx, &models.DeleteRequest{Index: "vulnerability", IDs: []string{idHex}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if count != 1 {
			t.Fatalf("count = %d, want 1", count)
		}
		select {
		case hashes := <-repo.detailDeleted:
			if !reflect.DeepEqual(hashes, []string{"h1"}) {
				t.Fatalf("deleted detail hashes = %v, want [h1]", hashes)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for vulnerabilityDetail deletion")
		}
	})
}
