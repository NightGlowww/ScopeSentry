package mcp

// GitHub 情报的处置面：研判状态 + 周期任务生命周期。
//
// 只读的 list_github_results 能让 Agent 回答「有哪些泄露」，但答不了
// 「这条我确认了」「这个任务在乱跑，停掉」—— 处置链路在 MCP 侧断在第一步。

import (
	"context"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type triageGithubResultsInput struct {
	IDs      []string `json:"ids" jsonschema:"结果 id 列表（list_github_results 返回的 id），至少一个"`
	Status   string   `json:"status" jsonschema:"研判状态：new（重置）/ triaged（已确认）/ ignored（已忽略）"`
	Operator string   `json:"operator,omitempty" jsonschema:"研判人标识，默认 mcp；用于事后追责"`
}

// triageStatusAlias 允许自然语言式写法，但仍只落到三个受控值。
// 不直接透传字符串：库里 status 是筛选条件，写进一个拼错的值等于这条结果永远筛不到。
var triageStatusAlias = map[string]string{
	"new":     models.GithubResultStatusNew,
	"triaged": models.GithubResultStatusTriaged,
	"ignored": models.GithubResultStatusIgnored,
	"confirm": models.GithubResultStatusTriaged,
	"ignore":  models.GithubResultStatusIgnored,
}

func triageGithubResults(ctx context.Context, _ *mcp.CallToolRequest, input triageGithubResultsInput) (*mcp.CallToolResult, any, error) {
	if d.githubResultRepo == nil {
		return errorResult("GitHub 结果仓库未初始化", nil)
	}
	if len(input.IDs) == 0 {
		return errorResult("ids 不能为空", nil)
	}
	status, ok := triageStatusAlias[strings.ToLower(strings.TrimSpace(input.Status))]
	if !ok {
		return errorResult("status 只能是 new / triaged / ignored", nil)
	}
	operator := strings.TrimSpace(input.Operator)
	if operator == "" {
		operator = "mcp"
	}
	matched, modified, err := d.githubResultRepo.Triage(ctx, input.IDs, status, operator)
	if err != nil {
		return errorResult("研判失败", err)
	}
	// matched=0 → 一条都不存在。回 200 + updated:0 会让调用方以为「标好了」。
	if matched == 0 {
		return errorResult("没有匹配的结果（id 不存在或已删除）", nil)
	}
	return jsonToolResult(ginH{"matched": matched, "updated": modified, "status": status, "operator": operator})
}

type githubTaskIDsInput struct {
	IDs []string `json:"ids" jsonschema:"GitHub 任务 id 列表，至少一个"`
}

func stopGithubTasks(ctx context.Context, _ *mcp.CallToolRequest, input githubTaskIDsInput) (*mcp.CallToolResult, any, error) {
	if d.githubService == nil {
		return errorResult("GitHub 服务未初始化", nil)
	}
	if len(input.IDs) == 0 {
		return errorResult("ids 不能为空", nil)
	}
	matched, modified, err := d.githubService.StopTasks(ctx, input.IDs)
	if err != nil {
		return errorResult("暂停任务失败", err)
	}
	if matched == 0 {
		return errorResult("没有匹配的任务（id 不存在或已删除）", nil)
	}
	// modified=0 但 matched>0 是幂等成功：本来就是暂停态。
	return jsonToolResult(ginH{"matched": matched, "updated": modified, "state": models.GithubTaskStatePaused})
}

func recoverGithubTasks(ctx context.Context, _ *mcp.CallToolRequest, input githubTaskIDsInput) (*mcp.CallToolResult, any, error) {
	if d.githubService == nil {
		return errorResult("GitHub 服务未初始化", nil)
	}
	if len(input.IDs) == 0 {
		return errorResult("ids 不能为空", nil)
	}
	recovered, err := d.githubService.RecoverTasks(ctx, input.IDs)
	if err != nil {
		return errorResult("恢复任务失败", err)
	}
	return jsonToolResult(ginH{"recovered": recovered, "state": models.GithubTaskStateWaiting})
}

func deleteGithubTasks(ctx context.Context, _ *mcp.CallToolRequest, input githubTaskIDsInput) (*mcp.CallToolResult, any, error) {
	if d.githubService == nil {
		return errorResult("GitHub 服务未初始化", nil)
	}
	if len(input.IDs) == 0 {
		return errorResult("ids 不能为空", nil)
	}
	deleted, removed, err := d.githubService.DeleteTasks(ctx, input.IDs)
	if err != nil {
		return errorResult("删除任务失败", err)
	}
	if deleted == 0 {
		return errorResult("没有匹配的任务（id 不存在或已删除）", nil)
	}
	// 结果行跟着任务一起删（REST 同语义）；调用方要能从回执里看出删了多少条结果。
	return jsonToolResult(ginH{"deletedTasks": deleted, "removedResults": removed})
}

// listGithubTasksToolDesc 列出采集任务（写工具 stop/recover/delete 的读侧对端）
const listGithubTasksToolDesc = `列出 GitHub 采集/情报任务，对应 POST /api/github/task/list。

为什么它必须存在：stop_github_tasks / recover_github_tasks / delete_github_tasks 三个写工具
此前在 MCP 侧没有读工具，停完只能在 Web 端肉眼确认，写回执成了唯一凭据——这不叫闭环。

入参：
- state: 0 待开始 / 1 运行中 / 2 已暂停 / 3 已完成；不传表示全部（闭集外直接报错）
- type: code_leak / cve / hacker
- keyword: 任务名与查询语句模糊搜索
- scheduled: true 只看周期任务，false 只看一次性任务
- pageIndex / pageSize: 默认 1 / 20，pageSize 上限 200

返回 list 每项含 id、name、query、type、state、stats{scanned,newFound}、lastRunAt、nextRunAt。`

type listGithubTasksInput struct {
	State     *int   `json:"state,omitempty" jsonschema:"任务状态：0 待开始 / 1 运行中 / 2 已暂停 / 3 已完成；不传表示全部"`
	Type      string `json:"type,omitempty" jsonschema:"任务类型：code_leak / cve / hacker"`
	Keyword   string `json:"keyword,omitempty" jsonschema:"按任务名与查询语句模糊搜索"`
	Scheduled *bool  `json:"scheduled,omitempty" jsonschema:"只看周期任务（true）/ 只看一次性任务（false）；不传表示全部"`
	PageIndex int    `json:"pageIndex,omitempty" jsonschema:"页码，默认 1"`
	PageSize  int    `json:"pageSize,omitempty" jsonschema:"每页条数，默认 20，最大 200"`
}

// listGithubTasks 列出 GitHub 采集/情报任务（写工具 stop/recover/delete 的读侧对端）。
func listGithubTasks(ctx context.Context, _ *mcp.CallToolRequest, input listGithubTasksInput) (*mcp.CallToolResult, any, error) {
	if d.githubTaskRepo == nil {
		return errorResult("GitHub 任务仓库未初始化", nil)
	}
	// state 是库里的筛选条件：拼错的值只会静默返回空列表，看起来像「没有任务」
	if input.State != nil && (*input.State < 0 || *input.State > 3) {
		return errorResult("state 只能是 0/1/2/3（待开始/运行中/已暂停/已完成）", nil)
	}
	pi, ps := input.PageIndex, input.PageSize
	capPageSize(&pi, &ps)
	query := models.GithubTaskListQuery{
		State:     input.State,
		Type:      strings.TrimSpace(input.Type),
		Keyword:   strings.TrimSpace(input.Keyword),
		PageIndex: pi,
		PageSize:  ps,
	}
	if input.Scheduled != nil {
		query.ScheduledOnly = *input.Scheduled
	}
	list, total, err := d.githubTaskRepo.List(ctx, query)
	if err != nil {
		return errorResult("获取 GitHub 任务列表失败", err)
	}
	return jsonToolResult(ginH{"list": list, "total": total, "pageIndex": pi, "pageSize": ps})
}
