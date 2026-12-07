package mapping

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/utils/rootdomain"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StatusOf 依赖真实库；这里只钉住「快速失败而不是死等」这条：
// 它挂在仪表盘首屏，,库没连上时必须立刻返回错误，不能把页面卡住。
func TestStatusOfFailsFastWithoutDB(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = StatusOf(ctx, 5)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("StatusOf 没有在 ctx 到期后返回，仪表盘会被拖住")
	}
}

func TestCandidatesFailsFastWithoutDB(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := Candidates(ctx, 10, 3); err == nil {
		t.Fatalf("Candidates without mongodb.DB should return error")
	}
}

func TestNormalizeTargetsMatchesMultiTargetAndURLTasks(t *testing.T) {
	// task.target 常包含多行目标和 URL+端口，NormalizeTargets 必须提取出所有根域；
	// 同时 subdomain.rootDomain 仍走严格的 Normalize，二者口径保持分离。
	taskTargets := []interface{}{
		"https://portal.alpha.com:8443/login\nhttp://admin.beta.co.uk/api",
		"sub.gamma.org:443",
	}
	scanned := rootdomain.NormalizeTargets(taskTargets)
	for _, want := range []string{"alpha.com", "beta.co.uk", "gamma.org"} {
		if _, ok := scanned[want]; !ok {
			t.Fatalf("NormalizeTargets missing %q in %v", want, scanned)
		}
	}

	strictSet, _ := rootdomain.Normalize(taskTargets)
	for _, want := range []string{"alpha.com", "beta.co.uk", "gamma.org"} {
		if _, ok := strictSet[want]; ok {
			t.Fatalf("strict Normalize unexpectedly matched %q from multi-line/URL target: %v", want, strictSet)
		}
	}
}

func TestBuildRunningCountFilter(t *testing.T) {
	oid1 := primitive.NewObjectID()
	oid2 := primitive.NewObjectID()

	// 快照非空：去重合法 ObjectID，只认 _id ∈ ids 并排除 stoppedByUser=true，不与 status=1 取并集
	got := buildRunningCountFilter([]string{oid1.Hex(), "not-an-oid", oid1.Hex(), oid2.Hex()})
	if _, hasOr := got["$or"]; hasOr {
		t.Fatalf("snapshot filter must not union with $or: %+v", got)
	}
	if _, hasStatus := got["status"]; hasStatus {
		t.Fatalf("snapshot filter must not depend on status: %+v", got)
	}
	wantStopped := bson.M{"$ne": true}
	if !reflect.DeepEqual(got["stoppedByUser"], wantStopped) {
		t.Fatalf("stoppedByUser = %+v, want %+v", got["stoppedByUser"], wantStopped)
	}
	inDoc, ok := got["_id"].(bson.M)
	if !ok {
		t.Fatalf("_id filter = %T, want bson.M", got["_id"])
	}
	oids, ok := inDoc["$in"].([]primitive.ObjectID)
	if !ok || !reflect.DeepEqual(oids, []primitive.ObjectID{oid1, oid2}) {
		t.Fatalf("_id.$in = %+v, want [%s %s]", inDoc["$in"], oid1.Hex(), oid2.Hex())
	}

	// 快照为空或全是非法 hex：退回 status=1 且同样排除 stoppedByUser=true
	for _, ids := range [][]string{nil, {}, {"bad-hex"}} {
		fb := buildRunningCountFilter(ids)
		if fb["status"] != constants.TaskStatusRunning {
			t.Fatalf("fallback(%v) status = %v, want %d", ids, fb["status"], constants.TaskStatusRunning)
		}
		if !reflect.DeepEqual(fb["stoppedByUser"], wantStopped) {
			t.Fatalf("fallback(%v) stoppedByUser = %+v, want %+v", ids, fb["stoppedByUser"], wantStopped)
		}
		if _, hasID := fb["_id"]; hasID {
			t.Fatalf("fallback(%v) must not set _id: %+v", ids, fb)
		}
	}
}
