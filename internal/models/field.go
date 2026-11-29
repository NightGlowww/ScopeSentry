package models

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
