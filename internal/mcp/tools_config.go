package mcp

// 配置读写对 Agent 开放（2026-12-02）。
//
// 为什么现在才补：MCP 有 119 个工具，配置面只有 get_config_check —— 能自检「配置是否接到了
// 消费者上」，却改不了任何配置。Agent 想调时区、关一个去重开关、换 subfinder 的 key，
// 都只能停下来让人上网页点一下；「让 Agent 把运行环境修好」这条链在这个点上断掉。
//
// 与 REST 的关系：这里不重新实现存取，全部走 services/configuration 的同一份实现，
// 与 /api/configuration/* 共用 upsert、节点刷新（RefreshConfig）与去重定时任务重建，
// 避免出现「网页改了生效、MCP 改了不生效」这种二等入口。
//
// 读默认脱敏：subfinder/rad 整段就是 API key 文本，system/notification 里也可能夹 token。
// 要给 Agent 看原文得显式 reveal=true，这样「密钥被写进对话上下文」是一次有意的动作。

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	confservice "github.com/Autumn-27/ScopeSentry/internal/services/configuration"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson"
)

const (
	configSectionSubfinder    = "subfinder"
	configSectionRad          = "rad"
	configSectionSystem       = "system"
	configSectionDedup        = "deduplication"
	configSectionNotification = "notification"
)

// configSections 是唯一真相源：get/save 的入参校验与工具描述都由它派生，
// 免得描述里写着某个 section、代码里其实不认。
var configSections = []string{
	configSectionSubfinder, configSectionRad, configSectionSystem,
	configSectionDedup, configSectionNotification,
}

func configSectionList() string { return strings.Join(configSections, " / ") }

// secretKeyRE 命中「这个名字的值不该出现在对话里」的键名。
// 收得宽一点没关系：误脱敏只会让 Agent 要一次 reveal，漏脱敏则是密钥进上下文。
var secretKeyRE = regexp.MustCompile(`(?i)(key|token|secret|passw|pwd|auth|cookie|session|credential|private)`)

// textSecretLineRE 处理 subfinder/rad 这种「一段 YAML 文本」：
//
//	fofa: "eyJhbGciOi..."
//
// subfinder 是 provider→key 的纯映射，非空值一律当密钥；其余段落只脱敏名字像密钥的行。
var textSecretLineRE = regexp.MustCompile(`^\s*([A-Za-z0-9_.\-]*[A-Za-z0-9])\s*:\s*(.+)$`)

// maskValue 把字符串配置里疑似密钥的值换成掩码，保留键名与行结构，
// Agent 仍能看出「有哪些 provider、哪些还没填」。
func maskValue(section, text string) string {
	if text == "" {
		return text
	}
	// 通知通道的 data 是 JSON 请求体，行式解析对 {"token":"abc"} 完全无效 ——
	// 实测线上 round-trip 里 token 原样返回（2026-12-02）。先按 JSON 走一遍。
	if masked, ok := maskJSONSecrets(text); ok {
		return masked
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		m := textSecretLineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name, val := m[1], strings.TrimSpace(m[2])
		if val == "" {
			continue
		}
		if section == configSectionSubfinder || secretKeyRE.MatchString(name) {
			lines[i] = strings.Replace(line, m[2], maskOf(val), 1)
		}
	}
	return strings.Join(lines, "\n")
}

// maskBare 与 maskOf 同义，但不带引号：JSON/URL 值本身就是字符串，再套引号是双重转义。
func maskBare(v string) string {
	return strings.Trim(maskOf(v), `"`)
}

// maskJSONSecrets 递归脱敏一段 JSON：键名像密钥的值换成掩码，其余原样。
// 解析不了就返回 ok=false，交给行式解析处理（subfinder/rad 是 YAML 而不是 JSON）。
func maskJSONSecrets(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return text, false
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return text, false
	}
	out, err := json.Marshal(maskJSONNode(v))
	if err != nil {
		return text, false
	}
	return string(out), true
}

func maskJSONNode(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			if s, ok := item.(string); ok && s != "" && secretKeyRE.MatchString(k) {
				// JSON 值是字符串，掩码不能再套一层引号：
				// maskOf 返回的是带引号的字面量（给 YAML 行用的），放进 JSON 会被转义成 \"***3 chars***\"
				out[k] = maskBare(s)
				continue
			}
			out[k] = maskJSONNode(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = maskJSONNode(item)
		}
		return out
	}
	return v
}

// maskOf 只保留长度信息：知道「填了 36 个字符」足够判断配置有没有被填过，
// 又不泄露内容；空值（含空引号）原样返回。
func maskOf(v string) string {
	unq := strings.NewReplacer(`"`, ``, `'`, ``).Replace(strings.TrimSpace(v))
	if unq == "" {
		return v
	}
	return fmt.Sprintf(`"***%d chars***"`, len(unq))
}

