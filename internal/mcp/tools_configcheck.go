package mcp

// 配置自检对 Agent 开放（2026-11-30）。
//
// 与 Web 端「配置自检」卡片共用同一个实现（system.BuildItems），不复制判断逻辑：
// 同一件事写两遍，迟早出现「界面绿、Agent 红」的矛盾，而两边都以为自己是对的。
//
// 为什么 Agent 需要它：排障时最常问的是「为什么没有新漏洞」「为什么没有任务在跑」，
// 这些几乎都是「配置存在但没接到消费者上」的形状（模板没勾插件、provider 没接、节点孤儿队列）。
// 让人去截图、让 Agent 猜，都不如让它自己查一遍。

import (
	"context"

	systemhandler "github.com/Autumn-27/ScopeSentry/internal/api/handlers/system"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const getConfigCheckToolDesc = `跑一遍配置自检，返回整体结论与各检查项，对应 GET /api/system/config-check。

检查项（name → 说明）：
- templates: 模板完整性（子域/端口/URL 这类关键模块是否配了；增强模块单独列出不算错）
- vuln_scan: 漏洞面覆盖 —— 模板设了漏洞模板清单(vullist)但 VulnerabilityScan 里没勾 nuclei 插件时，
  注入分支整段跳过，任务照跑但永远没有漏洞结果
- subfinder_providers: 子域数据源（有 key 但 provider 列表空 = key 从没被用上）
- github_monitor: GitHub 泄露监控（有没有任务与 token）
- nodes: 扫描节点与队列（在线节点数、队列深度、孤儿队列）
- llm: 判定后端（agent=external/builtin 会真的重打请求；none 表示只读旧证据）
- mcp_keys: 访问面（enabled 数量；未写 scope 的历史 key 等同 "*"，属于隐式全权）

返回 { ok: bool, items: [{ name, ok, detail }] }。ok=false 表示至少一项待处理。`

func getConfigCheck(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	ok, items := systemhandler.BuildItems(ctx)
	return jsonToolResult(ginH{"ok": ok, "items": items})
}
