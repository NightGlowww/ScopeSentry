package template

import (
	"testing"

	"github.com/Autumn-27/ScopeSentry/internal/models"
)

// 模板完整性校验：核心模块缺失必须被拦下。
// 这条规则来自 2026-11-26 的真实事故——6 个模板里 5 个缺模块，
// 任务照常跑、界面照常出资产，但 122 个 URL 里 0 个 API 端点，覆盖缺口完全不可见。
func TestMissingCoreModules(t *testing.T) {
	full := &models.ScanTemplate{
		SubdomainScan:     []string{"a"},
		PortScan:          []string{"a"},
		PortFingerprint:   []string{"a"},
		AssetMapping:      []string{"a"},
		AssetHandle:       []string{"a"},
		URLScan:           []string{"a"},
		WebCrawler:        []string{"a"},
		URLSecurity:       []string{"a"},
		DirScan:           []string{"a"},
		VulnerabilityScan: []string{"a"},
	}
	if got := missingCoreModules(full); len(got) != 0 {
		t.Fatalf("完整模板不该报缺失，得到 %v", got)
	}

	// 核心模块缺失必须被拦：口径见 constants.TemplateCoreModules（子域/端口/URL）
	broken := *full
	broken.URLScan = nil
	got := missingCoreModules(&broken)
	if len(got) != 1 || got[0] != "URLScan" {
		t.Fatalf("应只报 URLScan，得到 %v", got)
	}

	// WebCrawler / DirScan 于 2026-11-30 从核心降为 advisory：
	// 线上节点在测绘档里本就跳过 DirScan（SS_SKIP_MODULES），配置自检也把它们归在 optional，
	// 三处口径已统一到 constants；继续强制会卡住「保存生产自己的模板」。
	advisory := *full
	advisory.WebCrawler = nil
	advisory.DirScan = nil
	if got := missingCoreModules(&advisory); len(got) != 0 {
		t.Fatalf("WebCrawler/DirScan 缺失不该拦保存（advisory），得到 %v", got)
	}

	// DirScan 于 2026-11-30 从核心降为「建议」：线上节点在测绘档里本就跳过它
	// （compose 的 SS_SKIP_MODULES），配置自检也把它归在 optional。
	// 继续强制要求，等于逼用户填一个不会执行的模块，还会让生产在跑的 default 模板无法再保存。
	// 它仍然影响覆盖面，所以留空时模板保存会写一条 warning（见 Save 里的 advisoryModules 分支）。
	noDir := *full
	noDir.DirScan = nil
	if got := missingCoreModules(&noDir); len(got) != 0 {
		t.Fatalf("DirScan 缺失不该拦保存（应只是 advisory），得到 %v", got)
	}

	// 可选模块缺失不该被拦
	minimal := *full
	minimal.SubdomainSecurity = nil
	minimal.PortScanPreparation = nil
	minimal.TargetHandler = nil
	if got := missingCoreModules(&minimal); len(got) != 0 {
		t.Fatalf("可选模块缺失不该报错，得到 %v", got)
	}
}
