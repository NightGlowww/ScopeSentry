#!/usr/bin/env python3
"""模板「核心模块」口径必须全仓一份：constants.TemplateCoreModules。

背景（2026-11-30）：三处各自维护一份「哪些模块算核心」——
模板保存要求 8 个（含 DirScan/WebCrawler/URLSecurity…），配置自检只认 3 个，
节点 compose 的 SS_SKIP_MODULES 又直接跳过 DirScan/WafScan/VulnerabilityScan/WebCrawler。
结果：**生产在跑的 default 模板缺几个「核心模块」，它自己都无法再被保存一次**（克隆它被 400 拒）。

现在真相源是 internal/constants/template_modules.go：
  · TemplateCoreModules：少了就真的没有资产面（子域/端口/URL）；
  · TemplateAdvisoryModules：可留空，但保存时写 warning、配置自检里显示 optional_not_configured。

判据（静态）：两处消费者都必须引用常量，不得再出现本地字面量列表。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
CONSTS = ROOT / "internal/constants/template_modules.go"
CONSUMERS = {
    ROOT / "internal/services/task/template/template.go": "TemplateCoreModules",
    ROOT / "internal/api/handlers/system/configcheck.go": "TemplateCoreModules",
}


def main():
    src = CONSTS.read_text(encoding="utf-8")
    if "TemplateCoreModules" not in src or "TemplateAdvisoryModules" not in src:
        print("MODULE_POLICY=FAIL constants/template_modules.go 缺少常量定义")
        return 1
    bad = []
    for path, needle in CONSUMERS.items():
        text = path.read_text(encoding="utf-8")
        if "constants." + needle not in text:
            bad.append("%s 没有引用 constants.%s" % (path.name, needle))
        if re.search(r"var (coreModules|criticalModules) = \[\]string\{", text):
            bad.append("%s 里又出现本地字面量列表（口径会再次分叉）" % path.name)
    if bad:
        for b in bad:
            print("  ! " + b)
        print("MODULE_POLICY=FAIL (%d 处)" % len(bad))
        return 1
    print("核心模块口径单一来源：constants.TemplateCoreModules / TemplateAdvisoryModules")
    print("MODULE_POLICY=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
