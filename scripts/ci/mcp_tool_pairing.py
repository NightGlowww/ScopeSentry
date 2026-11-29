#!/usr/bin/env python3
"""MCP 写面成对性门禁：每个「建/加/启」类工具都必须有反操作，或显式登记为不可逆。

为什么要它（2026-11-30）：连续两轮都是靠人工审计才发现单向工具——
  add_asset_tag 没有 remove（后端 DeleteTag 早就有）；
  create_asset_scope 没有 delete（后端 DeleteScopes 早就有）。
这类缺口不会自己暴露：工具列表看起来完整，Agent 用完却收不了尾。

规则：
  1. PAIRS 里登记的 creator → 反操作必须真的存在；
  2. 不在 PAIRS 也不在 IRREVERSIBLE 的 creator → 直接失败（新工具必须表态）；
  3. IRREVERSIBLE 必须写清「为什么没有反操作 + 该用什么清理」。
"""
import os, pathlib, re, sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
# SS_TOOLS_GO 只给自测用：把门禁指向一份临时的 tools.go，验证它真的会拦住新出现的单向工具
TOOLS_GO = pathlib.Path(os.environ.get("SS_TOOLS_GO") or (ROOT / "internal" / "mcp" / "tools.go"))

CREATOR_PREFIX = ("create_", "add_", "start_", "append_", "import_", "upload_", "enable_", "run_", "recover_")

PAIRS = {
    "create_asset_group": "delete_asset_groups",
    "create_asset_scope": "delete_asset_scopes",
    "create_dictionary": "delete_dictionary",
    "create_export_task": "delete_export_files",
    "create_result_set": "delete_result_set",
    "create_icp_task": "stop_icp_tasks",
    "create_project": "delete_projects",
    "create_scan_policy": "delete_scan_policies",
    "create_scan_task": "delete_task",
    "create_scan_template": "delete_scan_templates",
    "create_scheduled_task": "delete_scheduled_tasks",
    "add_asset_tag": "remove_asset_tag",
    "add_fingerprint": "delete_fingerprints",
    "add_poc": "delete_pocs",
    "add_ignored_repo": "remove_ignored_repo",
    "add_sensitive_rule": "delete_sensitive_rules",
    "append_dictionary_lines": "delete_dictionary_entries",
    "start_task": "stop_task",
}

IRREVERSIBLE = {
    "run_scheduled_task": "手动触发一次计划任务，本身就是「执行」；要撤销只能等它跑完或去停任务",
    "recover_github_tasks": "恢复被暂停的采集任务，反操作是 stop_github_tasks（已在列表里，单独登记更清楚）",
}


def tool_names():
    text = TOOLS_GO.read_text(encoding="utf-8")
    names = set()
    for line in text.splitlines():
        s = line.strip()
        if s.startswith("Name:") and chr(34) in s:
            parts = s.split(chr(34))
            if len(parts) >= 3:
                names.add(parts[1])
    return names


def main():
    names = tool_names()
    creators = sorted(n for n in names if n.startswith(CREATOR_PREFIX))
    bad = []
    for c in creators:
        inv = PAIRS.get(c)
        if inv:
            if inv not in names:
                bad.append("%s 的反操作 %s 不存在" % (c, inv))
            continue
        if c in IRREVERSIBLE:
            continue
        bad.append("%s 没有登记反操作（加进 PAIRS，或在 IRREVERSIBLE 写明为什么不可逆）" % c)

    print("工具 %d 个，建/加/启类 %d 个，已登记反操作 %d 个，显式不可逆 %d 个"
          % (len(names), len(creators), len(PAIRS), len(IRREVERSIBLE)))
    if bad:
        for item in bad:
            print("  ! " + item)
        print("MCP_TOOL_PAIRING=FAIL (%d 处)" % len(bad))
        return 1
    print("MCP_TOOL_PAIRING=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())