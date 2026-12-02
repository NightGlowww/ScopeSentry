package system

// 测绘容量（2026-12-02）：给界面的「测绘进度」卡片用。
//
// 与 MCP 的 get_mapping_status 同一个实现（services/mapping.StatusOf），
// 界面和 Agent 看到的必须是同一组数字。

import (
	"context"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/services/mapping"
	"github.com/gin-gonic/gin"
)

// MappingStatus 测绘容量快照。
// @Summary 测绘进度
// @Tags 系统
// @Router /api/system/mapping-status [get]
func MappingStatus(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	st, err := mapping.StatusOf(ctx, 5)
	if err != nil {
		response.InternalServerError(c, "api.server_error", err)
		return
	}
	response.Success(c, st, "api.success")
}
