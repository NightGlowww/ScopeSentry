package project

import (
	"reflect"
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestBuildTaskStatsPipelineWithRedis(t *testing.T) {
	oid1 := primitive.NewObjectID()
	oid2 := primitive.NewObjectID()

	// 1. Redis 可用且有运行中任务：running 必须按 $_id ∈ runningOIDs 且排除 stoppedByUser 与终态 3/4
	pipe := buildTaskStatsPipeline([]string{"p1", "p2"}, []primitive.ObjectID{oid1, oid2}, true)
	if len(pipe) != 3 {
		t.Fatalf("pipeline stages = %d, want 3", len(pipe))
	}
	group := pipe[2]["$group"].(bson.M)
	sumExpr := group["running"].(bson.M)["$sum"].(bson.M)
	cond := sumExpr["$cond"].([]interface{})
	andExpr := cond[0].(bson.M)["$and"].([]interface{})
	if len(andExpr) != 4 {
		t.Fatalf("expected 4 $and clauses in running cond, got %+v", andExpr)
	}
	inClause := andExpr[0].(bson.M)["$in"].([]interface{})
	if inClause[0] != "$_id" || !reflect.DeepEqual(inClause[1], []primitive.ObjectID{oid1, oid2}) {
		t.Fatalf("unexpected $_id $in clause: %+v", inClause)
	}

	// 2. Redis 可用但节点运行集合为空：running 必须恒为 0（禁止回退或并集 Mongo status=1）
	emptyPipe := buildTaskStatsPipeline([]string{"p1"}, nil, true)
	emptyGroup := emptyPipe[2]["$group"].(bson.M)
	if !reflect.DeepEqual(emptyGroup["running"], bson.M{"$sum": 0}) {
		t.Fatalf("empty redis running expr = %+v, want {$sum: 0}", emptyGroup["running"])
	}

	// 3. Redis 不可用（nil）：回退 status==1 && stoppedByUser!=true
	fallbackPipe := buildTaskStatsPipeline([]string{"p1"}, nil, false)
	fbGroup := fallbackPipe[2]["$group"].(bson.M)
	fbCond := fbGroup["running"].(bson.M)["$sum"].(bson.M)["$cond"].([]interface{})
	fbAnd := fbCond[0].(bson.M)["$and"].([]interface{})
	if len(fbAnd) != 2 {
		t.Fatalf("fallback $and clauses = %+v, want 2", fbAnd)
	}
}

func TestParseRunningObjectIDsAndEffectiveLastStatus(t *testing.T) {
	oid1 := primitive.NewObjectID()
	oid2 := primitive.NewObjectID()
	oids, set := parseRunningObjectIDs([]string{oid1.Hex(), "bad-hex", " " + oid1.Hex() + " ", oid2.Hex()})
	if len(oids) != 2 || len(set) != 2 {
		t.Fatalf("parsed oids=%v set=%v, want 2 unique", oids, set)
	}

	if got := effectiveLastTaskStatus(oid1, constants.TaskStatusPending, false, set); got != constants.TaskStatusRunning {
		t.Fatalf("pending in runningSet -> %d, want Running(%d)", got, constants.TaskStatusRunning)
	}
	if got := effectiveLastTaskStatus(oid1, constants.TaskStatusRunning, true, set); got != constants.TaskStatusPaused {
		t.Fatalf("running+stoppedByUser -> %d, want Paused(%d)", got, constants.TaskStatusPaused)
	}
	if got := effectiveLastTaskStatus(oid1, constants.TaskStatusFinished, true, set); got != constants.TaskStatusFinished {
		t.Fatalf("finished+stoppedByUser -> %d, want Finished(%d)", got, constants.TaskStatusFinished)
	}
}