// maskMap 对结构化配置做浅层脱敏（值即密钥的键通常都在顶层）。
func maskMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if s, ok := v.(string); ok && s != "" && secretKeyRE.MatchString(k) {
			out[k] = maskOf(s)
			continue
		}
		out[k] = v
	}
	return out
}

type getConfigInput struct {
	Section string `json:"section" jsonschema:"配置段，必填：subfinder / rad / system / deduplication / notification"`
	Reveal  bool   `json:"reveal,omitempty" jsonschema:"返回原始密钥内容（默认 false：疑似密钥的值被替换成 ***N chars***）"`
}

const getConfigToolDesc = `读取一段系统配置，对应 GET /api/configuration/{段}/{data|config}。

section：
- subfinder：子域数据源 API key 文本（subfinder YAML，provider 一行一个）
- rad：爬虫配置文本
- system：键值配置（timezone、ModulesConfig 等），节点刷新用的就是这一份
- deduplication：资产去重配置（asset/subdomain/UrlScan… 各类开关 + hour + flag）
- notification：通知总配置（全局开关与模板），与通知通道列表是两回事

默认脱敏：subfinder 整段按密钥处理，其余段落里名字带 key/token/secret/password 的键也会被掩码。
需要原文时显式传 reveal=true —— 这会把密钥写进本次对话，只在确实要改的时候用。`

func getConfig(ctx context.Context, _ *mcp.CallToolRequest, input getConfigInput) (*mcp.CallToolResult, any, error) {
	section, err := normalizeConfigSection(input.Section)
	if err != nil {
		return errorResult(err.Error(), nil)
	}
	value, err := readConfigSection(ctx, section)
	if err != nil {
		return errorResult("读取配置失败（"+section+"）", err)
	}
	out := ginH{"section": section, "masked": !input.Reveal}
	if input.Reveal {
		out["value"] = value
	} else {
		out["value"] = maskConfigSection(section, value)
	}
	return jsonToolResult(out)
}

type saveConfigInput struct {
	Section string         `json:"section" jsonschema:"配置段，必填：subfinder / rad / system / deduplication / notification"`
	Content string         `json:"content,omitempty" jsonschema:"整段文本配置，仅 subfinder / rad 用；与 value 二选一"`
	Value   map[string]any `json:"value,omitempty" jsonschema:"键值配置，仅 system / deduplication / notification 用；按顶层键合并，未出现的键保持不变"`
	Confirm bool           `json:"confirm,omitempty" jsonschema:"必须显式传 true：保存即生效（会通知所有扫描节点刷新配置）"`
}

const saveConfigToolDesc = `保存一段系统配置，对应 POST /api/configuration/{段}/save。

保存即生效：和网页一样会推 RefreshConfig 给所有扫描节点（system/notification 触发节点重载，
subfinder/rad 触发对应配置刷新），deduplication 会按 flag/hour 重建去重定时任务。

合并语义（按顶层键，未出现的键保持不变）：
- system：适合只改 timezone 或只改 ModulesConfig；服务端会先把现值读出来再合并，
  因此推给节点的 modulesConfig 仍是完整的一份，不会把没传的键清空
- notification / deduplication：同样先合并再写
- subfinder / rad：整段文本替换，content 就是新全文（要保留原有 provider 请先 get_config reveal=true 再改）

deduplication 的 runNow 不接受：那会立刻触发一次全量去重，属于重活，走 REST /api/configuration/deduplication/save。

返回 { section, changedKeys, readback }：readback 是脱敏后的回读，用来确认真的写进去了；
changedKeys 为空说明这次提交和库里一模一样（幂等写入，不是失败）。`

