package common

// 对账收尾前的「先重投」出口。
//
// 投递语义（队首、跳过新任务配额、磁盘/内存闸）只在这里有一份实现，
// 对账包（services/task/reconcile）只负责判断「该不该投」，两者用 ResumeHook 串起来。

import (
	"context"
	"fmt"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/task/task"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/reconcile"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func init() {
	reconcile.ResumeHook = resumeStaleTask
}

// resumeStaleTask 把一个「跑了一部分、但已经没人再跑」的任务重新投回队首。
// 调用方（对账）已经判过：进度没满、重投次数没用完、且有存活节点。
func resumeStaleTask(ctx context.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return fmt.Errorf("任务 id 非法: %w", err)
	}
	repo := task.NewRepository()
	t, err := repo.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	if _, err := NewService().CreateTaskScanResume(ctx, *t, id); err != nil {
		return err
	}
	// 投出去就落痕：
	//  - autoResumeCount +1：下一轮对账的「重投次数上限」靠它兜底，避免无限重扫；
	//  - 清掉上一轮的失败痕迹：任务已经又排上了，界面不该显示「失败」；
	//  - reconcileNote 写清原因：任务详情里能直接看见，不用翻日志。
	return repo.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{
		"$set": bson.M{
			"status":        constants.TaskStatusPending,
			"reconcileNote": "对账：节点已不在执行该任务，已重新投回队首继续跑",
		},
		"$inc":   bson.M{"autoResumeCount": 1},
		"$unset": bson.M{"endTime": "", "failReason": "", "failCode": "", "failParams": ""},
	})
}
