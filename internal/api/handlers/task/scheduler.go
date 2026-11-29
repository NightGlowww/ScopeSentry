// task-------------------------------------
// @file      : scheduler.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/6/8 22:58
// -------------------------------------------

package task

import (
	"errors"
	"fmt"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/resultset"
	"github.com/Autumn-27/ScopeSentry/internal/services/task/scheduler"
	"strings"

	"github.com/gin-gonic/gin"
)

var SchedulerService scheduler.Service

func init() {
	SchedulerService = scheduler.NewService()
}

// GetScheduledData 获取计划任务列表
// @Summary      获取计划任务列表
// @Description  支持name字段模糊搜索与分页
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.ScheduledTaskListRequest  true  "查询参数"
// @Success      200  {object}  response.SuccessResponse{data=object{list=[]models.Task,total=int}}
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled [post]
func GetScheduledData(c *gin.Context) {
	var req models.ScheduledTaskListRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	// 设置默认分页参数
	if req.PageIndex <= 0 {
		req.PageIndex = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 10
	}

	tasks, total, err := SchedulerService.GetScheduledData(c, req.Search, req.PageIndex, req.PageSize)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	resp := map[string]interface{}{
		"list":  tasks,
		"total": total,
	}
	response.Success(c, resp, "")
}

// CreateScheduledTask 创建计划任务
// @Summary      创建计划任务
// @Description  创建新的计划任务
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.ScheduledTaskAddRequest  true  "任务信息"
// @Success      200  {object}  response.SuccessResponse
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/add [post]
func CreateScheduledTask(c *gin.Context) {
	var req models.Task
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	// 检查任务名是否已存在
	exists, err := SchedulerService.CheckScheduledTaskNameExists(c, req.Name)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}
	if exists {
		response.BadRequest(c, "api.task.name_exists", nil)
		return
	}

	// 结果集当目标：计划任务**不**在这里解析成 target，而是把 resultSetId 落库，
	// 由每轮的目标解析重新读一次 —— 这样结果集里加了新目标，下一轮就会带上。
	// 只做存在性校验，ID 打错要当场报错而不是等到跑的那一轮。
	if id := strings.TrimSpace(req.ResultSetID); id != "" {
		if strings.TrimSpace(req.Target) != "" {
			response.BadRequest(c, "api.invalid_params", fmt.Errorf("resultSetId 与 target 不能同时给"))
			return
		}
		if _, rsErr := resultset.NewRepository().GetByID(c.Request.Context(), id); rsErr != nil {
			response.BadRequest(c, "api.invalid_params", fmt.Errorf("结果集不存在或 ID 非法"))
			return
		}
	}

	// 验证必要参数。allNode=true 时允许不传 node（服务层会补齐全部节点），
	// 与 /api/task/add 保持一致；空目标不在这里拦 —— 计划任务的目标由周期轮次决定。
	if req.Name == "" {
		response.BadRequest(c, "api.required.name", nil)
		return
	}
	if len(req.Node) == 0 && !req.AllNode {
		response.BadRequest(c, "api.task.node_null", nil)
		return
	}

	if err := SchedulerService.CreateScheduledTask(c, &req); err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	response.Success(c, nil, "api.success")
}

// UpdateScheduledTask 更新计划任务
// @Summary      更新计划任务
// @Description  更新指定ID的计划任务
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.ScheduledTaskUpdateRequest  true  "任务信息"
// @Success      200  {object}  response.SuccessResponse
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/update [post]
func UpdateScheduledTask(c *gin.Context) {
	var req models.Task
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if err := SchedulerService.UpdateScheduledTask(c, &req); err != nil {
		if errors.Is(err, scheduler.ErrScheduledTaskNotFound) {
			response.NotFound(c, "api.not_found", err)
			return
		}
		response.InternalServerError(c, "api.error", err)
		return
	}

	response.Success(c, nil, "api.success")
}

// SetScheduledTaskState 批量启用/停用计划任务。
// @Summary      批量启用/停用计划任务
// @Description  只切换启用开关：停用后保留配置不再按周期触发；已注册的调度 job 会被摘掉
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.ScheduledTaskStateRequest  true  "ids + enabled"
// @Success      200  {object}  response.SuccessResponse
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      404  {object}  response.NotFoundResponse
// @Router       /api/task/scheduled/state [post]
func SetScheduledTaskState(c *gin.Context) {
	var req models.ScheduledTaskStateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}
	updated, notFound, err := SchedulerService.SetScheduledTaskStates(c, req.IDs, req.Enabled)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}
	if updated == 0 && len(notFound) > 0 {
		response.NotFound(c, "api.not_found", nil)
		return
	}
	response.Success(c, gin.H{
		"updated":  updated,
		"notFound": notFound,
		"enabled":  req.Enabled,
	}, "api.success")
}

