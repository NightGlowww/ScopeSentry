package mcp

// 漏洞隔离区的读与处置（2026-11-30）。
//
// 自动核验挡下的候选落进 vulnerabilityQuarantine 之后，MCP 侧此前一个工具都没有：
// Agent 只能在 quality-report 里看到一个总数，既不能看是哪几条、也不能判断是真是假。
// 这一对工具把「看 + 处置」补上，与 REST /api/assets/vulnerability/quarantine/* 同语义。

import (
	"context"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/services/vulnverify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const listVulnQuarantineToolDesc = `分页列出漏洞隔离区记录（自动核验挡下的候选），对应 POST /api/assets/vulnerability/quarantine/list。

为什么要单独一个工具：候选被挡下后只留在 vulnerabilityQuarantine 里，
此前没有任何读入口——只能在 quality-report 看到一个总数（线上 85 条），
分不清是「真误报」还是「证据没取到」，也就无法决定要不要人工复核。

入参：
- keyword: 对 url / vulname / matched 模糊搜索
- reason: 隔离原因精确匹配，如 evidence-unverified-20261124、jev: false_positive、no http block matcher satisfied
- level: high / medium / low / info
- taskName: 按产生它的任务名过滤
- status: 1 未处理 / 6 已处理（reject 之后）；不传表示全部
- pageIndex / pageSize: 默认 1 / 20，pageSize 上限 200

返回每条含 url、vulname、matched、level、reason、time、quarantinedAt、taskName、hash。`

type listVulnQuarantineInput struct {
	Keyword   string `json:"keyword,omitempty" jsonschema:"按 url / vulname / matched 模糊搜索"`
	Reason    string `json:"reason,omitempty" jsonschema:"隔离原因精确匹配，如 evidence-unverified-20261124"`
	Level     string `json:"level,omitempty" jsonschema:"风险等级：high / medium / low / info"`
	TaskName  string `json:"taskName,omitempty" jsonschema:"按产生它的任务名过滤"`
	Status    *int   `json:"status,omitempty" jsonschema:"1 未处理 / 6 已处理；不传表示全部"`
	PageIndex int    `json:"pageIndex,omitempty" jsonschema:"页码，默认 1"`
	PageSize  int    `json:"pageSize,omitempty" jsonschema:"每页条数，默认 20，最大 200"`
}

func listVulnerabilityQuarantine(ctx context.Context, _ *mcp.CallToolRequest, input listVulnQuarantineInput) (*mcp.CallToolResult, any, error) {
	reqPi, reqPs := input.PageIndex, input.PageSize
	pi, ps := reqPi, reqPs
	capPageSize(&pi, &ps)
	list, total, err := vulnverify.ListQuarantine(ctx, vulnverify.QuarantineQuery{
		Keyword:   strings.TrimSpace(input.Keyword),
		Reason:    strings.TrimSpace(input.Reason),
		Level:     strings.TrimSpace(input.Level),
		TaskName:  strings.TrimSpace(input.TaskName),
		Status:    input.Status,
		PageIndex: pi,
		PageSize:  ps,
	})
	if err != nil {
		return errorResult("获取隔离区记录失败", err)
	}
	return jsonToolResult(withPagingMeta(ginH{"list": list, "total": total}, reqPi, reqPs, pi, ps))
}

const triageVulnQuarantineToolDesc = `处置漏洞隔离区记录，对应 POST /api/assets/vulnerability/quarantine/triage。

三个动作的语义（与 Web 端一致，且都可逆）：
- confirm: 从隔离区移回 vulnerability 集合，status=5 已确认、statusSource=human、写 confirmedBy/confirmedAt；
  以 hash 去重（同一条候选不会被确认成两份记录）
- reject: 留在隔离区但标记 status=6 已处理，保留 reason 与 rejectedBy/At 便于回溯
- reopen: 回到 status=1 未处理，重新进入待复核队列

回执给出真实改到的数量（confirmed / rejected / reopened），不拿请求条数冒充结果；
不存在的 id 收进 missing，不静默当成功。`

type triageVulnQuarantineInput struct {
	IDs      []string `json:"ids" jsonschema:"隔离区记录 id 列表（list_vulnerability_quarantine 返回的 id），去重后 1-100 个"`
	Action   string   `json:"action" jsonschema:"处置动作：confirm（放回看板）/ reject（标记已处理）/ reopen（回到待复核）"`
	Operator string   `json:"operator,omitempty" jsonschema:"操作者标识，默认 mcp；写进 confirmedBy/rejectedBy 便于追责"`
}

func triageVulnerabilityQuarantine(ctx context.Context, _ *mcp.CallToolRequest, input triageVulnQuarantineInput) (*mcp.CallToolResult, any, error) {
	ids := make([]string, 0, len(input.IDs))
	seen := map[string]struct{}{}
	for _, id := range input.IDs {
		v := strings.TrimSpace(id)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		ids = append(ids, v)
	}
	if len(ids) == 0 {
		return errorResult("ids 不能为空", nil)
	}
	if len(ids) > 100 {
		return errorResult("一次最多处置 100 条", nil)
	}
	if _, err := vulnverify.NormalizeTriageAction(input.Action); err != nil {
		return errorResult(err.Error(), nil)
	}
	operator := strings.TrimSpace(input.Operator)
	if operator == "" {
		operator = "mcp"
	}
	res, err := vulnverify.TriageQuarantine(ctx, ids, input.Action, operator)
	if err != nil {
		return errorResult("处置隔离区记录失败", err)
	}
	if res.Confirmed+res.Rejected+res.Reopened == 0 && len(res.Missing) == len(ids) {
		return errorResult("没有匹配的隔离区记录（id 不存在或已放回看板）", nil)
	}
	return jsonToolResult(res)
}
