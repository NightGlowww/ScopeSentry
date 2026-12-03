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
				// truncated 的语义是「**行**被裁掉了」，不是「任何东西被改短了」。
				// 只截长字符串时不能打 truncated：调用方看到它只会去调 pageSize，
				// 而真正该做的是「这一行里的字段不全，去详情接口」。
				// 2026-12-04 被 CI 的 mcp_budget 连逮两次，根因就是这里把两种损失混成了一个标志。
				if cut != nil {
					m["truncated"] = true
					m["truncatedReason"] = "响应超过 128 KB 预算：列表已按需裁短"
					m["truncatedList"] = cut.path
					m["requestedRows"] = cut.before
					m["returnedRows"] = cut.after
					m["truncatedHint"] = "被裁的是 " + cut.path + "；需要完整数据请缩小 pageSize 或加 filter"
				} else {
					// 只瘦了字符串：单独用一个字段说清楚，别冒充「行被裁了」。
					m["stringsSlimmed"] = true
					m["stringsSlimmedNote"] = "长文本字段已截断到 512 字符，完整内容请用对应详情工具"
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
