package mcp

// 产出质量看板对 Agent 开放（2026-11-30）。
//
// 与 Web 端同源（system.BuildQualityReport）：24h 任务产出、漏洞/隔离区分布、LLM 判定、
// 吞吐与延迟（中位/ P90 墙钟、每小时完成数、资产与子域增量）。
//
// 为什么 Agent 需要：被问「现在扫得怎么样 / 为什么没产出」时，
// 这些数字能直接回答，不用人去界面上抄。

import (
	"context"

	systemhandler "github.com/Autumn-27/ScopeSentry/internal/api/handlers/system"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const getQualityReportToolDesc = `产出质量与吞吐看板，对应 GET /api/system/quality-report。

返回字段：
- tasks: { created24h, finished24h }（已排除「排队过期」被标记失败的任务）
- throughput: { finished24h, failed24h, medianMinutes, p90Minutes, tasksPerHour, assets24h, subdomains24h, sampled }
  墙钟口径 = creatTime → endTime（含排队），这是用户实际等待时长
- vulnerabilities: { total, new24h, byLevel24h, byLevelAll }
- quarantine: { total, byReason, topTemplates }（自动核验挡下的候选）
- evidence: { details, withRequest, withResponse }（请求/响应原文完整度）
- uniqueness: { subdomainTotal, duplicateGroups, duplicateExtra, duplicatePct }
  同一 host 每次扫描 IP 变了就新插一条 → 子域总数会虚高；这里给出重复率（只测量，不删数据）
- llm: { confirmed, needsHuman, rejected, unjudged }
- alerts: 当前活跃的断流告警（watchdog 写入）`

func getQualityReport(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	return jsonToolResult(systemhandler.BuildQualityReport(ctx))
}
