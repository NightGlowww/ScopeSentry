package models

import "sort"

// Field 定义所有可导出字段
var Field = map[string][]string{
	"asset": {
		"time", "lastScanTime", "host", "ip", "port", "service", "tls", "transport",
		"version", "metadata", "project", "type", "tags", "taskName", "rootDomain",
		"urlPath", "hash", "cdnname", "url", "title", "error", "body", "screenshot",
		"faviconmmh3", "faviconpath", "rawheaders", "jarm", "technologies",
		"statuscode", "contentlength", "cdn", "webcheck", "iconcontent", "domain",
		"webServer",
	},
	"crawler": {
		"url", "method", "body", "project", "taskName", "resultId", "rootDomain",
		"time", "tags",
	},
	"DirScanResult": {
		"url", "status", "msg", "project", "length", "taskName", "rootDomain", "tags",
	},
	"SensitiveResult": {
		"url", "urlid", "sid", "match", "project", "color", "time", "md5",
		"taskName", "rootDomain", "tags", "status",
	},
	"subdomain": {
		"host", "type", "value", "ip", "time", "tags", "project", "taskName",
		"rootDomain",
	},
	"SubdomainTakerResult": {
		"input", "value", "cname", "response", "project", "taskName", "rootDomain",
		"tags",
	},
	"UrlScan": {
		"input", "source", "outputtype", "output", "status", "length", "time",
		"body", "project", "taskName", "resultId", "rootDomain", "tags",
	},
	// 页面监控：REST 导出对它有一条特殊口径（hash $size 2，只导有变更的页面），
	// 而这里长期没有条目 —— 于是 create_export_task(index=PageMonitoring) 能导、
	// get_export_fields(PageMonitoring) 却是 not found，选不到列。
	// content 是整页 HTML 数组，故意不列进可选字段（要正文用页面监控详情接口）。
	"PageMonitoring": {
		"url", "hash", "created_at", "updated_at",
	},
	// 节点侧写入、服务端只读导出的两张集合（type=fileleak / npoc_service）。
	// 字段名沿用 ARL-Next 的 bson 名，与 export/schema.go 里两条 spec 的 Fields 一致。
	"asset_fileleak": {
		"url", "site", "title", "status_code", "content_length", "insert_time", "update_date",
	},
	"asset_npoc_service": {
		"scheme", "host", "port", "target", "insert_time",
	},
	// IPAsset 是批量导出 type=asset_ip 的源集合；少了这一条，get_export_fields(IPAsset) 直接 not found，
	// 于是「能导」但「选不到列」——由 scripts/ci/export_spec_fields.py 守。
	"IPAsset": {
		"ip", "ports", "project", "taskName", "rootDomain", "time",
	},
	"vulnerability": {
		"url", "vulnid", "vulname", "matched", "project", "level", "time",
		"request", "response", "taskName", "rootdomain", "tags", "status",
		// 确认来路（与 services/export/schema.go 的 vulnerabilityFields 保持一致）：
		// 导出的字段清单必须能选到「谁确认的、人工还是自动」，否则导出表格里又看不到。
		// 这一条由 scripts/ci/vuln_field_exposure.py 守：模型声明 / 接口返回 / 可选清单 三段都得在。
		"statusSource", "confirmedBy", "confirmedAt", "verifyState",
	},
	"httpAsset": {
		"time", "lastScanTime", "tls", "hash", "cdnname", "port", "url", "title",
		"type", "error", "body", "host", "ip", "screenshot", "faviconmmh3",
		"faviconpath", "rawheaders", "jarm", "technologies", "statuscode",
		"contentlength", "cdn", "webcheck", "project", "iconcontent", "domain",
		"taskName", "webServer", "service", "rootDomain", "tags",
	},
	"otherAsset": {
		"time", "lastScanTime", "host", "ip", "port", "service", "tls", "transport",
		"version", "metadata", "project", "type", "tags", "taskName", "rootDomain",
		"urlPath",
	},
	"RootDomain": {
		"domain", "company", "icp", "project", "tags", "time",
	},
	"app": {
		"name", "apk", "bundleID", "category", "company", "description", "icp",
		"project", "tags", "time", "url", "version",
	},
	"mp": {
		"name", "category", "company", "description", "icp", "project", "tags", "time",
	},
}

// IsHTTPAssetField 检查字段是否属于HTTP资产
func IsHTTPAssetField(field string) bool {
	for _, f := range Field["httpAsset"] {
		if f == field {
			return true
		}
	}
	return false
}

// IsOtherAssetField 检查字段是否属于其他资产
func IsOtherAssetField(field string) bool {
	for _, f := range Field["otherAsset"] {
		if f == field {
			return true
		}
	}
	return false
}

// InternalFieldGroups 是「字段分组」，不是可导出集合：
// httpAsset / otherAsset 这两组只在 asset 导出的渲染里用（决定某个字段怎么取值），
// 它们没有独立的导出入口 —— 列进 get_export_fields 会让调用方以为能导，然后两条导出路径都拒。
// 由 scripts/ci/export_spec_fields.py 守：Field 的每个键要么是可导出集合，要么在这里有登记。
var InternalFieldGroups = map[string]string{
	"httpAsset":  "asset 导出时 http 类字段的取值分组（导出请用 index=asset）",
	"otherAsset": "asset 导出时非 http 类字段的取值分组（导出请用 index=asset）",
}

// ExportFieldKeys 返回可导出集合名（排序，已排除内部字段分组）。
// 用途：get_export_fields 报错时直接列出可用值 —— 调用方不该靠猜或翻源码。
func ExportFieldKeys() []string {
	keys := make([]string, 0, len(Field))
	for k := range Field {
		if _, internal := InternalFieldGroups[k]; internal {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
