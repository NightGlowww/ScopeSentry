package system

// 测绘候选房源（2026-12-02）：把「库里发现过、但从没主动测绘过的可注册域」暴露出来。
//
// mapping_feeder 在 prod 上每 15 分钟补一批任务。它原本自己从 roots.txt + 库内聚合挑候选，
// 归并口径是 Python 的启发式（取最后两段），与 PSL 不一致 —— 同一个「还有多少没扫」，
// 界面/ MCP 报 2047，feeder 能挑的却是另一批。这里让 feeder 直接消费服务端的口径。

import (
	"context"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/api/response"
	"github.com/Autumn-27/ScopeSentry/internal/services/mapping"
	"github.com/gin-gonic/gin"
)

type mappingCandidatesRequest struct {
	Limit int `json:"limit"`
	// Days 是重扫窗口（天）。默认 3，与 feeder 的 --rescan-days 对齐。
	// 不传时用默认值：老的调用方（不加参数）行为不变，仍能拿到候选。
	Days int `json:"days"`
}

// MappingCandidates 未测绘根域清单（按已知子域条数倒序）。
// @Summary 测绘候选房源
// @Tags 系统
// @Router /api/system/mapping-candidates [post]
func MappingCandidates(c *gin.Context) {
	var req mappingCandidatesRequest
	_ = c.ShouldBindJSON(&req)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	items, err := mapping.Candidates(ctx, req.Limit, req.Days)
	if err != nil {
		response.InternalServerError(c, "api.server_error", err)
		return
	}
	response.Success(c, gin.H{"items": items, "total": len(items)}, "api.success")
}
