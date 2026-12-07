package ip

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/utils/helper"
	"go.mongodb.org/mongo-driver/bson"
)

func TestHasNestedFieldQueryDetectsMapSliceAndBsonA(t *testing.T) {
	cases := []struct {
		name   string
		filter bson.M
		want   bool
	}{
		{
			name: "map_slice_nested_port",
			filter: bson.M{
				"$and": []map[string]interface{}{
					{"ip": "1.2.3.4"},
					{"$or": []map[string]interface{}{
						{"ports.port": "443"},
						{"ports.port": 443},
					}},
				},
			},
			want: true,
		},
		{
			name: "bsonA_nested_service",
			filter: bson.M{
				"$or": bson.A{
					bson.M{"ports.server.service": "https"},
				},
			},
			want: true,
		},
		{
			name: "map_slice_top_level_only",
			filter: bson.M{
				"$and": []map[string]interface{}{
					{"ip": "1.2.3.4"},
					{"project": "proj-1"},
				},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasNestedFieldQuery(tc.filter); got != tc.want {
				t.Fatalf("hasNestedFieldQuery() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSeparateAndExpandFiltersPreserveMapSliceFromGetSearchQuery(t *testing.T) {
	searchQuery, err := helper.GetSearchQuery(models.SearchRequest{
		Index:            "IPAsset",
		SearchExpression: `ip="10.0.0.1"`,
		Filter: map[string][]interface{}{
			"port": {"443"},
		},
	})
	if err != nil {
		t.Fatalf("GetSearchQuery failed: %v", err)
	}
	filter := bson.M(searchQuery)
	if !hasNestedFieldQuery(filter) {
		t.Fatalf("expected nested field detection on GetSearchQuery output: %#v", filter)
	}

	topLevelFields := map[string]bool{
		"ip":         true,
		"time":       true,
		"project":    true,
		"taskName":   true,
		"rootDomain": true,
		"_id":        true,
	}
	top := bson.M{}
	nested := bson.M{}
	separateFilters(filter, top, nested, topLevelFields)

	topBytes, _ := json.Marshal(top)
	nestedBytes, _ := json.Marshal(nested)
	if !strings.Contains(string(topBytes), "10.0.0.1") {
		t.Fatalf("topLevelFilter lost ip condition: %s", string(topBytes))
	}
	if !strings.Contains(string(nestedBytes), "ports.port") {
		t.Fatalf("nestedFilter lost ports.port condition: %s", string(nestedBytes))
	}

	expanded := expandNestedFilter(nested)
	expandedBytes, _ := json.Marshal(expanded)
	if !strings.Contains(string(expandedBytes), "ports.port") {
		t.Fatalf("expandNestedFilter lost ports.port condition: %s", string(expandedBytes))
	}
}

func TestSeparateFiltersHandlesBsonAAndMapSlice(t *testing.T) {
	topLevelFields := map[string]bool{
		"ip":      true,
		"project": true,
	}
	filter := bson.M{
		"$and": bson.A{
			bson.M{"project": "p1"},
			map[string]interface{}{
				"$or": []map[string]interface{}{
					{"ports.server.service": "http"},
					{"ports.server.technologies": "nginx"},
				},
			},
		},
	}

	top := bson.M{}
	nested := bson.M{}
	separateFilters(filter, top, nested, topLevelFields)

	topBytes, _ := json.Marshal(top)
	nestedBytes, _ := json.Marshal(nested)
	if !strings.Contains(string(topBytes), "p1") {
		t.Fatalf("expected project in top filter, got %s", string(topBytes))
	}
	if !strings.Contains(string(nestedBytes), "ports.server.service") || !strings.Contains(string(nestedBytes), "nginx") {
		t.Fatalf("expected nested conditions in nested filter, got %s", string(nestedBytes))
	}
}