// DeleteScheduledTask 删除计划任务
// @Summary      删除计划任务
// @Description  批量删除计划任务
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.ScheduledTaskDeleteRequest  true  "任务ID列表"
// @Success      200  {object}  response.SuccessResponse
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/delete [post]
func DeleteScheduledTask(c *gin.Context) {
	var req models.ScheduledTaskDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if len(req.IDs) == 0 {
		response.BadRequest(c, "api.bad_request", fmt.Errorf("ids is required"))
		return
	}

	deleted, err := SchedulerService.DeleteScheduledTasks(c, req.IDs)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}
	if deleted == 0 {
		// 不存在的计划任务以前也回成功（2026-11-28 实测）
		response.NotFound(c, "api.task.scheduled.not_found", nil)
		return
	}

	response.Success(c, map[string]any{"deleted": deleted, "requested": len(req.IDs)}, "api.success")
}

// GetScheduledTaskDetail 获取计划任务详情
// @Summary      获取计划任务详情
// @Description  根据任务ID获取计划任务的详细信息
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.ScheduledTaskDetailRequest  true  "任务ID"
// @Success      200  {object}  response.SuccessResponse{data=models.ScheduledTask}
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      404  {object}  response.NotFoundResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/detail [post]
func GetScheduledTaskDetail(c *gin.Context) {
	var req models.ScheduledTaskDetailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	// 检查ID是否提供
	if req.ID == "" {
		response.BadRequest(c, "api.task.id_missing", nil)
		return
	}

	// 获取任务详情
	taskDetail, err := SchedulerService.GetScheduledTaskDetail(c, req.ID)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	if taskDetail == nil {
		response.NotFound(c, "api.task.not_found", nil)
		return
	}
	response.Success(c, taskDetail, "")
}

// UpdatePageMonitScheduledTask
// @Router       /api/task/scheduled/pagemonit/update [post]
func UpdatePageMonitScheduledTask(c *gin.Context) {
	var req models.Task
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}
	err := SchedulerService.UpdatePageMonitScheduledTask(c, &req)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	response.Success(c, nil, "api.success")
}

// GetPageMonitData 获取页面监控数据列表
// @Summary      获取页面监控数据列表
// @Description  支持url字段模糊搜索与分页
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.PageMonitoringListRequest  true  "查询参数"
// @Success      200  {object}  response.SuccessResponse{data=object{list=[]models.PageMonitoringTask,total=int64}}
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/pagemonit/data [post]
func GetPageMonitData(c *gin.Context) {
	var req models.PageMonitoringListRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	// 设置默认分页参数
	if req.PageIndex <= 0 {
		req.PageIndex = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 10
	}

	tasks, total, err := SchedulerService.GetPageMonitData(c, req.Search, req.PageIndex, req.PageSize)
	if err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	resp := map[string]interface{}{
		"list":  tasks,
		"total": total,
	}
	response.Success(c, resp, "")
}

// AddPageMonitTask 添加页面监控任务
// @Summary      添加页面监控任务
// @Description  添加新的页面监控任务
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.PageMonitoringAddRequest  true  "URL信息"
// @Success      200  {object}  response.SuccessResponse
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/pagemonit/add [post]
func AddPageMonitTask(c *gin.Context) {
	var req models.PageMonitoringAddRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if req.URL == "" {
		response.BadRequest(c, "api.task.url_null", nil)
		return
	}

	if err := SchedulerService.AddPageMonitTask(c, req.URL); err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	response.Success(c, nil, "api.success")
}

// DeletePageMonitTask 删除页面监控任务
// @Summary      删除页面监控任务
// @Description  批量删除页面监控任务
// @Tags         task
// @Accept       json
// @Produce      json
// @Param        data  body      models.PageMonitoringDeleteRequest  true  "任务ID列表"
// @Success      200  {object}  response.SuccessResponse
// @Failure      400  {object}  response.BadRequestResponse
// @Failure      500  {object}  response.InternalServerErrorResponse
// @Router       /api/task/scheduled/pagemonit/delete [post]
func DeletePageMonitTask(c *gin.Context) {
	var req models.PageMonitoringDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if len(req.IDs) == 0 {
		response.BadRequest(c, "api.bad_request", fmt.Errorf("ids is required"))
		return
	}

	if err := SchedulerService.DeletePageMonitTasks(c, req.IDs); err != nil {
		response.InternalServerError(c, "api.error", err)
		return
	}

	response.Success(c, nil, "api.success")
}

// RunScheduledTaskNow 立即执行一次计划任务
// @Summary 立即执行计划任务
// @Description 不等周期，按计划任务当前配置立刻生成一条扫描任务（与周期触发同一条代码路径）
// @Tags task
// @Accept json
// @Produce json
// @Router /api/task/scheduled/run [post]
func RunScheduledTaskNow(c *gin.Context) {
	var req struct {
		ID string `json:"id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}
	task, err := SchedulerService.RunScheduledTaskNow(c, req.ID)
	if err != nil {
		if errors.Is(err, scheduler.ErrScheduledTaskNotFound) {
			response.NotFound(c, "api.not_found", err)
			return
		}
		if errors.Is(err, scheduler.ErrScheduledTaskNoTarget) {
			// 没有目标的计划任务跑不出扫描任务：回 400 说明原因，而不是把内部错误当 500 抛出去
			response.BadRequest(c, "api.task.target_null", nil)
			return
		}
		response.InternalServerError(c, "api.error", err)
		return
	}
	response.Success(c, task, "api.success")
}
