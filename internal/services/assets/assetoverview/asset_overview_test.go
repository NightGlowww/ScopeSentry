package assetoverview

import (
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
)

func TestVulnerabilityOverviewFilter(t *testing.T) {
	global := vulnerabilityOverviewFilter("")
	wantGlobal := bson.M{"status": bson.M{"$ne": 3}}
	if !reflect.DeepEqual(global, wantGlobal) {
		t.Fatalf("global filter = %#v, want %#v", global, wantGlobal)
	}

	scoped := vulnerabilityOverviewFilter("proj-123")
	wantScoped := bson.M{
		"status":  bson.M{"$ne": 3},
		"project": "proj-123",
	}
	if !reflect.DeepEqual(scoped, wantScoped) {
		t.Fatalf("scoped filter = %#v, want %#v", scoped, wantScoped)
	}
}
