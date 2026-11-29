#!/usr/bin/env python3
"""产出报告的字段契约：UI 与 MCP 都读它，字段被改名/删除必须当场失败。

背景（2026-11-30）：这套报告已经被三处消费——系统状态页的「测绘效率 / 数据唯一性」、
MCP `get_quality_report`、以及运维脚本。以前改字段没有任何保护：
删掉一个键，界面只是少一行、MCP 只是少一个字段，谁都不会报错。

做法：静态检查 handler 里的 gin.H 键（不连数据库，可离线跑）。
required 清单只放「下游确实在读」的键；新增字段不用动这里，删/改名才会红。
"""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
QUALITY = ROOT / "internal/api/handlers/system/quality.go"

REQUIRED_TOP = {
    "tasks", "throughput", "vulnerabilities", "quarantine", "evidence", "llm", "alerts", "uniqueness",
}

REQUIRED_NESTED = {
    "throughput": {
        "finished24h", "failed24h", "medianMinutes", "p90Minutes", "tasksPerHour",
        "assets24h", "subdomains24h", "stragglers24h",
    },
    "uniqueness": {"subdomainTotal", "duplicateGroups", "duplicateExtra", "duplicatePct"},
}


def main():
    src = QUALITY.read_text(encoding="utf-8")
    top = set(re.findall(r'out\["([a-zA-Z0-9_]+)"\]', src))
    missing_top = sorted(REQUIRED_TOP - top)
    missing_nested = {}
    for block, keys in REQUIRED_NESTED.items():
        m = re.search(r'out\["%s"\]\s*=\s*gin\.H\{(.*?)\n\t\}' % block, src, re.S)
        if not m:
            missing_nested[block] = sorted(keys)
            continue
        present = set(re.findall(r'"([a-zA-Z0-9_]+)"\s*:', m.group(1)))
        gap = sorted(keys - present)
        if gap:
            missing_nested[block] = gap
    if missing_top or missing_nested:
        if missing_top:
            print("缺少顶层字段：" + ", ".join(missing_top))
        for block, keys in missing_nested.items():
            print("  %s 缺少：%s" % (block, ", ".join(keys)))
        print("QUALITY_CONTRACT=FAIL")
        return 1
    print("产出报告字段齐全：顶层 %d 个、嵌套 %d 组" % (len(REQUIRED_TOP), len(REQUIRED_NESTED)))
    print("QUALITY_CONTRACT=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
