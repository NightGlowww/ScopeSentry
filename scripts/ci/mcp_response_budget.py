#!/usr/bin/env python3
"""MCP 读工具返回体积预算门禁。

背景（2026-11-30 实测，pageSize=200）：
  list_assets(IPAsset) 689 KB · list_assets(asset) 319 KB · list_tasks 208 KB · UrlScan 88 KB
Agent 一次调用就能吃满上下文。服务端已加 jsonToolResultSlim（128 KB 预算：先截长字符串，再按需裁列表，
并标注 truncated），这个脚本负责证明它真的生效，以及以后不被人悄悄回退。

用法：SS_BASE=... SS_MCP_KEY=... python3 scripts/ci/mcp_response_budget.py
"""
import json, os, sys, urllib.request

BUDGET = 200 * 1024  # 服务端 128 KB 预算 + JSON 外壳/元信息余量


def call(base, key, name, args):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": name, "arguments": args}}).encode()
    req = urllib.request.Request(base + "/mcp", data=body, method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json, text/event-stream")
    req.add_header("X-API-Key", key)
    raw = urllib.request.urlopen(req, timeout=180).read().decode()
    if raw.lstrip().startswith(("data:", "event:")):
        parts = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = parts[-1] if parts else raw
    d = json.loads(raw)
    return "".join(c.get("text", "") for c in (d.get("result") or {}).get("content") or []), bool((d.get("result") or {}).get("isError"))


CASES = [
    ("list_assets(asset)", "list_assets", {"asset_type": "asset", "pageIndex": 1, "pageSize": 200}),
    ("list_assets(IPAsset)", "list_assets", {"asset_type": "IPAsset", "pageIndex": 1, "pageSize": 200}),
    ("list_assets(UrlScan)", "list_assets", {"asset_type": "UrlScan", "pageIndex": 1, "pageSize": 200}),
    ("list_assets(subdomain)", "list_assets", {"asset_type": "subdomain", "pageIndex": 1, "pageSize": 200}),
    ("list_tasks", "list_tasks", {"pageIndex": 1, "pageSize": 200}),
    ("list_sensitive_rules", "list_sensitive_rules", {"pageIndex": 1, "pageSize": 200}),
]


def main():
    base = os.environ.get("SS_BASE", "").rstrip("/")
    key = os.environ.get("SS_MCP_KEY", "")
    if not base or not key:
        print("需要 SS_BASE 与 SS_MCP_KEY")
        print("MCP_RESPONSE_BUDGET=FAIL")
        return 1

    # 先用一次 tools/list 验 key：凭据失效（401/403）必须一眼看出是 key 的问题，
    # 不能被后面几十个工具逐条记成「调用失败」，那会指向错误的方向（2026-11-30 踩过）。
    _probe = urllib.request.Request(
        base + '/mcp',
        data=json.dumps({'jsonrpc': '2.0', 'id': 0, 'method': 'tools/list', 'params': {}}).encode(),
        method='POST',
        headers={'Content-Type': 'application/json',
                 'Accept': 'application/json, text/event-stream',
                 'X-API-Key': key},
    )
    try:
        urllib.request.urlopen(_probe, timeout=60).read()
    except urllib.error.HTTPError as exc:
        if exc.code in (401, 403):
            print('MCP_KEY_INVALID: MCP key 无效或已删除（HTTP %d）' % exc.code)
            print('MCP_RESPONSE_BUDGET=FAIL')
            return 1
        raise
    worst = ("", 0)
    bad = []
    for label, tool, args in CASES:
        try:
            text, is_err = call(base, key, tool, args)
        except Exception as ex:
            bad.append((label, -1, "调用失败: %s" % str(ex)[:80]))
            continue
        size = len(text.encode("utf-8"))
        if size > worst[1]:
            worst = (label, size)
        if is_err:
            bad.append((label, size, "工具报错"))
        elif size > BUDGET:
            bad.append((label, size, "超过 %d KB 预算" % (BUDGET // 1024)))
        else:
            # 被瘦身时必须说清楚「裁的是哪个列表、砍掉多少行」，否则调用方无从调整 pageSize
            try:
                payload = json.loads(text)
            except Exception:
                payload = None
            if isinstance(payload, dict) and payload.get("truncated"):
                lst = payload.get("truncatedList")
                before = payload.get("requestedRows")
                after = payload.get("returnedRows")
                if not lst or not isinstance(before, int) or not isinstance(after, int):
                    bad.append((label, size, "被瘦身却没给 truncatedList/requestedRows/returnedRows"))
                elif not (before > after > 0):
                    bad.append((label, size, "行数不自洽：requested=%s returned=%s" % (before, after)))
    if bad:
        for label, size, why in bad:
            print("  ! %-26s %8d bytes  %s" % (label, size, why))
        print("MCP_RESPONSE_BUDGET=FAIL")
        return 1
    print("最大返回 %d bytes（%s），预算 %d bytes" % (worst[1], worst[0], BUDGET))
    print("MCP_RESPONSE_BUDGET=PASS (%d 个读工具)" % len(CASES))
    return 0


if __name__ == "__main__":
    sys.exit(main())