func saveConfig(ctx context.Context, _ *mcp.CallToolRequest, input saveConfigInput) (*mcp.CallToolResult, any, error) {
	if !input.Confirm {
		return errorResult(`拒绝执行: confirm is required: save_config 会真的改配置并通知所有扫描节点，确认执行请在参数里显式传 "confirm": true`, nil)
	}
	section, err := normalizeConfigSection(input.Section)
	if err != nil {
		return errorResult(err.Error(), nil)
	}
	textual := section == configSectionSubfinder || section == configSectionRad
	if textual && strings.TrimSpace(input.Content) == "" {
		return errorResult("配置段 "+section+" 需要 content（整段文本），value 对它无效", nil)
	}
	if textual && len(input.Value) > 0 {
		return errorResult("配置段 "+section+" 只接受 content，不接受 value", nil)
	}
	if !textual && len(input.Value) == 0 {
		return errorResult("配置段 "+section+" 需要 value（键值对象），content 对它无效", nil)
	}

	svc := confservice.NewService()
	ginCtx := ginContext(ctx)
	before, _ := readConfigSection(ctx, section)

	switch section {
	case configSectionSubfinder:
		if err := svc.SaveSubfinderContent(ginCtx, input.Content); err != nil {
			return errorResult("保存失败（subfinder）", err)
		}
	case configSectionRad:
		if err := svc.SaveRadContent(ginCtx, input.Content); err != nil {
			return errorResult("保存失败（rad）", err)
		}
	case configSectionSystem:
		if err := svc.SaveSystemData(ginCtx, mergeConfigMaps(asMap(before), input.Value)); err != nil {
			return errorResult("保存失败（system）", err)
		}
	case configSectionNotification:
		if err := svc.UpdateNotificationConfig(ginCtx, mergeConfigMaps(asMap(before), input.Value)); err != nil {
			return errorResult("保存失败（notification）", err)
		}
	case configSectionDedup:
		if v, ok := input.Value["runNow"]; ok {
			if b, isBool := v.(bool); isBool && b {
				return errorResult("runNow 不接受：保存即触发一次全量去重属于重活，请走 REST /api/configuration/deduplication/save", nil)
			}
		}
		cfg, cerr := decodeDepConfig(mergeConfigMaps(asMap(before), input.Value))
		if cerr != nil {
			return errorResult("deduplication 配置结构不合法", cerr)
		}
		if err := svc.SaveDeduplicationConfig(ginCtx, cfg); err != nil {
			return errorResult("保存失败（deduplication）", err)
		}
	}

	after, rerr := readConfigSection(ctx, section)
	if rerr != nil {
		return errorResult("已写入但回读失败（"+section+"）", rerr)
	}
	return jsonToolResult(ginH{
		"section":     section,
		"changedKeys": diffConfigKeys(before, after),
		"readback":    maskConfigSection(section, after),
	})
}

// normalizeConfigSection 校验并归一化段落名：大小写不敏感、去空格，
// 非法值直接列出可选项（比「配置段不存在」更有用）。
func normalizeConfigSection(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", fmt.Errorf("section 不能为空，可选：%s", configSectionList())
	}
	for _, ok := range configSections {
		if s == ok {
			return s, nil
		}
	}
	return "", fmt.Errorf("未知配置段 %q，可选：%s", raw, configSectionList())
}

// readConfigSection 是唯一读入口：get_config 与 save_config 的回读都走它，
// 保证「读到的」和「写之后读回来的」是同一份口径。
func readConfigSection(ctx context.Context, section string) (any, error) {
	svc := confservice.NewService()
	ginCtx := ginContext(ctx)
	switch section {
	case configSectionSubfinder:
		return svc.GetSubfinderContent(ginCtx)
	case configSectionRad:
		return svc.GetRadContent(ginCtx)
	case configSectionSystem:
		return svc.GetSystemData(ginCtx)
	case configSectionDedup:
		return svc.GetDeduplicationConfig(ginCtx)
	case configSectionNotification:
		return svc.GetNotificationConfig(ginCtx)
	}
	return nil, fmt.Errorf("未知配置段 %q", section)
}

func maskConfigSection(section string, value any) any {
	switch v := value.(type) {
	case string:
		return maskValue(section, v)
	case map[string]any:
		return maskMap(v)
	}
	return value
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// mergeConfigMaps 顶层合并：patch 里出现的键覆盖，未出现的键保留。
// 为什么必须合并而不是整份替换：system 段里有 ModulesConfig 这种「节点按它决定并发」的键，
// 一次只想改 timezone 的提交如果整份替换，就会把 ModulesConfig 清空推给所有节点。
func mergeConfigMaps(base, patch map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(patch))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range patch {
		out[k] = v
	}
	return out
}

// diffConfigKeys 只比较顶层键，返回真的变了的键名（排序后稳定）。
// 空切片表示幂等写入——这不是失败，Agent 不该因为「没变化」以为写丢了。
func diffConfigKeys(before, after any) []string {
	keys := map[string]struct{}{}
	b, a := asMap(before), asMap(after)
	for k := range b {
		keys[k] = struct{}{}
	}
	for k := range a {
		keys[k] = struct{}{}
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		bv, bok := b[k]
		av, aok := a[k]
		if bok != aok || !reflect.DeepEqual(normalizeComparable(bv), normalizeComparable(av)) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// normalizeComparable 抹平「同一份数据两种 Go 类型」的差异：Mongo 读回来是 int32，
// 请求里传的是 float64，直接 DeepEqual 会把没改的键报成 changed。
//
// 走 JSON 而不是 bson：bson 是强类型的，int32 解回来还是 int32，压根不会归一；
// JSON 只有一种数字类型，两边都解成 float64，正好是这里要的口径。
func normalizeComparable(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

// decodeDepConfig 把合并后的 map 转成强类型配置：服务端按 DepConfig 落库，
// 这里先解一次能把「hour 传了字符串」这类错误挡在写库之前。
func decodeDepConfig(m map[string]any) (models.DepConfig, error) {
	var cfg models.DepConfig
	delete(m, "runNow")
	raw, err := bson.Marshal(m)
	if err != nil {
		return cfg, err
	}
	if err := bson.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}
