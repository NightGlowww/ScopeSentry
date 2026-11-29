#!/usr/bin/env python3
"""文档里的「工具数」必须等于代码里的真实数量。

背景（2026-11-30）：MCP 工具从 49 长到 110，`docs/MCP.md` 里还写着「105 个工具里的 18 个建/加/启类」，
`docs/audit/MCP_GAPS.md` 更是整篇按 49 个工具写的。文档说谎的代价很直接：
新来的 Agent 按文档判断「有哪些能力」，会漏掉一半。

判据：扫 docs 下所有 md 里形如「N 个工具 / N tools」的说法，与 tools.go 的注册数量比对；
历史快照（明确标注 HISTORICAL 的）走白名单，但要求它们带着这句标注。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
TOOLS = ROOT / "internal/mcp/tools.go"
DOC_DIRS = [ROOT / "docs", ROOT / "docs/audit"]

# 历史快照：允许计数过时，但文件里必须写明它是历史快照
HISTORICAL = {
    "MCP_GAPS.md": "2026-11-28 的工具面审计快照（49 个工具时期），结论仍有效、计数已过时",
    "MCP_TOOLS_V2.md": "工具面 53 个时期的设计记录",
    "MCP_WRITE_TOOLS.md": "工具面 58 个时期的写工具约定",
    "PROD_GATE_RUN.md": "工具面 101 个时期的一次线上门禁运行记录",
}
PAT = re.compile(r"(\d{2,3})\s*(?:个工具|tools\b)")


def real_count():
    text = TOOLS.read_text(encoding="utf-8")
    return len(set(re.findall(r'Name:\s+"([a-z0-9_]+)"', text)))


def main():
    want = real_count()
    if want < 10:
        print("DOCS_TOOL_COUNT=FAIL 解析 tools.go 失败")
        return 1
    bad = []
    for d in DOC_DIRS:
        if not d.exists():
            continue
        for p in sorted(d.glob("*.md")):
            text = p.read_text(encoding="utf-8", errors="ignore")
            hits = set(int(m.group(1)) for m in PAT.finditer(text))
            stale = sorted(n for n in hits if n != want)
            if not stale:
                continue
            if p.name in HISTORICAL:
                if "历史" in text[:600] or "HISTORICAL" in text[:600]:
                    continue
                bad.append((p.name, stale, "历史快照但没在开头标注"))
                continue
            bad.append((p.name, stale, "计数与代码不一致（真实 %d）" % want))
    if bad:
        for name, nums, why in bad:
            print("  ! %-28s %s —— %s" % (name, nums, why))
        print("DOCS_TOOL_COUNT=FAIL (%d 处；真实工具数 %d)" % (len(bad), want))
        return 1
    print("文档里出现的工具数与代码一致：%d" % want)
    print("DOCS_TOOL_COUNT=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())