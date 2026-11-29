package mcp

// 扫描模板「改」的入口（2026-11-30）。
//
// 之前只有 create_scan_template：想改一个已有模板只能再建一份新的——
// 于是任务里引用的 template ID 全部作废，要么逐个改任务，要么留下两份几乎一样的模板。
// REST 的 /api/task/template/save 早就支持带 id 覆盖，MCP 这边一直没暴露。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/constants"
	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const updateScanTemplateToolDesc = `修改已有扫描模板（对应 POST /api/task/template/save 带 id 的更新语义）。

语义是**局部更新**：只改你传的字段，没传的保持原样（模块列表、参数、vullist 都按「传了才覆盖」处理）。

入参：
- template_id：模板 ObjectID（list_scan_templates 返回的 id），必填
- name：新名称（不传则不改）
- modules：**只覆盖你列出的模块**（key=模块名，value=插件 hash 数组，顺序即执行顺序）；
  未列出的模块原样保留。新加的插件会自动回填默认参数；
- parameters：模块->插件hash->参数字符串，按模块合并（只覆盖给出的那些键）；模块传 null 表示不动该模块；
- vullist：nuclei POC 模板清单（传了才覆盖，传 [] 表示清空）

注意：模块列表与参数是两个层面——改了 modules 但没给对应参数时，会用插件默认参数补齐，不会留空。`

type updateScanTemplateInput struct {
	TemplateID string              `json:"template_id" jsonschema:"模板 ObjectID（list_scan_templates 返回的 id），必填"`
	Name       string              `json:"name,omitempty" jsonschema:"新名称；不传则不改"`
	Modules    map[string][]string `json:"modules,omitempty" jsonschema:"只覆盖列出的模块：模块名 -> 插件 hash 数组（顺序即执行顺序）；未列出的模块保持原样"`
	Parameters map[string]any      `json:"parameters,omitempty" jsonschema:"模块名 -> 插件hash -> 参数字符串；按模块合并，模块传 null 表示不动该模块"`
	VulList    []string            `json:"vullist,omitempty" jsonschema:"nuclei POC 模板清单；传了才覆盖，传空数组表示清空"`
}

