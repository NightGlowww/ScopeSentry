// task-------------------------------------
// @file      : scheduler.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/10/19 20:13
// -------------------------------------------

package task

import (
	"github.com/Autumn-27/ScopeSentry/internal/api/handlers/task"
	"github.com/Autumn-27/ScopeSentry/internal/api/routes/common"
	"github.com/Autumn-27/ScopeSentry/internal/models"
)

func registerSchedulerTaskRoutes() models.RouteGroup {
	return models.RouteGroup{
		Path: "/scheduled",
		Routes: []models.Route{
			{
				Method:      "POST",
				Path:        "",
				Handler:     task.GetScheduledData,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/add",
				Handler:     task.CreateScheduledTask,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/detail",
				Handler:     task.GetScheduledTaskDetail,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/update",
				Handler:     task.UpdateScheduledTask,
				Middlewares: common.WithAuth(),
			},
			{
				// 立即执行一次（不等周期）：界面上「现在就跑这个周任务」的入口
				Method:      "POST",
				Path:        "/run",
				Handler:     task.RunScheduledTaskNow,
				Middlewares: common.WithAuth(),
			},
			{
				// 批量启用/停用：与 MCP set_scheduled_task_state 同一个 service 方法，
				// 界面上不用再一条条点（上游有 /scheduler/stop/batch 与 /recover/batch）
				Method:      "POST",
				Path:        "/state",
				Handler:     task.SetScheduledTaskState,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/delete",
				Handler:     task.DeleteScheduledTask,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/pagemonit/data",
				Handler:     task.GetPageMonitData,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/pagemonit/add",
				Handler:     task.AddPageMonitTask,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/pagemonit/delete",
				Handler:     task.DeletePageMonitTask,
				Middlewares: common.WithAuth(),
			},
			{
				Method:      "POST",
				Path:        "/pagemonit/update",
				Handler:     task.UpdatePageMonitScheduledTask,
				Middlewares: common.WithAuth(),
			},
		},
	}
}
