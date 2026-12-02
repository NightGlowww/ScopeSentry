package mcp

import (
	"strings"
	"testing"
)

// 脱敏是这个工具最容易被写错的地方：写松了密钥进对话，写紧了 Agent 看不出配了哪几个源。
// 这组用例把两种极端都钉住。
func TestMaskValueSubfinderMasksEveryNonEmptyValue(t *testing.T) {
	in := "# subfinder api keys\n" +
		"fofa: \"eyJhbGciOiJIUzI1NiJ9.payload.sig\"\n" +
		"shodan: \"\"\n" +
		"github: \"ghp_abcdefghijklmnop\"\n"
	out := maskValue(configSectionSubfinder, in)

	if strings.Contains(out, "eyJhbGciOiJIUzI1NiJ9") || strings.Contains(out, "ghp_abcdefghij") {
		t.Fatalf("subfinder 段里的密钥没被脱敏：\n%s", out)
	}
	if !strings.Contains(out, "# subfinder api keys") {
		t.Fatalf("注释行不该被改动：\n%s", out)
	}
	if !strings.Contains(out, "shodan: \"\"") {
		t.Fatalf("空值要保持空值（这才是「这个源没配」的信号）：\n%s", out)
	}
	if !strings.Contains(out, "fofa: \"***") || !strings.Contains(out, "chars***\"") {
		t.Fatalf("掩码要带上长度信息：\n%s", out)
	}
}

// 非 subfinder 段落不能一律脱敏：rad 配置里大量是开关与路径，全掩掉 Agent 就看不出配置意图。
func TestMaskValueOnlyTouchesSecretNamedLines(t *testing.T) {
	in := "fuzz: true\napiKey: \"abcdefgh\"\ntimeout: 10\npassword: hunter2\n"
	out := maskValue(configSectionRad, in)

	if strings.Contains(out, "abcdefgh") || strings.Contains(out, "hunter2") {
		t.Fatalf("名字像密钥的行没被脱敏：\n%s", out)
	}
	if !strings.Contains(out, "fuzz: true") || !strings.Contains(out, "timeout: 10") {
		t.Fatalf("普通配置项被误伤：\n%s", out)
	}
}

func TestMaskMapMasksSecretKeys(t *testing.T) {
	in := map[string]any{"timezone": "Asia/Shanghai", "smtpPassword": "p@ss", "hour": int32(3)}
	out := maskMap(in)

	if out["smtpPassword"] == "p@ss" {
		t.Fatalf("smtpPassword 没被脱敏")
	}
	if out["timezone"] != "Asia/Shanghai" {
		t.Fatalf("普通键被误伤：%v", out["timezone"])
	}
	if out["hour"] != int32(3) {
		t.Fatalf("非字符串值不该被替换：%v", out["hour"])
	}
}

// 合并语义是「只改想改的键」：这条错了，一次只改 timezone 的提交会把 ModulesConfig 清空，
// 而 SaveSystemData 会把这个空值推给所有扫描节点。
func TestMergeConfigMapsKeepsUnmentionedKeys(t *testing.T) {
	base := map[string]any{"timezone": "Asia/Shanghai", "ModulesConfig": "x: 1"}
	patch := map[string]any{"timezone": "UTC"}
	out := mergeConfigMaps(base, patch)

	if out["timezone"] != "UTC" {
		t.Fatalf("patch 没生效：%v", out["timezone"])
	}
	if out["ModulesConfig"] != "x: 1" {
		t.Fatalf("未出现的键被清空了：%v", out["ModulesConfig"])
	}
	if base["timezone"] != "Asia/Shanghai" {
		t.Fatalf("mergeConfigMaps 不该改入参")
	}
}

// 幂等写入必须报「没变化」：Mongo 读回来是 int32，请求里是 float64，
// 直接 DeepEqual 会把所有数字键都报成 changed，于是「改了没生效」的判断失去意义。
func TestDiffConfigKeysIgnoresNumericTypeDifference(t *testing.T) {
	before := map[string]any{"hour": int32(3), "flag": true}
	after := map[string]any{"hour": float64(3), "flag": true}
	if got := diffConfigKeys(before, after); len(got) != 0 {
		t.Fatalf("同一个值不该报成 changed：%v", got)
	}

	changed := diffConfigKeys(before, map[string]any{"hour": int32(6), "flag": true})
	if len(changed) != 1 || changed[0] != "hour" {
		t.Fatalf("hour 变了却报成 %v", changed)
	}

	added := diffConfigKeys(before, map[string]any{"hour": int32(3), "flag": true, "extra": 1})
	if len(added) != 1 || added[0] != "extra" {
		t.Fatalf("新增键没被识别：%v", added)
	}
}

func TestNormalizeConfigSection(t *testing.T) {
	if s, err := normalizeConfigSection("  System "); err != nil || s != configSectionSystem {
		t.Fatalf("大小写/空格应当归一化：%q %v", s, err)
	}
	_, err := normalizeConfigSection("secrets")
	if err == nil {
		t.Fatalf("未知段必须报错")
	}
	for _, want := range configSections {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("报错要列出可选项（缺 %s）：%v", want, err)
		}
	}
	if _, err := normalizeConfigSection(""); err == nil {
		t.Fatalf("空段名必须报错")
	} else if !strings.Contains(err.Error(), "不能为空") {
		// 冒烟脚本按「…不能为空」把工具归到 needs_args 而不是 failed，
		// 措辞变了会把 get_config 从 57 个只读工具里踢出去。
		t.Fatalf("空段名的报错要沿用「不能为空」口径：%v", err)
	}
}

// 通知通道的 data 是 JSON 请求体，行式解析对它完全无效 —— 线上 round-trip 里
// {"token":"abc"} 原样返回过（2026-12-02）。这条用例钉住 JSON 分支。
func TestMaskValueHandlesJSONBody(t *testing.T) {
	in := `{"token":"abc","msg":"hello","nested":{"secret":"xyz","keep":1}}`
	out := maskValue(configSectionNotification, in)
	if strings.Contains(out, `"abc"`) || strings.Contains(out, `"xyz"`) {
		t.Fatalf("JSON 里的密钥没被脱敏：%s", out)
	}
	if !strings.Contains(out, `hello`) {
		t.Fatalf("普通字段被误伤：%s", out)
	}
	if !strings.Contains(out, `"keep":1`) {
		t.Fatalf("非密钥字段要原样保留：%s", out)
	}
}

func TestMaskURLSecretsKeepsHostMasksQuery(t *testing.T) {
	in := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abcdef123456"
	out := maskURLSecrets(in)
	if strings.Contains(out, "abcdef123456") {
		t.Fatalf("webhook key 没被脱敏：%s", out)
	}
	if !strings.Contains(out, "qyapi.weixin.qq.com/cgi-bin/webhook/send") {
		t.Fatalf("主机与路径要保留（Agent 靠它判断是哪家机器人）：%s", out)
	}
	if strings.Contains(out, `"`) {
		t.Fatalf("URL 里的掩码不该带引号：%s", out)
	}
}
