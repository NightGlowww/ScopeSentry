package task

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	taskrepo "github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	nodeSvc "github.com/Autumn-27/ScopeSentry/internal/services/node"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestApplyRunningStatusFilter(t *testing.T) {
	oid1 := primitive.NewObjectID()
	oid2 := primitive.NewObjectID()
	wantStopped := bson.M{"$ne": true}

	// 节点集合非空：排除终态 3/4，仅按 _id ∈ runningIDs 过滤，并排除 stoppedByUser=true
	filter := bson.M{"status": constants.TaskStatusRunning, "name": "demo"}
	applyRunningStatusFilter(filter, map[string]struct{}{
		oid1.Hex(): {},
		"bad-hex":  {},
		oid2.Hex(): {},
	})
	wantStatus := bson.M{"$nin": []int{constants.TaskStatusFinished, constants.TaskStatusFailed}}
	if !reflect.DeepEqual(filter["status"], wantStatus) {
		t.Fatalf("snapshot filter status = %+v, want %+v", filter["status"], wantStatus)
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

func TestApplyPendingStatusFilter(t *testing.T) {
	oid1 := primitive.NewObjectID()
	oid2 := primitive.NewObjectID()
	oidExisting := primitive.NewObjectID()
	wantStopped := bson.M{"$ne": true}

	// 1. 常规 pending 过滤：排除 stoppedByUser=true 和 runningIDs
	filter := bson.M{"status": constants.TaskStatusPending}
	applyPendingStatusFilter(filter, map[string]struct{}{
		oid1.Hex(): {},
		"bad-hex":  {},
	})
	if filter["status"] != constants.TaskStatusPending {
		t.Fatalf("pending filter must preserve status=0: %+v", filter)
	}
	if !reflect.DeepEqual(filter["stoppedByUser"], wantStopped) {
		t.Fatalf("stoppedByUser = %+v, want %+v", filter["stoppedByUser"], wantStopped)
	}
	ninDoc, ok := filter["_id"].(bson.M)
	if !ok {
		t.Fatalf("_id = %T, want bson.M", filter["_id"])
	}
	ninIDs, ok := ninDoc["$nin"].([]primitive.ObjectID)
	if !ok || !reflect.DeepEqual(ninIDs, []primitive.ObjectID{oid1}) {
		t.Fatalf("_id.$nin = %+v, want [%s]", ninDoc["$nin"], oid1.Hex())
	}

	// 2. 已有 _id.$nin 时合并而不覆盖
	merged := bson.M{"_id": bson.M{"$nin": []primitive.ObjectID{oidExisting}}}
	applyPendingStatusFilter(merged, map[string]struct{}{oid2.Hex(): {}})
	mergedIDs := merged["_id"].(bson.M)["$nin"].([]primitive.ObjectID)
	if !reflect.DeepEqual(mergedIDs, []primitive.ObjectID{oidExisting, oid2}) {
		t.Fatalf("merged _id.$nin = %+v, want [%s %s]", mergedIDs, oidExisting.Hex(), oid2.Hex())
	}

	// 3. 已有 _id.$in 时保留 $in 并补充 $nin
	withIn := bson.M{"_id": bson.M{"$in": []primitive.ObjectID{oidExisting}}}
	applyPendingStatusFilter(withIn, map[string]struct{}{oid1.Hex(): {}})
	inMap := withIn["_id"].(bson.M)
	if _, hasIn := inMap["$in"]; !hasIn {
		t.Fatalf("must preserve existing _id.$in: %+v", withIn)
	}
	if !reflect.DeepEqual(inMap["$nin"], []primitive.ObjectID{oid1}) {
		t.Fatalf("must add _id.$nin alongside $in: %+v", withIn)
	}

	// 4. runningIDs 为空时仍排除 stoppedByUser=true 且不设空 $nin
	empty := bson.M{"status": constants.TaskStatusPending}
	applyPendingStatusFilter(empty, nil)
	if !reflect.DeepEqual(empty["stoppedByUser"], wantStopped) {
		t.Fatalf("stoppedByUser = %+v, want %+v", empty["stoppedByUser"], wantStopped)
	}
	if _, hasID := empty["_id"]; hasID {
		t.Fatalf("empty runningIDs must not set _id: %+v", empty)
	}
}

func TestEffectiveTaskStatus(t *testing.T) {
	oid := primitive.NewObjectID()
	running := map[string]struct{}{oid.Hex(): {}}

	// 历史终态任务即使带有脏 stoppedByUser=true，也不能被翻回 Paused
	if got := effectiveTaskStatus(models.Task{ID: oid, Status: constants.TaskStatusFinished, StoppedByUser: true}, running); got != constants.TaskStatusFinished {
		t.Fatalf("finished+stoppedByUser = %d, want Finished(%d)", got, constants.TaskStatusFinished)
	}
	if got := effectiveTaskStatus(models.Task{ID: oid, Status: constants.TaskStatusFailed, StoppedByUser: true}, running); got != constants.TaskStatusFailed {
		t.Fatalf("failed+stoppedByUser = %d, want Failed(%d)", got, constants.TaskStatusFailed)
	}
	// 非终态且 stoppedByUser=true 显示为 Paused
	if got := effectiveTaskStatus(models.Task{ID: oid, Status: constants.TaskStatusRunning, StoppedByUser: true}, running); got != constants.TaskStatusPaused {
		t.Fatalf("running+stoppedByUser = %d, want Paused(%d)", got, constants.TaskStatusPaused)
	}
	// pending 但节点正在跑 -> Running
	if got := effectiveTaskStatus(models.Task{ID: oid, Status: constants.TaskStatusPending}, running); got != constants.TaskStatusRunning {
		t.Fatalf("pending+runningSet = %d, want Running(%d)", got, constants.TaskStatusRunning)
	}
	// 终态即使未设 stoppedByUser 且出现在 runningSet 中，也保持终态
	if got := effectiveTaskStatus(models.Task{ID: oid, Status: constants.TaskStatusFinished}, running); got != constants.TaskStatusFinished {
		t.Fatalf("finished+runningSet = %d, want Finished(%d)", got, constants.TaskStatusFinished)
	}
	if got := effectiveTaskStatus(models.Task{ID: oid, Status: constants.TaskStatusFailed}, running); got != constants.TaskStatusFailed {
		t.Fatalf("failed+runningSet = %d, want Failed(%d)", got, constants.TaskStatusFailed)
	}
}

func TestApplyBindProjectFilter(t *testing.T) {
	// 1. 空值不写过滤条件
	empty := bson.M{}
	applyBindProjectFilter(empty, "   ")
	if len(empty) != 0 {
		t.Fatalf("empty bindProject should leave filter empty, got %+v", empty)
	}

	// 2. 特定项目 ID 精确过滤（去空白）
	specific := bson.M{}
	applyBindProjectFilter(specific, " 6afb1e2ee3460b716c5723fa ")
	if specific["bindProject"] != "6afb1e2ee3460b716c5723fa" {
		t.Fatalf("specific bindProject = %+v", specific)
	}

	// 3. __unassigned__ 匹配空串 / 不存在 / nil
	unassigned := bson.M{}
	applyBindProjectFilter(unassigned, UnassignedBindProject)
	if _, hasBP := unassigned["bindProject"]; hasBP {
		t.Fatalf("unassigned filter must not set direct bindProject: %+v", unassigned)
	}
	wantOr := []bson.M{
		{"bindProject": ""},
		{"bindProject": bson.M{"$exists": false}},
		{"bindProject": nil},
	}
	if !reflect.DeepEqual(unassigned["$or"], wantOr) {
		t.Fatalf("unassigned $or = %+v, want %+v", unassigned["$or"], wantOr)
	}
}

func TestBuildRetestUpdate(t *testing.T) {
	now := "2026-12-08 02:00:00"
	upd := buildRetestUpdate(now)

	setDoc, ok := upd["$set"].(bson.M)
	if !ok {
		t.Fatalf("$set missing: %+v", upd)
	}
	if setDoc["status"] != constants.TaskStatusRunning ||
		setDoc["progress"] != 0 ||
		setDoc["creatTime"] != now ||
		setDoc["startedAt"] != now ||
		setDoc["endTime"] != "" {
		t.Fatalf("unexpected $set: %+v", setDoc)
	}

	unsetDoc, ok := upd["$unset"].(bson.M)
	if !ok {
		t.Fatalf("$unset missing: %+v", upd)
	}
	for _, key := range []string{
		"stoppedByUser", "failReason", "failCode", "failParams",
		"reconcileNote", "autoResumeCount", "stats", "statsFrozenAt",
	} {
		if _, exists := unsetDoc[key]; !exists {
			t.Fatalf("$unset missing %q: %+v", key, unsetDoc)
		}
	}
}

func TestBuildStopTaskFilter(t *testing.T) {
	oid := primitive.NewObjectID()
	filter := buildStopTaskFilter(oid)
	if filter["_id"] != oid {
		t.Fatalf("_id = %v, want %v", filter["_id"], oid)
	}
	statusCond, ok := filter["status"].(bson.M)
	if !ok {
		t.Fatalf("status condition = %T, want bson.M", filter["status"])
	}
	wantStatuses := []int{constants.TaskStatusPending, constants.TaskStatusRunning, constants.TaskStatusPaused}
	if !reflect.DeepEqual(statusCond["$in"], wantStatuses) {
		t.Fatalf("status.$in = %+v, want %+v", statusCond["$in"], wantStatuses)
	}
}

func TestDeleteAssetsByTaskNamesNilDB(t *testing.T) {
	if err := deleteAssetsByTaskNames(context.Background(), nil, nil); err != nil {
		t.Fatalf("empty names with nil DB should return nil, got %v", err)
	}
	if err := deleteAssetsByTaskNames(context.Background(), nil, []string{"demo"}); err == nil {
		t.Fatalf("non-empty names with nil DB must return error")
	}
}

type stubTaskRepoForStop struct {
	taskrepo.Repository
	updateErr  error
	lastFilter bson.M
}

func (s *stubTaskRepoForStop) RemoveQueuedNodeTasks(ctx context.Context, taskID string) (int64, error) {
	return 0, nil
}

func (s *stubTaskRepoForStop) CollectProgressSnapshot(ctx context.Context, taskID string) ([]models.TaskProgressSnapshot, error) {
	return nil, nil
}

func (s *stubTaskRepoForStop) UpdateOne(ctx context.Context, filter bson.M, update bson.M) error {
	s.lastFilter = filter
	return s.updateErr
}

type stubNodeSvcForStop struct {
	nodeSvc.Service
}

func (s *stubNodeSvcForStop) RefreshConfig(ctx context.Context, msg models.Message) error {
	return nil
}

func TestStopTasksPropagatesUpdateOneError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/api/task/stop", nil)

	wantErr := errors.New("mongo write failed")
	repo := &stubTaskRepoForStop{updateErr: wantErr}
	svc := &service{
		taskRepo:    repo,
		nodeService: &stubNodeSvcForStop{},
	}
	oid := primitive.NewObjectID()
	err := svc.StopTasks(c, []string{oid.Hex()})
	if !errors.Is(err, wantErr) {
		t.Fatalf("StopTasks error = %v, want %v", err, wantErr)
	}
	if !reflect.DeepEqual(repo.lastFilter, buildStopTaskFilter(oid)) {
		t.Fatalf("UpdateOne filter = %+v, want %+v", repo.lastFilter, buildStopTaskFilter(oid))
	}
}
