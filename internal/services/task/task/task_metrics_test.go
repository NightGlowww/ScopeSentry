package task

import (
	"reflect"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/models"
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

func TestBuildProgressSummaryUpdate(t *testing.T) {
	now := "2026-12-07 12:00:00"

	// 1. progress > 0 且 startedAt 为空：优先用 Redis TaskInfo:start:<id> 回填
	set, terminal := buildProgressSummaryUpdate(
		models.Task{Status: constants.TaskStatusRunning},
		40, 2, 5, "", "2026-12-07 11:45:00", now,
	)
	if terminal {
		t.Fatalf("2/5 should not be terminal")
	}
	if set["startedAt"] != "2026-12-07 11:45:00" || set["progress"] != 40 || set["status"] != constants.TaskStatusRunning {
		t.Fatalf("unexpected non-terminal set with redis start: %+v", set)
	}

	// 2. Redis 缺失时回填 now
	set, _ = buildProgressSummaryUpdate(
		models.Task{Status: constants.TaskStatusPending},
		20, 1, 5, "", "", now,
	)
	if set["startedAt"] != now {
		t.Fatalf("startedAt = %v, want fallback %q", set["startedAt"], now)
	}

	// 3. 已有 startedAt 不覆盖；progress=0 且未完成不回填 startedAt
	set, _ = buildProgressSummaryUpdate(
		models.Task{Status: constants.TaskStatusRunning, StartedAt: "2026-12-07 11:00:00"},
		50, 2, 4, "", "2026-12-07 11:30:00", now,
	)
	if _, exists := set["startedAt"]; exists {
		t.Fatalf("existing startedAt must not be overwritten: %+v", set)
	}
	set, _ = buildProgressSummaryUpdate(
		models.Task{Status: constants.TaskStatusPending},
		0, 0, 4, "", "2026-12-07 11:30:00", now,
	)
	if _, exists := set["startedAt"]; exists {
		t.Fatalf("progress=0 must not backfill startedAt: %+v", set)
	}

	// 4. completedTargets >= expectedTargets：收口为 Finished，补齐 endTime 与 startedAt
	set, terminal = buildProgressSummaryUpdate(
		models.Task{Status: constants.TaskStatusRunning},
		99, 5, 5, "2026-12-07 11:58:00", "2026-12-07 11:40:00", now,
	)
	if !terminal {
		t.Fatalf("5/5 must be terminal")
	}
	if set["status"] != constants.TaskStatusFinished || set["progress"] != 100 ||
		set["endTime"] != "2026-12-07 11:58:00" || set["startedAt"] != "2026-12-07 11:40:00" {
		t.Fatalf("unexpected terminal set: %+v", set)
	}
}

func TestBuildAutoResumeUpdate(t *testing.T) {
	reason := "超过 30m0s 无进展，且不在任何节点队列里"
	upd := buildAutoResumeUpdate(reason)

	setDoc, ok := upd["$set"].(bson.M)
	if !ok {
		t.Fatalf("$set missing: %+v", upd)
	}
	if setDoc["status"] != constants.TaskStatusPending {
		t.Fatalf("status = %v, want %d", setDoc["status"], constants.TaskStatusPending)
	}
	if setDoc["reconcileNote"] != reason {
		t.Fatalf("reconcileNote = %v, want %q", setDoc["reconcileNote"], reason)
	}
	if v, ok := setDoc["failReason"]; !ok || v != "" {
		t.Fatalf("failReason = %v (exists=%v), want empty string", v, ok)
	}
	incDoc, ok := upd["$inc"].(bson.M)
	if !ok || incDoc["autoResumeCount"] != 1 {
		t.Fatalf("$inc = %+v, want autoResumeCount: 1", upd["$inc"])
	}
	unsetDoc, ok := upd["$unset"].(bson.M)
	if !ok {
		t.Fatalf("$unset missing: %+v", upd)
	}
	if _, hasEnd := unsetDoc["endTime"]; !hasEnd {
		t.Fatalf("$unset must clear endTime: %+v", unsetDoc)
	}
}
