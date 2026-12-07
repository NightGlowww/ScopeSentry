package statistics

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	commonrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/assets/common"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
)

type stubStatsCommonRepo struct {
	commonrepo.Repository
	estErr   map[string]error
	countErr error
}

func (m *stubStatsCommonRepo) EstimatedDocumentCount(_ context.Context, collection string) (int64, error) {
	if err := m.estErr[collection]; err != nil {
		return 0, err
	}
	return 10, nil
}

func (m *stubStatsCommonRepo) CountDocuments(_ context.Context, _ string, _ bson.M) (int64, error) {
	if m.countErr != nil {
		return 0, m.countErr
	}
	return 3, nil
}

func TestGetStatisticsDataNoRaceAndReturnsFirstError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	svc := &service{
		commonRepo: &stubStatsCommonRepo{},
	}
	got, err := svc.GetStatisticsData(ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.AssetCount != 10 || got.VulnerabilityCount != 3 {
		t.Fatalf("unexpected counts: %+v", got)
	}

	wantErr := errors.New("subdomain failed")
	svcErr := &service{
		commonRepo: &stubStatsCommonRepo{
			estErr: map[string]error{
				"subdomain": wantErr,
				"UrlScan":   errors.New("url failed"),
			},
			countErr: errors.New("vuln failed"),
		},
	}
	if _, err := svcErr.GetStatisticsData(ctx); !errors.Is(err, wantErr) {
		t.Fatalf("got error %v, want %v", err, wantErr)
	}
}
