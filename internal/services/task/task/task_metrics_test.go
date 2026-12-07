package task

import (
	"reflect"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestApplyRunningStatusFilter(t *testing.T) {
	oid1 := primitive.NewObjectID()
	oid2 := primitive.NewObjectID()
	wantStopped := bson.M{"$ne": true}

	// 节点集合非空：去掉 status=1，仅按 _id ∈ runningIDs 过滤，并排除 stoppedByUser=true
	filter := bson.M{"status": constants.TaskStatusRunning, "name": "demo"}
	applyRunningStatusFilter(filter, map[string]struct{}{
		oid1.Hex(): {},
		"bad-hex":  {},
		oid2.Hex(): {},
	})
	if _, hasStatus := filter["status"]; hasStatus {
		t.Fatalf("snapshot filter must delete status: %+v", filter)
	}
	if !reflect.DeepEqual(filter["stoppedByUser"], wantStopped) {
		t.Fatalf("stoppedByUser = %+v, want %+v", filter["stoppedByUser"], wantStopped)
	}
	inDoc, ok := filter["_id"].(bson.M)
	if !ok {
		t.Fatalf("_id = %T, want bson.M", filter["_id"])
	}
	gotIDs, ok := inDoc["$in"].([]primitive.ObjectID)
	if !ok || len(gotIDs) != 2 {
		t.Fatalf("_id.$in = %+v, want 2 valid ObjectIDs", inDoc["$in"])
	}

	// 节点集合为空（或全非法）：保留 status=1 兜底，但同样排除 stoppedByUser=true
	fallback := bson.M{"status": constants.TaskStatusRunning}
	applyRunningStatusFilter(fallback, nil)
	if fallback["status"] != constants.TaskStatusRunning {
		t.Fatalf("fallback status = %v, want %d", fallback["status"], constants.TaskStatusRunning)
	}
	if !reflect.DeepEqual(fallback["stoppedByUser"], wantStopped) {
		t.Fatalf("fallback stoppedByUser = %+v, want %+v", fallback["stoppedByUser"], wantStopped)
	}
	if _, hasID := fallback["_id"]; hasID {
		t.Fatalf("fallback must not set _id: %+v", fallback)
	}
}
