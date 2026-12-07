package mcp

// 项目「改」的入口（2026-11-30 补齐）。
//
// 在此之前 MCP 只有 create_project / delete_projects：改名、加标签、换模板都得走 Web 端，
// 或者「删了再建」——后者会把项目 ID 换掉，任务归属、绑定关系全部要重接。
// 这是典型「只能建不能改」的缺口，写工具的闭环要求一对一，不只是有成对删除。

import (
	"context"
	"errors"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/mongo"
)

const updateProjectToolDesc = `修改项目（对应 POST /api/project/update）。只传要改的字段，其余保持不变。

为什么要强调「其余保持不变」：REST 的 update 是整条替换——只传 name 会把 tag/target/ignore 等清空。
这个工具先读当前项目、再合并你传的字段，所以是真正的局部更新。

入参（除 id 外都可选）：
- id：项目 ObjectID（list_projects 返回的 id），必填
- name：新名称（不能为空；重名会报错）
- tag / logo / target / ignore / template / duplicates / node / hour / allNode / scheduledTasks

回执返回更新后的项目（读回确认），不是空 ok。`

type updateProjectInput struct {
	ID             string   `json:"id" jsonschema:"项目 ObjectID（list_projects 返回的 id），必填"`
	Name           *string  `json:"name,omitempty" jsonschema:"新名称（不能为空；重名会报错）"`
	Tag            *string  `json:"tag,omitempty" jsonschema:"项目标签"`
	Logo           *string  `json:"logo,omitempty" jsonschema:"项目图标"`
	Target         *string  `json:"target,omitempty" jsonschema:"扫描目标（多行/逗号分隔）"`
	Ignore         *string  `json:"ignore,omitempty" jsonschema:"排除规则"`
	Template       *string  `json:"template,omitempty" jsonschema:"默认扫描模板名或 ID"`
	Duplicates     *string  `json:"duplicates,omitempty" jsonschema:"去重策略"`
	Node           []string `json:"node,omitempty" jsonschema:"节点列表；不传表示保持不变（传 [] 才清空）"`
	Hour           *int     `json:"hour,omitempty" jsonschema:"周期小时数"`
	AllNode        *bool    `json:"allNode,omitempty" jsonschema:"是否全部节点"`
	ScheduledTasks *bool    `json:"scheduledTasks,omitempty" jsonschema:"是否启用周期任务"`
}

func updateProject(ctx context.Context, _ *mcp.CallToolRequest, input updateProjectInput) (*mcp.CallToolResult, any, error) {
	if d.projectService == nil {
		return errorResult("项目服务未初始化", nil)
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return errorResult("id 不能为空", nil)
	}
	c := ginContext(ctx)
	cur, err := d.projectService.FindByID(ctx, id)
	if err != nil {
		return errorResult("读取项目失败", err)
	}
	if cur == nil {
		return errorResult("项目不存在: "+id, nil)
	}
	// 项目目标不在 project 文档里，而在独立的 targets 集合（GetProjectContent 也是单独取的）。
	// 所以不能用 cur.Target 当底——它永远是空串，而 REST 的 update 会 UpsertProjectTarget(id, "")，
	// 等于把项目的目标清单清空（2026-11-30 实测：改一次 tag，target 就没了）。
	curTarget, terr := d.projectService.GetTarget(c, id)
	if terr != nil {
		if !errors.Is(terr, mongo.ErrNoDocuments) {
			return errorResult("读取项目目标失败", terr)
		}
		// 老项目可能还没有 ProjectTargetData 记录，按空目标处理（与 SyncTargets 口径一致）
		curTarget = ""
	}
	// 以库里的现有值为底，只覆盖调用方明确给出的字段：
	// REST 的 update 是整条替换，直接把它当成「局部更新」用会静默清空别的字段。
	req := &models.UpdateProject{
		ID:             id,
		Name:           cur.Name,
		Tag:            cur.Tag,
		Logo:           cur.Logo,
		Target:         curTarget,
		ScheduledTasks: cur.ScheduledTasks,
		Hour:           cur.Hour,
		AllNode:        cur.AllNode,
		Node:           cur.Node,
		Duplicates:     cur.Duplicates,
		Ignore:         cur.Ignore,
		Template:       cur.Template,
		Tp:             cur.Tp,
		RootDomains:    cur.RootDomains,
		AssetCount:     cur.AssetCount,
	}
	if input.Name != nil {
		req.Name = strings.TrimSpace(*input.Name)
	}
	if strings.TrimSpace(req.Name) == "" {
		return errorResult("name 不能为空（空名字在列表里就是一张没有标题的卡片）", nil)
	}
	if input.Tag != nil {
		req.Tag = *input.Tag
	}
	if input.Logo != nil {
		req.Logo = *input.Logo
	}
	if input.Target != nil {
		req.Target = *input.Target
	}
	if input.Ignore != nil {
		req.Ignore = *input.Ignore
	}
	if input.Template != nil {
		req.Template = *input.Template
	}
	if input.Duplicates != nil {
		req.Duplicates = *input.Duplicates
	}
	if input.Node != nil {
		req.Node = input.Node
	}
	if input.Hour != nil {
		req.Hour = *input.Hour
	}
	if input.AllNode != nil {
		req.AllNode = *input.AllNode
	}
	if input.ScheduledTasks != nil {
		req.ScheduledTasks = *input.ScheduledTasks
	}
	if err := d.projectService.UpdateProject(c, req); err != nil {
		return errorResult("修改项目失败", err)
	}
	// 回读一次：只回 ok 的话，调用方没法确认「没被清掉的字段真的还在」
	after, err := d.projectService.FindByID(ctx, id)
	if err != nil || after == nil {
		return jsonToolResult(ginH{"ok": true, "id": id, "note": "更新成功，但回读失败；请用 list_projects 复核"})
	}
	return jsonToolResult(ginH{"ok": true, "project": after})
}