func updateScanTemplate(ctx context.Context, _ *mcp.CallToolRequest, input updateScanTemplateInput) (*mcp.CallToolResult, any, error) {
	id := strings.TrimSpace(input.TemplateID)
	if id == "" {
		return errorResult("template_id 不能为空", nil)
	}
	if d.templateService == nil {
		return errorResult("扫描模板服务未初始化", nil)
	}
	c := ginContext(ctx)
	cur, err := d.templateService.Detail(c, id)
	if err != nil {
		return errorResult("读取模板失败", err)
	}
	if cur == nil {
		return errorResult("模板不存在: "+id, nil)
	}

	// 以现有模板为底：marshal 成通用 map 再覆盖，避免逐个字段抄一遍（漏一个就等于悄悄清空）。
	raw, merr := json.Marshal(cur)
	if merr != nil {
		return errorResult("序列化现有模板失败", merr)
	}
	var doc map[string]any
	if uerr := json.Unmarshal(raw, &doc); uerr != nil {
		return errorResult("解析现有模板失败", uerr)
	}
	// id/_id 由 Save 自己处理，不从文档里带
	delete(doc, "id")
	delete(doc, "_id")

	if n := strings.TrimSpace(input.Name); n != "" {
		doc["name"] = n
	}
	if input.VulList != nil {
		doc["vullist"] = input.VulList
	}

	validModule := make(map[string]bool, len(constants.PLUGINSMODULES))
	for _, m := range constants.PLUGINSMODULES {
		validModule[m] = true
	}

	// 参数覆盖先解出来：null 模块跳过（真实模板里常见）
	override := map[string]map[string]string{}
	for module, rawv := range input.Parameters {
		if rawv == nil {
			continue
		}
		switch v := rawv.(type) {
		case map[string]any:
			m := map[string]string{}
			for k, val := range v {
				if val == nil {
					continue
				}
				m[k] = fmt.Sprint(val)
			}
			override[module] = m
		case string:
			m := map[string]string{}
			if uerr := json.Unmarshal([]byte(v), &m); uerr != nil {
				return errorResult(fmt.Sprintf("参数覆盖格式无效（模块 %s）", module), uerr)
			}
			override[module] = m
		default:
			return errorResult(fmt.Sprintf("参数覆盖格式无效（模块 %s）：期望 插件hash->参数 的对象", module), nil)
		}
	}

	paramsDoc, _ := doc["Parameters"].(map[string]any)
	if paramsDoc == nil {
		paramsDoc = map[string]any{}
	}

	// 模块覆盖：只动列出的模块，其余保持不变
	for module, hashes := range input.Modules {
		if !validModule[module] {
			return errorResult(fmt.Sprintf("无效的模块名: %s（用 list_plugin_modules 获取合法模块）", module), nil)
		}
		modParams, _ := paramsDoc[module].(map[string]any)
		if modParams == nil {
			modParams = map[string]any{}
		}
		next := map[string]any{}
		for _, hash := range hashes {
			h := strings.TrimSpace(hash)
			if h == "" {
				continue
			}
			if v, ok := override[module][h]; ok {
				next[h] = v
				continue
			}
			if base, ok := modParams[h].(string); ok && base != "" {
				next[h] = base
				continue
			}
			plg, perr := d.pluginService.GetPluginByHash(ctx, h)
			if perr != nil || plg == nil {
				return errorResult(fmt.Sprintf("插件 hash 不存在: %s（模块 %s）", h, module), nil)
			}
			if plg.Module != module {
				return errorResult(fmt.Sprintf("插件 %s(hash=%s) 属于模块 %s，不能放入模块 %s", plg.Name, h, plg.Module, module), nil)
			}
			next[h] = plg.Parameter
		}
		doc[module] = hashes
		paramsDoc[module] = next
	}

	// 纯参数覆盖（没改模块列表的那些）
	for module, mp := range override {
		if _, listed := input.Modules[module]; listed {
			continue
		}
		curMod, _ := paramsDoc[module].(map[string]any)
		if curMod == nil {
			curMod = map[string]any{}
		}
		for h, v := range mp {
			curMod[h] = v
		}
		paramsDoc[module] = curMod
	}
	doc["Parameters"] = paramsDoc

	data, merr2 := json.Marshal(doc)
	if merr2 != nil {
		return errorResult("组装模板失败", merr2)
	}
	tmpl := &models.ScanTemplate{}
	if uerr := json.Unmarshal(data, tmpl); uerr != nil {
		return errorResult("组装模板失败", uerr)
	}
	if strings.TrimSpace(tmpl.Name) == "" {
		return errorResult("模板名称不能为空", nil)
	}
	if _, serr := d.templateService.Save(ctx, id, tmpl); serr != nil {
		return errorResult("修改模板失败", serr)
	}
	// 回读：只回 ok 的话，调用方没法确认「没传的模块还在」
	after, derr := d.templateService.Detail(c, id)
	if derr != nil || after == nil {
		return jsonToolResult(ginH{"ok": true, "id": id, "note": "更新成功，但回读失败；请用 get_scan_template 复核"})
	}
	return jsonToolResult(ginH{"ok": true, "id": id, "name": after.Name, "vullist": after.VulList,
		"modules": moduleSummary(after)})
}

// moduleSummary 只回「模块 -> 插件数」，避免把整个模板塞进回执里。
func moduleSummary(t *models.ScanTemplate) map[string]int {
	out := map[string]int{}
	for name, hashes := range map[string][]string{
		"SubdomainScan":     t.SubdomainScan,
		"PortScan":          t.PortScan,
		"URLScan":           t.URLScan,
		"DirScan":           t.DirScan,
		"VulnerabilityScan": t.VulnerabilityScan,
		"WebCrawler":        t.WebCrawler,
	} {
		if len(hashes) > 0 {
			out[name] = len(hashes)
		}
	}
	return out
}
