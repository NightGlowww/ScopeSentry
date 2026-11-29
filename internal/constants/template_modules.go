package constants

// 扫描模板的模块口径 —— 全仓唯一真相源（2026-11-30）。
//
// 为什么必须单一来源：此前有三处各自维护一份「哪些模块算核心」——
//
//	· services/task/template 保存时的 coreModules（要求 DirScan/WebCrawler… 必填）；
//	· handlers/system 配置自检的 criticalModules（只认 3 个）；
//	· 节点 compose 的 SS_SKIP_MODULES（测绘档直接跳过 DirScan/WafScan/VulnerabilityScan/WebCrawler）。
//
// 三处不一致的直接后果：**生产在跑的 default 模板缺几个「核心模块」，于是它自己无法再被保存一次**，
// 克隆它会被 400 拒（2026-11-30 实测）。
//
// 现在的取舍：
//
//	· 核心 = 少了就真的没有资产面的三个模块（子域 / 端口 / URL）；
//	· 其余进入 advisory：允许留空，但保存时留 warning，配置自检里显示 optional_not_configured。
//
// 这样「填得不对」不会被伪装成「服务端出错」，也不会因为强制填一个节点根本不执行的模块而卡住保存。
var TemplateCoreModules = []string{"SubdomainScan", "PortScan", "URLScan"}

// TemplateAdvisoryModules 允许留空、但留空会缩小扫描面的模块。
// 顺序无关；每一项在模板保存时都会检查是否为空并写日志。
var TemplateAdvisoryModules = []string{
	"PortFingerprint", "AssetMapping", "AssetHandle",
	"WebCrawler", "URLSecurity", "DirScan", "VulnerabilityScan",
}
