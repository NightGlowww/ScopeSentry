package project

import (
	"context"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	repo "github.com/Autumn-27/ScopeSentry/internal/repositories/project"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type stubRefreshRepo struct {
	repo.Repository
	projects     []models.Project
	updatedIDs   []string
	recalcCounts map[string]int64
}

func (m *stubRefreshRepo) GetProjectsByTag(_ context.Context, _ bson.M) ([]models.Project, error) {
	return m.projects, nil
}

func (m *stubRefreshRepo) UpdateAssetsProject(_ context.Context, _ []string, projectID string, change bool) error {
	if !change {
		panic("expected change=true")
	}
	m.updatedIDs = append(m.updatedIDs, projectID)
	return nil
}

func (m *stubRefreshRepo) CountProjectAssets(_ context.Context, _ string) (int64, error) {
	return 0, nil
}

func (m *stubRefreshRepo) SetAssetCount(_ context.Context, projectID string, count int64) error {
	if m.recalcCounts == nil {
		m.recalcCounts = map[string]int64{}
	}
	m.recalcCounts[projectID] = count
	return nil
}

func TestRefreshProjectAssociationsProcessesEmptyRootDomains(t *testing.T) {
	emptyID := primitive.NewObjectID()
	nonEmptyID := primitive.NewObjectID()
	stub := &stubRefreshRepo{
		projects: []models.Project{
			{ID: emptyID, RootDomains: nil},
			{ID: nonEmptyID, RootDomains: []string{"example.com"}},
		},
	}
	svc := &service{projectRepo: stub}

	if err := svc.RefreshProjectAssociations(context.Background()); err != nil {
		t.Fatalf("RefreshProjectAssociations failed: %v", err)
	}
	if len(stub.updatedIDs) != 2 {
		t.Fatalf("expected both projects to be refreshed, got %v", stub.updatedIDs)
	}
	if count, ok := stub.recalcCounts[emptyID.Hex()]; !ok || count != 0 {
		t.Fatalf("expected empty project AssetCount recalculated to 0, got %v (ok=%v)", count, ok)
	}
}
