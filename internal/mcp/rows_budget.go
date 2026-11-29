package mcp

import "encoding/json"

// trimRowsByGroupBudget 在序列化之前按「整组」裁列表，并把行跨度字段按实际留下的行重算。
//
// 背景（2026-11-30）：jsonToolResultSlim 超预算时会把最大的列表反复砍半。IPAsset 的展开行
// 是「IP 分组 + 端口子组」的结构，砍在组中间就出现 ipRowSpan=200 而本页只有 49 行 ——
// 前端 el-table 直接拿它做合并，整张表错位。线上门禁 mcp_rowspan 抓到的就是这个：
// ip 194.156.202.140 ipRowSpan=200 实际 49 行；port=1023 portRowSpan=3 实际 2 行。
//
// 规则：能整组留下就整组留；末尾一组放不下就按行截断；最后无条件重算跨度。
// 返回 (裁后的列表, 被丢掉的组数, 是否发生了裁剪)。
func trimRowsByGroupBudget(list []any, groupKey string, spanKeys []string, budgetBytes int) ([]any, int, bool) {
	if len(list) == 0 || budgetBytes <= 0 {
		return list, 0, false
	}

	// 必须与 jsonToolResultSlim 用同一个口径（MarshalIndent）：
	// 第一版用紧凑 Marshal 估大小，185 行紧凑约 60 KB、缩进后却是 140 KB ——
	// 估值说「放得下」，slim 那边照样超预算并把 IP 组砍断（2026-11-30 实测同一页仍不一致）。
	rowSize := func(row any) int {
		b, err := json.MarshalIndent(row, "", "  ")
		if err != nil {
			return 256 // 估个常数，别让一行 marshal 失败就整页不裁
		}
		return len(b) + 2
	}
	groupOf := func(row any) string {
		m, ok := row.(map[string]any)
		if !ok {
			return ""
		}
		if v, ok := m[groupKey].(string); ok {
			return v
		}
		return ""
	}

	kept := make([]any, 0, len(list))
	used := 0
	dropped := 0
	cut := false

	for i := 0; i < len(list); {
		j := i
		key := groupOf(list[i])
		for j < len(list) && groupOf(list[j]) == key {
			j++
		}
		groupBytes := 0
		for k := i; k < j; k++ {
			groupBytes += rowSize(list[k])
		}
		if used+groupBytes <= budgetBytes {
			kept = append(kept, list[i:j]...)
			used += groupBytes
			i = j
			continue
		}
		// 整组放不下：能塞几行塞几行（第一组也必须给数据，否则调用方拿到空列表）
		for k := i; k < j; k++ {
			sz := rowSize(list[k])
			if used+sz > budgetBytes && len(kept) > 0 {
				break
			}
			kept = append(kept, list[k])
			used += sz
			cut = true
		}
		// 统计丢掉了几个整组：从当前组算起，被部分保留的那一组不算「整组丢弃」
		groupsLeft := 0
		for r := i; r < len(list); {
			rk := groupOf(list[r])
			r++
			for r < len(list) && groupOf(list[r]) == rk {
				r++
			}
			groupsLeft++
		}
		if cut {
			groupsLeft-- // 当前组留下了前几行
		}
		if groupsLeft > 0 {
			dropped = groupsLeft
		}
		break
	}

	recomputeSpans(kept, groupKey, spanKeys)
	return kept, dropped, cut || dropped > 0
}

// recomputeSpans 让「每组首行」的跨度字段等于该组在本段里的实际行数。
// 只写每组第一行（约定：组内其余行为 0），因此不会给续行凭空加出跨度。
func recomputeSpans(rows []any, groupKey string, spanKeys []string) {
	spanFor := func(row any, key string) (map[string]any, bool) {
		m, ok := row.(map[string]any)
		if !ok {
			return nil, false
		}
		if _, has := m[key]; !has {
			return nil, false
		}
		return m, true
	}
	keyOf := func(row any, parts []string) string {
		m, ok := row.(map[string]any)
		if !ok {
			return ""
		}
		out := ""
		for _, p := range parts {
			v, _ := m[p]
			b, _ := json.Marshal(v)
			out += string(b) + "\x00"
		}
		return out
	}

	// ipRowSpan 按 ip 分组；portRowSpan 按 ip+port 分组。用调用方给的 groupKey 做第一维，
	// 端口维度在函数内固定为 groupKey+port（IPAsset 就这么两层）。
	for _, spanKey := range spanKeys {
		parts := []string{groupKey}
		if spanKey == "portRowSpan" {
			parts = []string{groupKey, "port"}
		}
		for i := 0; i < len(rows); {
			k := keyOf(rows[i], parts)
			j := i
			for j < len(rows) && keyOf(rows[j], parts) == k {
				j++
			}
			if m, ok := spanFor(rows[i], spanKey); ok {
				m[spanKey] = j - i
			}
			i = j
		}
	}
}
