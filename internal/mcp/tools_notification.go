package mcp

// 通知通道对 Agent 开放（2026-12-02）。
//
// 之前配置段有了 get_config/save_config，但只覆盖「通知总配置」（开关与模板），
// 真正的通道列表（webhook / 邮件 / 机器人）在 /api/configuration/notification/{data,add,update,delete}
// 上，MCP 一个入口都没有。于是「扫完给我发个通知」这件事，Agent 只能让人上网页点。
//
// 读默认脱敏：通道的 url 里常带 ?key=…（企微/钉钉机器人）、data 里常带 token。
// 要让 Agent 看原文得显式 reveal=true —— 与 get_config 同一口径。

import (
	"context"
	"errors"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	confservice "github.com/Autumn-27/ScopeSentry/internal/services/configuration"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type listNotificationsInput struct {
	Reveal bool `json:"reveal,omitempty" jsonschema:"返回原始 url / data（默认 false：疑似密钥的部分被替换成 ***）"`
}

const listNotificationsToolDesc = `列出通知通道，对应 GET /api/configuration/notification/data。

返回 { list: [{ id, name, method, url, contentType, data, state }], total }。

默认脱敏：url 里的查询参数（key/token/access_token 等）与 data 里名字像密钥的字段都会被掩码，
只保留长度信息 —— 足够判断「这条通道配没配好」，又不把 webhook key 写进对话。
要看原文传 reveal=true。`

func listNotifications(ctx context.Context, _ *mcp.CallToolRequest, input listNotificationsInput) (*mcp.CallToolResult, any, error) {
	svc := confservice.NewService()
	list, err := svc.GetNotificationList(ginContext(ctx))
	if err != nil {
		return errorResult("获取通知列表失败", err)
	}
	out := make([]ginH, 0, len(list))
	for _, n := range list {
		item := ginH{
			"id": n.ID.Hex(), "name": n.Name, "method": n.Method,
			"contentType": n.ContentType, "state": n.State,
		}
		if input.Reveal {
			item["url"] = n.URL
			item["data"] = n.Data
		} else {
			item["url"] = maskURLSecrets(n.URL)
			item["data"] = maskValue(configSectionNotification, n.Data)
		}
		out = append(out, item)
	}
	return jsonToolResult(ginH{"list": out, "total": len(out), "masked": !input.Reveal})
}

// maskURLSecrets 只掩查询串里「值」的部分，保留主机与路径：
// Agent 仍能看出这是企微还是钉钉，但拿不到 key。
func maskURLSecrets(raw string) string {
	if raw == "" {
		return raw
	}
	q := strings.Index(raw, "?")
	if q < 0 {
		return raw
	}
	base, query := raw[:q], raw[q+1:]
	parts := strings.Split(query, "&")
	for i, kv := range parts {
		eq := strings.Index(kv, "=")
		if eq <= 0 || eq == len(kv)-1 {
			continue
		}
		// URL 上下文不要引号：key="***9 chars***" 读起来像值里真的带引号
		parts[i] = kv[:eq+1] + strings.Trim(maskOf(kv[eq+1:]), `"`)
	}
	return base + "?" + strings.Join(parts, "&")
}

type saveNotificationInput struct {
	ID          string `json:"id,omitempty" jsonschema:"通道 ObjectID；留空表示新建，传了表示改这条"`
	Name        string `json:"name,omitempty" jsonschema:"通道名称（新建必填）"`
	Method      string `json:"method,omitempty" jsonschema:"HTTP 方法，如 POST"`
	URL         string `json:"url,omitempty" jsonschema:"请求地址（新建必填）"`
	ContentType string `json:"contentType,omitempty" jsonschema:"Content-Type，如 application/json"`
	Data        string `json:"data,omitempty" jsonschema:"请求体模板"`
	State       *bool  `json:"state,omitempty" jsonschema:"是否启用；不传表示保持原值（新建时默认启用）"`
	Confirm     bool   `json:"confirm,omitempty" jsonschema:"必须显式传 true：保存会推送全部扫描节点刷新通知配置"`
}

const saveNotificationToolDesc = `新增或修改一条通知通道，对应 POST /api/configuration/notification/{add|update}。

- 不传 id：新建（name 与 url 必填）
- 传 id：改这条（只覆盖传了的字段，没传的保持原值）

保存即生效：服务端会推 RefreshConfig 给所有扫描节点，并重载内存里的通知清单。
必须 confirm=true —— 这条配置在扫描结束时真的会往外发请求。

返回 { id, created, readback }：readback 是脱敏后的回读，确认真的写进去了。`

func saveNotification(ctx context.Context, _ *mcp.CallToolRequest, input saveNotificationInput) (*mcp.CallToolResult, any, error) {
	if !input.Confirm {
		return errorResult(`拒绝执行: confirm is required: save_notification 会改通知通道并通知所有扫描节点，确认执行请在参数里显式传 "confirm": true`, nil)
	}
	svc := confservice.NewService()
	ginCtx := ginContext(ctx)

	if strings.TrimSpace(input.ID) == "" {
		if strings.TrimSpace(input.Name) == "" || strings.TrimSpace(input.URL) == "" {
			return errorResult("新建通道需要 name 与 url", nil)
		}
		state := true
		if input.State != nil {
			state = *input.State
		}
		n := models.Notification{
			Name: input.Name, Method: input.Method, URL: input.URL,
			ContentType: input.ContentType, Data: input.Data, State: state,
		}
		if err := svc.AddNotification(ginCtx, n); err != nil {
			return errorResult("新增通知通道失败", err)
		}
		// InsertOne 不保证回填 _id，按 name+url 找回刚写的那条（同名通道极少，找到就是它）
		created := findNotificationID(ctx, svc, input.Name, input.URL)
		return jsonToolResult(ginH{"created": true, "id": created, "name": input.Name})
	}

	if _, err := primitive.ObjectIDFromHex(input.ID); err != nil {
		return errorResult("id 不是合法的 ObjectID", err)
	}
	upd := models.UpdateNotification{ID: input.ID}
	if v, ok := pickNotification(existingNotification(ctx, svc, input.ID)); ok {
		upd = v
	} else {
		return errorResult("通知通道不存在: "+input.ID, nil)
	}
	if input.Name != "" {
		upd.Name = input.Name
	}
	if input.Method != "" {
		upd.Method = input.Method
	}
	if input.URL != "" {
		upd.URL = input.URL
	}
	if input.ContentType != "" {
		upd.ContentType = input.ContentType
	}
	if input.Data != "" {
		upd.Data = input.Data
	}
	if input.State != nil {
		upd.State = *input.State
	}
	if err := svc.UpdateNotification(ginCtx, upd); err != nil {
		if errors.Is(err, confservice.ErrNotificationNotFound) {
			return errorResult("通知通道不存在: "+input.ID, nil)
		}
		return errorResult("更新通知通道失败", err)
	}
	after := existingNotification(ctx, svc, input.ID)
	return jsonToolResult(ginH{"created": false, "id": input.ID, "readback": redactNotification(after)})
}

type deleteNotificationsInput struct {
	IDs     []string `json:"ids" jsonschema:"要删除的通知通道 ObjectID 列表"`
	Confirm bool     `json:"confirm,omitempty" jsonschema:"必须显式传 true：删除不可逆"`
}

const deleteNotificationsToolDesc = `按 id 批量删除通知通道，对应 POST /api/configuration/notification/delete。

需要 confirm=true。返回 { deleted, requested }：deleted 是真实删除条数，全部不存在时为 0
（不假成功）。删除后会推 RefreshConfig，节点侧的通知清单同步失效。`

func deleteNotifications(ctx context.Context, _ *mcp.CallToolRequest, input deleteNotificationsInput) (*mcp.CallToolResult, any, error) {
	if !input.Confirm {
		return errorResult(`拒绝执行: confirm is required: delete_notifications 删除不可逆，确认执行请在参数里显式传 "confirm": true`, nil)
	}
	if len(input.IDs) == 0 {
		return errorResult("ids 不能为空", nil)
	}
	svc := confservice.NewService()
	deleted, err := svc.DeleteNotifications(ginContext(ctx), input.IDs)
	if err != nil {
		return errorResult("删除通知通道失败", err)
	}
	if deleted == 0 {
		return errorResult("没有删除任何记录：这些 id 都不存在", nil)
	}
	return jsonToolResult(ginH{"deleted": deleted, "requested": len(input.IDs)})
}

// existingNotification 读一条通道；不存在返回 nil（不改用 FindOne 直接报错，
// 让调用方自己决定是「新建」还是「404」）。
func existingNotification(ctx context.Context, svc *confservice.Service, id string) *models.Notification {
	list, err := svc.GetNotificationList(ginContext(ctx))
	if err != nil {
		return nil
	}
	for i := range list {
		if list[i].ID.Hex() == id {
			return &list[i]
		}
	}
	return nil
}

func pickNotification(n *models.Notification) (models.UpdateNotification, bool) {
	if n == nil {
		return models.UpdateNotification{}, false
	}
	return models.UpdateNotification{
		ID: n.ID.Hex(), Name: n.Name, Method: n.Method, URL: n.URL,
		ContentType: n.ContentType, Data: n.Data, State: n.State,
	}, true
}

func findNotificationID(ctx context.Context, svc *confservice.Service, name, url string) string {
	list, err := svc.GetNotificationList(ginContext(ctx))
	if err != nil {
		return ""
	}
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Name == name && list[i].URL == url {
			return list[i].ID.Hex()
		}
	}
	return ""
}

func redactNotification(n *models.Notification) ginH {
	if n == nil {
		return nil
	}
	return ginH{
		"id": n.ID.Hex(), "name": n.Name, "method": n.Method,
		"url": maskURLSecrets(n.URL), "contentType": n.ContentType,
		"data": maskValue(configSectionNotification, n.Data), "state": n.State,
	}
}
