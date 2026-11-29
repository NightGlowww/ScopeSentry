//go:build integration

package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson"
)

// POC 的增改删写往返（2026-11-30 写面闭环）：之前 MCP 只有 list/get/set_poc_state，
// 自动扫出候选漏洞后想补一条模板规则只能等人去界面粘。
//
// 走真实 MCP 协议栈 + 真 Mongo；模板 id 带时间戳，跑完自己删干净。
func TestPocWriteRoundTrip(t *testing.T) {
	if mongodb.DB == nil {
		t.Skip("mongo not initialized")
	}
	cs := newTestClient(t)
	tplID := fmt.Sprintf("it-poc-%d", time.Now().UnixNano())
	col := mongodb.DB.Collection("pocresult")
	t.Cleanup(func() { _, _ = col.DeleteMany(context.Background(), bson.M{"id": tplID}) })

	first := "id: " + tplID + "\ninfo:\n  name: it-poc-original\n  severity: low\n  tags: it,test\n"
	addOut := callJSON(t, cs, "add_poc", map[string]any{"template": first})
	pocID, _ := addOut["id"].(string)
	if pocID == "" {
		t.Fatalf("add_poc 没回 id: %v", addOut)
	}
	if got, _ := addOut["templateId"].(string); got != tplID {
		t.Fatalf("templateId = %q, want %q", got, tplID)
	}

	// 同一份再 add 一次：必须报错并指向 update_poc，而不是静默建出第二条
	if !deleteCallIsError(t, cs, "add_poc", map[string]any{"template": first}) {
		t.Fatal("重复 add 必须报错（提示改用 update_poc）")
	}

	// 没有 id 的模板：必须回滚，不能在库里留一条扫不起来的死记录
	if !deleteCallIsError(t, cs, "add_poc", map[string]any{"template": "info:\n  name: no-id-template\n"}) {
		t.Fatal("缺 id 的模板必须被拒")
	}
	if n, err := col.CountDocuments(context.Background(), bson.M{"name": "no-id-template"}); err != nil || n != 0 {
		t.Fatalf("缺 id 的模板没回滚干净（剩 %d 条, err=%v）", n, err)
	}

	// 只有 id 没有 info.name 的模板：同样回滚（列表里会出现一条没名字、看不懂的记录）
	if !deleteCallIsError(t, cs, "add_poc", map[string]any{"template": "id: " + tplID + "-noname\n"}) {
		t.Fatal("缺 info.name 的模板必须被拒")
	}
	if n, err := col.CountDocuments(context.Background(), bson.M{"id": tplID + "-noname"}); err != nil || n != 0 {
		t.Fatalf("缺 info.name 的模板没回滚干净（剩 %d 条, err=%v）", n, err)
	}

	// update_poc 全量替换，回读 name/level 作为生效证据
	second := "id: " + tplID + "\ninfo:\n  name: it-poc-updated\n  severity: high\n  tags: it\n"
	upOut := callJSON(t, cs, "update_poc", map[string]any{"id": pocID, "template": second})
	if got, _ := upOut["name"].(string); got != "it-poc-updated" {
		t.Fatalf("update 后 name = %q, want it-poc-updated（回执 %v）", got, upOut)
	}
	if got, _ := upOut["level"].(string); got != "high" {
		t.Fatalf("update 后 level = %q, want high", got)
	}

	// YAML 写错：拒绝且不半更新
	if !deleteCallIsError(t, cs, "update_poc", map[string]any{"id": pocID, "template": "id: [unclosed\n"}) {
		t.Fatal("非法 YAML 必须被拒")
	}
	back := callJSON(t, cs, "get_poc", map[string]any{"id": pocID})
	if got, _ := back["name"].(string); got != "it-poc-updated" {
		t.Fatalf("非法 YAML 之后内容被改坏了：name = %q", got)
	}

	// 缺 confirm 一律不执行（confirm 无 omitempty → 键不传在 schema 层就被拒），
	// 传 confirm=false 则由工具内 RequireConfirm 拒。两条路都要走到。
	if _, err := deleteCall(cs, "delete_pocs", map[string]any{"ids": []string{pocID}}); err == nil || !strings.Contains(err.Error(), "confirm") {
		t.Fatalf("delete_pocs 缺 confirm 必须在 schema 层被拒，实际 err=%v", err)
	}
	if !deleteCallIsError(t, cs, "delete_pocs", map[string]any{"ids": []string{pocID}, "confirm": false}) {
		t.Fatal("delete_pocs confirm=false 必须拒绝")
	}
	delOut := callJSON(t, cs, "delete_pocs", map[string]any{"ids": []string{pocID}, "confirm": true})
	if got := deleteNumOf(delOut["deleted"]); got != 1 {
		t.Fatalf("deleted = %v, want 1（回执 %v）", delOut["deleted"], delOut)
	}
	isErr, text := deleteCallRaw(t, cs, "get_poc", map[string]any{"id": pocID})
	if !isErr {
		t.Fatalf("删除后 get_poc 仍能读到，说明没真删: %s", text)
	}
	if !strings.Contains(text, "不存在") && !strings.Contains(text, "not found") {
		t.Fatalf("删除后 get_poc 的错误应当说明不存在，实际: %s", text)
	}
}

// deleteCallRaw 需要一个「不因 IsError 而 Fatal」的调用：删除后的回读必须能拿到错误正文。
func deleteCallRaw(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (bool, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	var text string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	return res.IsError, text
}
