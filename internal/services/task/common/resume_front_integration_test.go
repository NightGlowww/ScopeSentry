//go:build integration

package common

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/database/redis"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 「继续跑」必须插队首且不受新任务配额限制。
//
// 现场（2026-11-29）：node-jp-01 队列上限 5 条，每次发布重启容器，巡检把被打断的任务
// 重投到队尾 —— 排在 5 条长任务后面；下一次发布又来一遍。一个 2 目标、实际只跑了
// 24 分钟的任务，墙上时间是 47 小时。队首重投让一次发布只损失几十秒。
//
// 同时守住反面：新任务（resume=false）在队列满时仍然要被拒，配额不能因为这条改动失效。
func TestCreateTaskScanResumeJumpsQueue(t *testing.T) {
	if mongodb.DB == nil || redis.Client == nil {
		t.Skip("mongo/redis not initialized")
	}
	ctx := context.Background()
	tplColl := mongodb.DB.Collection("ScanTemplates")
	taskColl := mongodb.DB.Collection("task")
	svc := NewService()

	tpl := models.ScanTemplate{Name: "it-resume-front-" + t.Name(), SubdomainScan: []string{"sub"}}
	ins, err := tplColl.InsertOne(ctx, tpl)
	if err != nil {
		t.Fatalf("insert template: %v", err)
	}
	tplID := ins.InsertedID.(primitive.ObjectID)
	t.Cleanup(func() { _, _ = tplColl.DeleteOne(context.Background(), bson.M{"_id": tplID}) })

	node := fmt.Sprintf("it-resume-%d", time.Now().UnixNano())
	key := "NodeTask:" + node
	t.Cleanup(func() { _, _ = redis.Client.Del(context.Background(), key).Result() })

	seedTask := func(name string) (models.Task, string) {
		oid := primitive.NewObjectID()
		doc := bson.M{
			"_id": oid, "id": oid.Hex(), "name": name, "status": 0,
			"node": []string{node}, "template": tplID.Hex(),
			"target": "a.example.com\nb.example.com", "isStart": true,
		}
		if _, derr := taskColl.InsertOne(ctx, doc); derr != nil {
			t.Fatalf("seed task: %v", derr)
		}
		t.Cleanup(func() { _, _ = taskColl.DeleteOne(context.Background(), bson.M{"_id": oid}) })
		return models.Task{
			ID: oid, TaskID: oid.Hex(), Name: name, Node: []string{node},
			Template: tplID.Hex(), Target: "a.example.com\nb.example.com", IsStart: true,
		}, oid.Hex()
	}

	// 把队列填到上限（5 条）：模拟积压
	for i := 0; i < 5; i++ {
		filler, _ := seedTask(fmt.Sprintf("it-resume-filler-%d", i))
		if perr := svc.(*service).taskRepo.RPushNodeTask(ctx, node, map[string]interface{}{
			"id": filler.ID.Hex(), "VulnerabilityScan": []string{}, "DirScan": []string{},
		}); perr != nil {
			t.Fatalf("fill queue: %v", perr)
		}
	}

	// 新任务：队列已满，必须被拒（配额没被这条改动带坏）
	newTask, newID := seedTask("it-resume-new")
	if _, aerr := svc.CreateTaskScan(ctx, newTask, newID, false); aerr == nil {
		t.Fatalf("队列已满时新任务应当被拒")
	}

	// 继续跑的任务：不受配额限制，且插到队首
	resumeTask, resumeID := seedTask("it-resume-continue")
	if _, rerr := svc.CreateTaskScanResume(ctx, resumeTask, resumeID); rerr != nil {
		t.Fatalf("继续跑的任务不该被队列配额拦住: %v", rerr)
	}

	items, lerr := redis.Client.LRange(ctx, key, 0, -1).Result()
	if lerr != nil {
		t.Fatalf("lrange: %v", lerr)
	}
	if len(items) != 6 {
		t.Fatalf("队首应多出一条（5 条积压 + 1 条继续跑），实际 %d 条", len(items))
	}
	var head struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(items[0]), &head); err != nil {
		t.Fatalf("decode head: %v", err)
	}
	if head.ID != resumeID {
		t.Fatalf("继续跑的任务应在队首，实际队首是 %s", head.ID)
	}
}
