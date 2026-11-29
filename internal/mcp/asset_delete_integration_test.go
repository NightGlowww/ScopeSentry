//go:build integration

package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/ScopeSentry/internal/database/mongodb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 资产删除的写往返：insert → delete_assets → 库里查不到；再删一次幂等回 deleted=0。
//
// 为什么必须有这条：MCP 长期只能靠 delete_task(deleteAssets=true) 删「某个任务产出的那批」，
// 历史遗留噪声（旧任务、测试域名、被并入子域后残留的 asset）agent 一条都删不掉。
// 走真实 MCP 协议栈（schema + 反序列化 + 结果封装都在链路里），不直接调 handler。
func TestDeleteAssetsRoundTrip(t *testing.T) {
	if mongodb.DB == nil {
		t.Skip("mongo not initialized")
	}
	ctx := context.Background()
	cs := newTestClient(t)
	col := mongodb.DB.Collection("subdomain")
	marker := fmt.Sprintf("itdel%d", time.Now().UnixNano())

	seed := func(suffix string) string {
		oid := primitive.NewObjectID()
		doc := bson.M{
			"_id": oid, "host": fmt.Sprintf("%s-%s.example.com", marker, suffix),
			"domain": marker, "type": "A", "value": "127.0.0.1", "taskName": marker,
		}
		if _, err := col.InsertOne(ctx, doc); err != nil {
			t.Fatalf("seed subdomain: %v", err)
		}
		t.Cleanup(func() { _, _ = col.DeleteOne(context.Background(), bson.M{"_id": oid}) })
		return oid.Hex()
	}

	// 1) 缺 confirm 一律不执行。
	// confirm 没有 omitempty，所以「整个键都不传」在 schema 层就被打回（连 handler 都进不去）；
	// 「传 confirm=false」则由工具内的 RequireConfirm 拒。两条路都要走到，缺一不可。
	if _, err := deleteCall(cs, "delete_assets", map[string]any{
		"index": "subdomain", "ids": []string{seed("noconfirm")},
	}); err == nil || !strings.Contains(err.Error(), "confirm") {
		t.Fatalf("缺 confirm 必须在 schema 层被拒，实际 err=%v", err)
	}
	if !deleteCallIsError(t, cs, "delete_assets", map[string]any{
		"index": "subdomain", "ids": []string{seed("confirmfalse")}, "confirm": false,
	}) {
		t.Fatal("confirm=false 必须拒绝")
	}

	// 2) 正常删除：两条都在，deleted 必须等于 2
	id1, id2 := seed("a"), seed("b")
	out := callJSON(t, cs, "delete_assets", map[string]any{
		"index": "subdomain", "ids": []string{id1, id2}, "confirm": true,
	})
	if got := deleteNumOf(out["deleted"]); got != 2 {
		t.Fatalf("deleted = %v, want 2（回执: %v）", out["deleted"], out)
	}
	if n, err := col.CountDocuments(ctx, bson.M{"_id": bson.M{"$in": []primitive.ObjectID{
		deleteMustOID(t, id1), deleteMustOID(t, id2)}}}); err != nil || n != 0 {
		t.Fatalf("删除后库里仍有 %d 条（err=%v）", n, err)
	}

	// 3) 幂等：重复删除不报错，deleted=0 且带说明
	again := callJSON(t, cs, "delete_assets", map[string]any{
		"index": "subdomain", "ids": []string{id1}, "confirm": true,
	})
	if got := deleteNumOf(again["deleted"]); got != 0 {
		t.Fatalf("重复删除 deleted = %v, want 0", again["deleted"])
	}

	// 4) 按条件批量删：同前缀两条，search 命中即删
	seed("s1")
	seed("s2")
	res := callJSON(t, cs, "delete_assets_by_search", map[string]any{
		"index": "subdomain", "search": "domain=" + marker,
	})
	if got := deleteNumOf(res["deleted"]); got < 2 {
		t.Fatalf("按条件删除 deleted = %v, want >= 2（回执: %v）", res["deleted"], res)
	}
	if n, err := col.CountDocuments(ctx, bson.M{"taskName": marker}); err != nil || n != 0 {
		t.Fatalf("按条件删除后还剩 %d 条（err=%v）", n, err)
	}

	// 5) 空筛选等于清空集合：没有 confirmAll 必须拒绝
	if !deleteCallIsError(t, cs, "delete_assets_by_search", map[string]any{"index": "subdomain"}) {
		t.Fatal("空筛选必须要求 confirmAll")
	}
}

func deleteCall(cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, error) {
	return cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
}

func deleteCallIsError(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) bool {
	t.Helper()
	res, err := deleteCall(cs, name, args)
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res.IsError
}

func deleteMustOID(t *testing.T, hex string) primitive.ObjectID {
	t.Helper()
	oid, err := primitive.ObjectIDFromHex(hex)
	if err != nil {
		t.Fatalf("bad object id %q: %v", hex, err)
	}
	return oid
}

// deleteNumOf 只处理 JSON 反序列化后的 float64：mcp 回执是 JSON，数字一律 float64。
func deleteNumOf(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	if i, ok := v.(int); ok {
		return i
	}
	return -1
}
