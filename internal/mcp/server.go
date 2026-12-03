package mcp

import (
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newServer 建一个 MCP server。
// allowedTools 为 nil 表示不限制；非 nil 时只注册集合内的工具，
// 这样 tools/list 不会被治理中间件拦下却又把无权工具列给客户端看。
func newServer(allowedTools map[string]bool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "scopesentry",
		Version: constants.Version,
	}, nil)

	registerTools(server, allowedTools)
	return server
}

// MCP 返回体积预算。
//
// 为什么需要（2026-11-30 实测，pageSize=200）：
//
//	list_assets(asset_type="IPAsset")  689 KB
//	list_assets(asset_type="asset")    319 KB
//	list_tasks                         208 KB
//
// Agent 一次调用就能把上下文吃满，而它真正要的通常只是 host/port/title 这类短字段。
const (
	mcpResultByteBudget = 128 << 10 // 128 KB
	mcpSlimStringRunes  = 512
)

// jsonToolResultSlim 在 jsonToolResult 之上加一层「按预算瘦身」，只给列表类工具用：
//
//  1. 未超预算：原样返回（绝大多数调用走这条，形状不变）；
//  2. 超预算：先把超过 512 字符的字符串截断（保留前缀 + 原文长度提示），再序列化；
//  3. 仍超预算：把最大的列表按一半反复砍，直到进预算，并在顶层标注 truncated 与后续取全量的办法。
//
// 绝不返回半截 JSON：每一步都是「重新 marshal 完整结构」，只是内容变短。
func jsonToolResultSlim(v any) (*mcp.CallToolResult, any, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	rslim := func(payload []byte) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(payload)}}}, nil, nil
	}
	if len(data) <= mcpResultByteBudget {
		return rslim(data)
	}

	var generic any
	if err := json.Unmarshal(data, &generic); err != nil {
		return rslim(data)
	}
	slimLongStrings(generic, mcpSlimStringRunes)

	// 把最大的列表反复砍半，直到进预算；记下砍的是哪个列表、砍掉多少行。
	var cut *shrinkResult
	for i := 0; i < 12; i++ {
		encoded, merr := json.MarshalIndent(generic, "", "  ")
		if merr != nil {
			return rslim(data)
		}
		if len(encoded) <= mcpResultByteBudget {
			if m, ok := generic.(map[string]any); ok {
				m["truncated"] = true
				m["truncatedReason"] = "响应超过 128 KB 预算：长字符串已截断到 512 字符，列表已按需裁短"
				m["truncatedHint"] = "需要完整字段用 get_asset_detail / get_task；需要更多行请缩小 pageSize 或加筛选条件"
				// 三个字段**始终**给出：只截字符串、没裁列表时必须显式说「没有裁行」，
				// 否则消费方看到 truncated=true 却不知道裁了什么（2026-12-04 被 CI 的
				// mcp_budget 逮到：list_assets 126 KB 被瘦身但缺 truncatedList/requestedRows/returnedRows）。
				if cut != nil {
					m["truncatedList"] = cut.path
					m["requestedRows"] = cut.before
					m["returnedRows"] = cut.after
					m["truncatedHint"] = "被裁的是 " + cut.path + "；需要完整数据请缩小 pageSize 或加 filter"
				} else {
					m["truncatedList"] = ""
					m["requestedRows"] = 0
					m["returnedRows"] = 0
				}
				if final, err2 := json.MarshalIndent(generic, "", "  "); err2 == nil {
					return rslim(final)
				}
			}
			return rslim(encoded)
		}
		res, ok := shrinkBiggestList(generic)
		if !ok {
			return rslim(encoded)
		}
		if cut == nil {
			cut = &shrinkResult{path: res.path, before: res.before}
		}
		cut.after = res.after
	}
	final, ferr := json.MarshalIndent(generic, "", "  ")
	if ferr != nil {
		return rslim(data)
	}
	return rslim(final)
}

// slimLongStrings 递归截断超长字符串，保留前缀与原文长度，调用方能看出「这里被裁了」。
func slimLongStrings(v any, maxRunes int) {
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			if s, ok := val.(string); ok {
				runes := []rune(s)
				if len(runes) > maxRunes {
					node[k] = string(runes[:maxRunes]) + fmt.Sprintf("…(已截断，原文 %d 字符)", len(runes))
				}
				continue
			}
			slimLongStrings(val, maxRunes)
		}
	case []any:
		for _, val := range node {
			if s, ok := val.(string); ok {
				_ = s
				continue
			}
			slimLongStrings(val, maxRunes)
		}
	}
}

// shrinkBiggestList 找到结构里最长的列表并砍掉一半（必须通过父容器重新赋值，
// 直接给元素置 nil 不会改变 len，预算永远降不下来）。
//
// 返回被砍列表的路径与前后行数：调用方要把「砍了哪个列表、砍掉多少」写进回执，
// 否则调用方只知道「被截断了」，不知道该缩小 pageSize 还是加 filter（2026-11-30）。
type shrinkResult struct {
	path   string
	before int
	after  int
}

func shrinkBiggestList(v any) (shrinkResult, bool) {
	var bestLen int
	var bestResult shrinkResult
	var bestApply func() bool
	var walk func(any, string)
	walk = func(node any, path string) {
		switch n := node.(type) {
		case map[string]any:
			for k, val := range n {
				childPath := k
				if path != "" {
					childPath = path + "." + k
				}
				if arr, ok := val.([]any); ok {
					key := k
					p := childPath
					if len(arr) > bestLen {
						bestLen = len(arr)
						before := len(arr)
						bestResult = shrinkResult{path: p, before: before}
						bestApply = func() bool {
							if len(arr) < 2 {
								return false
							}
							n[key] = arr[:len(arr)/2]
							bestResult.after = len(arr) / 2
							return true
						}
					}
				}
				walk(val, childPath)
			}
		case []any:
			for _, val := range n {
				walk(val, path)
			}
		}
	}
	walk(v, "")
	if bestApply == nil {
		return shrinkResult{}, false
	}
	if !bestApply() {
		return shrinkResult{}, false
	}
	return bestResult, true
}

func jsonToolResult(v any) (*mcp.CallToolResult, any, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(data)}},
	}, nil, nil
}

func errorResult(msg string, err error) (*mcp.CallToolResult, any, error) {
	text := msg
	if err != nil {
		text = fmt.Sprintf("%s: %v", msg, err)
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, nil, nil
}
