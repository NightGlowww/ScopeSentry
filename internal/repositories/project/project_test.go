package project

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
)

func TestRepositoryNilCollectionGuards(t *testing.T) {
	ctx := context.Background()
	repo := &repository{}

	projects, err := repo.GetProjectsByTag(ctx, bson.M{"_id": 1})
	if err != nil || len(projects) != 0 {
		t.Fatalf("GetProjectsByTag nil collection = (%v, %v), want (nil, nil)", projects, err)
	}

	cnt, err := repo.CountProjectAssets(ctx, "6afb1e2ee3460b716c5723fa")
	if err != nil || cnt != 0 {
		t.Fatalf("CountProjectAssets nil db = (%d, %v), want (0, nil)", cnt, err)
	}

	if err := repo.SetAssetCount(ctx, "6afb1e2ee3460b716c5723fa", 10); err == nil {
		t.Fatal("SetAssetCount on nil collection must return error")
	}
}
