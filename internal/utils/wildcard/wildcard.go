// Package wildcard 探测某个根域是否开了泛解析（*.root 全部解析成功）。
//
// 为什么要它（2026-11-29 生产实测）：subdomain 表 177,335 条里，前 7 个根域占了 170,432 条 ——
// myconnect.com.au 57,310、getdelta.io 47,134、coinmarketcap.com 21,032、felixforus.ca 13,654、
// expressvpn.com 12,298、swapcard.com 12,186、lansweeper.com 6,818。真实业务不可能有 5.7 万个
// 子域。从 prod 主机解析随机标签 <rand>.myconnect.com.au 直接命中 CloudFront 地址，
// 说明这些根域是泛解析：任何编造出来的名字都会「发现」成一个新资产，并被当成扫描目标跑完整流水线。
//
// 这一层只做判定，不碰数据库：调用方拿到 Result 之后决定是打标签、跳过入库，还是不入队扫描。
package wildcard

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// LookupFunc 解析一个主机名，返回地址列表。注入是为了测试能脱离 DNS。
type LookupFunc func(ctx context.Context, host string) ([]string, error)

// Result 一个根域的泛解析探测结果。
type Result struct {
	Root     string   `json:"root"`
	Wildcard bool     `json:"wildcard"`
	IPs      []string `json:"ips,omitempty"` // 随机标签解析到的地址集合（泛解析的落点）
	Probes   int      `json:"probes"`        // 实际做了几次查询
}

// Probes 每个根域查几个随机标签。两次即可：一次命中就判定，两次都失败才认为没有泛解析，
// 这样单次上游抽风不会把真泛解析判成「干净」。
const Probes = 2

// Detect 探测 root 是否泛解析。
//
// 随机标签必须每次不同：固定标签会命中别人真实存在的记录，也会被 CDN 缓存。
// 用时间戳 + 计数器拼一个不可能被注册的名字。
func Detect(ctx context.Context, root string, lookup LookupFunc) Result {
	res := Result{Root: root}
	root = strings.Trim(strings.TrimSpace(root), ".")
	if root == "" || lookup == nil {
		return res
	}
	seen := make(map[string]struct{}, 4)
	for i := 0; i < Probes; i++ {
		label := fmt.Sprintf("_sswc%d%d", time.Now().UnixNano(), i)
		host := label + "." + root
		res.Probes++
		ips, err := lookup(ctx, host)
		if err != nil || len(ips) == 0 {
			continue
		}
		for _, ip := range ips {
			ip = strings.TrimSpace(ip)
			if ip == "" {
				continue
			}
			seen[ip] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return res
	}
	res.Wildcard = true
	res.IPs = make([]string, 0, len(seen))
	for ip := range seen {
		res.IPs = append(res.IPs, ip)
	}
	sort.Strings(res.IPs)
	return res
}

// Covers 判断某个子域的解析结果是否完全落在泛解析落点里。
//
// 完全落点内才算：真实子域（比如 www 指向自己的源站地址）不会被误伤，
// 而编造出来的名字一定只解析到泛解析地址。
func Covers(wildcardIPs, hostIPs []string) bool {
	if len(wildcardIPs) == 0 || len(hostIPs) == 0 {
		return false
	}
	want := make(map[string]struct{}, len(wildcardIPs))
	for _, ip := range wildcardIPs {
		want[strings.TrimSpace(ip)] = struct{}{}
	}
	for _, ip := range hostIPs {
		if _, ok := want[strings.TrimSpace(ip)]; !ok {
			return false
		}
	}
	return true
}
