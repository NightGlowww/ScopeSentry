package mcp

// 测绘容量对 Agent 开放（2026-12-02）。
//
// 被问「还要扫多久 / 为什么慢 / 还有多少没扫」时，之前只能人去跑 ops 脚本、或者凭感觉回答。
// 这里把同一组数字放进 MCP，且用 Go 的 publicsuffix 做可注册域归并 —— 库里的 rootDomain
// 字段混着 qaa.priceline.com 这种三段主机名，直接 distinct 会把房源算高 3.8 倍
// （实测 8329 vs 2192），ops 脚本里的启发式归并只能算近似。

import (
	"context"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/Autumn-27/ScopeSentry/internal/services/mapping"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const getMappingStatusToolDesc = `测绘容量：还有多少根域没扫、跑得多快、预计多久扫完。

回答「资产发现太慢 / 还要扫多久」这类问题时先看它，不要凭任务列表猜。

返回字段：
- roots: { inLibrary, registrable, scanned, neverScanned, dirty }
  inLibrary = subdomain.rootDomain 去重个数；registrable = 归并到可注册域后的个数；
  scanned = 作为任务目标出现过的可注册域；neverScanned = 库里发现过但从没主动测绘过；
  dirty = 归一化时被丢弃的脏值（null / 无点 / 非法）。
- rate: { finished24h, tasksPerHour, etaDays }（etaDays = neverScanned / tasksPerHour / 24）
- quality: { windowHours, finishedWindow, lowYieldWindow, lowYieldPct, finishedAll, lowYieldAll }
  lowYieldPct 是**最近 windowHours 小时**窗口内「完成后 asset=0 且子域<=2」的占比；
  历史全量在 lowYieldAll / finishedAll。用全量口径会被旧策略的任务压着 ——
  2026-12-03 实测：全量 43.1%，而策略切换后（18:05 起）那一段是 0%；
  窗口仍然会包含切换前的任务，所以判断策略好坏要按**策略生效时间**切窗，不能只看这个百分比。
- queue: { pending, running }
- samples: 最多 5 个未扫根域（便于人工抽查）`

type mappingStatusInput struct {
	SampleLimit int `json:"sampleLimit,omitempty" jsonschema:"上限 20；未扫根域的抽样条数（默认 5）"`
}

func getMappingStatus(ctx context.Context, _ *mcp.CallToolRequest, in mappingStatusInput) (*mcp.CallToolResult, any, error) {
	if mongodb.DB == nil {
		return errorResult("数据库未就绪", nil)
	}
	st, err := mapping.StatusOf(ctx, in.SampleLimit)
	if err != nil {
		return errorResult("计算测绘容量失败", err)
	}
	return jsonToolResult(st)
}
