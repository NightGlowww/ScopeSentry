// common-------------------------------------
// @file      : common.go
// @author    : Autumn
// @contact   : rainy-autumn@outlook.com
// @time      : 2025/5/10 23:33
// -------------------------------------------

package common

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/logger"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/services/assets/common"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/mongo"
)

var commonService common.Service

func init() {
	commonService = common.NewService()
}

// DeleteData 删除数据
// @Summary 删除数据
// @Description 根据ID列表删除指定集合中的数据
// @Tags 通用操作
// @Accept json
// @Produce json
// @Param request body common.DeleteRequest true "删除请求参数"
// @Success 200 {object} response.Response
// @Router /api/asset/common/delete [post]
func DeleteData(c *gin.Context) {
	var req models.DeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if err := commonService.DeleteData(c, &req); err != nil {
		switch err {
		case common.ErrInvalidCollection:
			response.NotFound(c, "api.not_found", err)
		case common.ErrNoValidIDs, common.ErrNoDocumentsDeleted:
			response.NotFound(c, "api.not_found", err)
		default:
			response.InternalServerError(c, "api.error", err)
		}
		return
	}

	response.Success(c, nil, "api.success")
}

// DeleteBySearch 按当前筛选条件批量删除（issue #258 / #191）
// @Summary 按筛选条件批量删除
// @Description 复用列表页的搜索表达式 + 筛选条件，服务端分批删除；空筛选必须显式确认
// @Tags 通用操作
// @Accept json
// @Produce json
// @Param request body models.DeleteBySearchRequest true "删除请求参数"
// @Success 200 {object} response.Response
// @Router /api/assets/common/delete_by_search [post]
func DeleteBySearch(c *gin.Context) {
	var req models.DeleteBySearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	deleted, err := commonService.DeleteBySearch(c, &req)
	if err != nil {
		switch err {
		case common.ErrInvalidCollection:
			response.NotFound(c, "api.not_found", err)
		case common.ErrNeedConfirmAll:
			response.BadRequest(c, "api.bad_request", err)
		case common.ErrSearchIgnored:
			// 条件写错 ≠ 没条件：必须报错，不能让「筛选没生效」被当成「清空集合」执行
			response.BadRequest(c, "api.invalid_params", errors.New("搜索/筛选条件没有解析出任何条件（字段名或语法不支持），已拒绝执行"))
		default:
			logger.Error(fmt.Sprintf("delete_by_search error: %v", err))
			response.InternalServerError(c, "api.error", err)
		}
		return
	}

	response.Success(c, gin.H{"deleted": deleted}, "api.success")
}

// AddTag 添加标签
// @Summary 添加标签
// @Description 为指定文档添加标签
// @Tags 通用操作
// @Accept json
// @Produce json
// @Param request body common.TagRequest true "标签请求参数"
// @Success 200 {object} response.Response
// @Router /api/assets/common/add_tag [post]
// mapMutationError 通用写操作（打标签/删标签/改状态）的错误映射。
//
// 之前三个 handler 各写一份 switch，还靠 strings.Contains(err.Error(), "no documents in result")
// 判断「文档不存在」—— 驱动换文案就失效；UpdateStatus 更是漏了这条，传不存在的 id 会回 200。
// 现在统一走 errors.Is(err, mongo.ErrNoDocuments)，repo 层也已把「匹配 0 条」转成这个错误。
func mapMutationError(c *gin.Context, err error, kind, id string) {
	switch {
	case err == nil:
		return
	case errors.Is(err, common.ErrInvalidRequest), errors.Is(err, common.ErrInvalidID):
		response.NotFound(c, "api.not_found", err)
	case errors.Is(err, mongo.ErrNoDocuments), strings.Contains(err.Error(), "no documents in result"):
		response.NotFound(c, "api.not_found", fmt.Errorf("%s 不存在: %s", kind, id))
	default:
		logger.Error(fmt.Sprintf("common mutation error (%s/%s): %v", kind, id, err))
		response.InternalServerError(c, "api.error", err)
	}
}

func AddTag(c *gin.Context) {
	var req models.TagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if err := commonService.AddTag(c, &req); err != nil {
		mapMutationError(c, err, req.Type, req.ID)
		return
	}

	response.Success(c, map[string]string{"type": req.Type, "id": req.ID, "tag": req.Tag}, "api.success")
}

// DeleteTag 删除标签
// @Summary 删除标签
// @Description 从指定文档中删除标签
// @Tags 通用操作
// @Accept json
// @Produce json
// @Param request body common.TagRequest true "标签请求参数"
// @Success 200 {object} response.Response
// @Router /api/common/delete_tag [post]
func DeleteTag(c *gin.Context) {
	var req models.TagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if err := commonService.DeleteTag(c, &req); err != nil {
		mapMutationError(c, err, req.Type, req.ID)
		return
	}

	response.Success(c, map[string]string{"type": req.Type, "id": req.ID, "tag": req.Tag}, "api.success")
}

// UpdateStatus 更新状态
// @Summary 更新状态
// @Description 更新指定文档的状态
// @Tags 通用操作
// @Accept json
// @Produce json
// @Param request body common.StatusRequest true "状态请求参数"
// @Success 200 {object} response.Response
// @Router /api/common/update_status [post]
func UpdateStatus(c *gin.Context) {
	var req models.StatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	if err := commonService.UpdateStatus(c, &req); err != nil {
		mapMutationError(c, err, req.Type, req.ID)
		return
	}

	response.Success(c, nil, "api.success")
}

// AttachTotal 给列表响应补上 total，口径与 /api/assets/common/total 完全一致：
// 内部走同一个 TotalData（asset 用 BuildSearchQuery，其余走 helper.GetSearchQuery），
// 所以列表里的 total 与总数接口不会各算一套。
// 统计失败时只回 list —— 前端拿不到 total 会回落到总数接口，行为与老版本一致。
func AttachTotal(c *gin.Context, index string, query models.SearchRequest, payload gin.H) gin.H {
	query.Index = index
	total, err := commonService.TotalData(c.Request.Context(), &query)
	if err != nil {
		return payload
	}
	payload["total"] = total
	return payload
}

// TotalData 获取总数
// @Summary 获取总数
// @Description 获取指定集合的数据总数
// @Tags 通用操作
// @Accept json
// @Produce json
// @Param request body common.TotalRequest true "总数请求参数"
// @Success 200 {object} response.Response
// @Router /api/assets/common/total [post]
func TotalData(c *gin.Context) {
	var req models.SearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "api.bad_request", err)
		return
	}

	count, err := commonService.TotalData(c.Request.Context(), &req)
	if err != nil {
		switch err {
		case common.ErrInvalidCollection:
			response.NotFound(c, "api.not_found", err)
		default:
			response.InternalServerError(c, "api.error", err)
		}
		return
	}

	response.Success(c, gin.H{"total": count}, "api.success")
}
