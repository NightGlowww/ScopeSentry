// Package rootdomain 把「库里存的根域字符串」归一成「可注册域」。
//
// 为什么需要单独一层（2026-12-02）：subdomain.rootDomain 字段里混着三类东西 ——
//  1. 真实可注册域：priceline.com
//  2. 随机子域：qaa.priceline.com / 00.azurewebsites.net（托管域上的随机前缀）
//  3. 脏值：null、无点、IP（10.0.0.1 会被 PSL 当成「最后一段是 TLD」硬解析成功）
//
// 直接 count distinct 得到的「根域数」与「还要扫多少房子」能差一个数量级。
//
// 口径细节：
//   - 多段后缀（co.uk / com.cn）必须走 PSL，「取最后两段」会造出假根域；
//   - 私有后缀（azurewebsites.net / herokuapp.com 这类托管域）在 PSL 里是一整个后缀，
//     EffectiveTLDPlusOne 会把 00.azurewebsites.net 原样返回 —— 对「有多少房子」来说，
//     一台共享主机应该算一个房源，所以按后缀本身记。
package rootdomain

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Normalize 把一批原始值归一到可注册域集合，并返回被丢弃的脏值数量。
func Normalize(raw []interface{}) (map[string]struct{}, int) {
	out := make(map[string]struct{}, len(raw))
	dirty := 0
	for _, v := range raw {
		s, ok := v.(string)
		if !ok {
			dirty++
			continue
		}
		if r, ok := Root(s); ok {
			out[r] = struct{}{}
			continue
		}
		dirty++
	}
	return out, dirty
}

// NormalizeTargets 把 task.target 原始值列表归一到可注册域集合。
// 与 Normalize 的区别在于：task.target 常包含多行目标、空白分隔或带协议/端口/路径的 URL。
func NormalizeTargets(raw []interface{}) map[string]struct{} {
	out := make(map[string]struct{}, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		if !ok {
			continue
		}
		for _, root := range ExtractTargets(s) {
			out[root] = struct{}{}
		}
	}
	return out
}

// ExtractTargets 从单个 task.target 字符串中拆分并归一所有合法可注册域（去重并保持首次出现顺序）。
func ExtractTargets(raw string) []string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, token := range fields {
		host := extractTargetHost(token)
		if host == "" {
			continue
		}
		root, ok := Root(host)
		if !ok {
			continue
		}
		if _, dup := seen[root]; dup {
			continue
		}
		seen[root] = struct{}{}
		out = append(out, root)
	}
	return out
}

func extractTargetHost(token string) string {
	s := strings.TrimSpace(token)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	if u, err := url.Parse(s); err == nil {
		if h := u.Hostname(); h != "" {
			return h
		}
	}
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.LastIndex(s, "@"); idx >= 0 {
		s = s[idx+1:]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return strings.Trim(s, "[]")
}

// Root 归一单个域名。第二个返回值为 false 表示它不是根域（脏值 / IP / 单标签）。
func Root(raw string) (string, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.Trim(s, ".")
	if s == "" || !strings.Contains(s, ".") {
		return "", false
	}
	if net.ParseIP(s) != nil {
		return "", false
	}
	if suffix, icann := publicsuffix.PublicSuffix(s); !icann {
		// 托管域：整段按一个房源算
		return suffix, true
	}
	root, err := publicsuffix.EffectiveTLDPlusOne(s)
	if err != nil {
		return "", false
	}
	return root, true
}
