package mcp

// 结果集（result_set）：把一批目标串存下来，之后能原样取回、也能直接拿去建任务。
//
// 对标 ARL-Next 的 assetSite/site 的 save_result_set。上游把它定位成「保存选中项」，
// 我们的 create_scan_task(targetTp=select) 只覆盖「选完立刻扫」——选完就散了。
// 这里补的是那一步持久化，并让 create_scan_task 能直接用 resultSetId 当目标。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/repositories/resultset"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var newResultSetRepo = func() resultset.Repository { return resultset.NewRepository() }

func resultSetRepo() resultset.Repository { return newResultSetRepo() }

// normalizeResultSetItems 去空、去重、保留顺序。重复目标会让任务里出现重复扫描。
func normalizeResultSetItems(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

type createResultSetInput struct {
	Items []string `json:"items" jsonschema:"目标串列表（URL / 域名 / IP 均可），会去空去重；上限 5000 条"`
	Type  string   `json:"type,omitempty" jsonschema:"来源维度标注，如 asset_site / subdomain / UrlScan / RootDomain；只作说明，不影响行为"`
	Note  string   `json:"note,omitempty" jsonschema:"备注，说明这批目标是什么（例如「11 月外网暴露面」）"`
}

func createResultSet(ctx context.Context, _ *mcp.CallToolRequest, input createResultSetInput) (*mcp.CallToolResult, any, error) {
	items := normalizeResultSetItems(input.Items)
	if len(items) == 0 {
		return errorResult("items 不能为空（去空去重后一条都不剩）", nil)
	}
	if len(items) > models.ResultSetMaxItems {
		return errorResult(fmt.Sprintf("items 超过上限 %d 条（收到 %d 条）", models.ResultSetMaxItems, len(items)), nil)
	}
	rs := &models.ResultSet{
		Items:     items,
		Type:      strings.TrimSpace(input.Type),
		Total:     len(items),
		Note:      strings.TrimSpace(input.Note),
		CreatedBy: "mcp",
		CreatedAt: time.Now(),
	}
	id, err := resultSetRepo().Create(ctx, rs)
	if err != nil {
		return errorResult("保存结果集失败", err)
	}
	return jsonToolResult(ginH{
		"resultSetId": id, "total": len(items), "type": rs.Type, "note": rs.Note,
		"hint": "用 get_result_set 取回完整 items；用 create_scan_task(resultSetId=…) 直接按这批目标建任务",
	})
}

type getResultSetInput struct {
	ID string `json:"id" jsonschema:"结果集 ID（create_result_set 返回的 resultSetId）"`
}

func getResultSet(ctx context.Context, _ *mcp.CallToolRequest, input getResultSetInput) (*mcp.CallToolResult, any, error) {
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return errorResult("id 不能为空", nil)
	}
	rs, err := resultSetRepo().GetByID(ctx, id)
	if err != nil {
		return errorResult("结果集不存在或 ID 非法", err)
	}
	return jsonToolResult(ginH{
		"id": rs.ID, "type": rs.Type, "total": rs.Total, "note": rs.Note,
		"createdAt": rs.CreatedAt.Format(time.RFC3339), "items": rs.Items,
	})
}

type listResultSetsInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"最多返回几条，默认 50，最大 200"`
}

func listResultSets(ctx context.Context, _ *mcp.CallToolRequest, input listResultSetsInput) (*mcp.CallToolResult, any, error) {
	list, err := resultSetRepo().List(ctx, input.Limit)
	if err != nil {
		return errorResult("列出结果集失败", err)
	}
	return jsonToolResult(ginH{"list": list, "total": len(list),
		"note": "列表只回元信息；items 请用 get_result_set 取"})
}

type deleteResultSetInput struct {
	ID      string   `json:"id" jsonschema:"结果集 ID；与 ids 二选一"`
	IDs     []string `json:"ids,omitempty" jsonschema:"批量删除的 ID 列表"`
	Confirm bool     `json:"confirm" jsonschema:"必须为 true（删除不可恢复，防止误删）"`
}

func deleteResultSet(ctx context.Context, _ *mcp.CallToolRequest, input deleteResultSetInput) (*mcp.CallToolResult, any, error) {
	if !input.Confirm {
		return errorResult("删除结果集需要 confirm=true", nil)
	}
	ids := input.IDs
	if strings.TrimSpace(input.ID) != "" {
		ids = append([]string{input.ID}, ids...)
	}
	if len(ids) == 0 {
		return errorResult("id 与 ids 不能都为空", nil)
	}
	deleted, missing := 0, []string{}
	for _, id := range ids {
		ok, err := resultSetRepo().DeleteByID(ctx, strings.TrimSpace(id))
		if err != nil || !ok {
			missing = append(missing, id)
			continue
		}
		deleted++
	}
	return jsonToolResult(ginH{"deleted": deleted, "missing": missing, "ok": deleted > 0})
}
