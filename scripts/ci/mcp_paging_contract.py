#!/usr/bin/env python3
"""MCP 分页口径契约：pageSize / pageSizeCapped / 越界页行为。

为什么单独一条（2026-11-30 分页审计）：
  list_tasks 与 list_pocs 以前只回 {list,total}，调用方传 pageSize=1000 只拿到 100 / 200 条，
  却无从判断是被服务端收敛了、还是数据就这么点。三条口径必须一致：
  1. 回执带 pageIndex / pageSize（真实生效值）；
  2. 请求值超过上限时，必须带 pageSizeCapped 且等于实际 pageSize；
  3. pageIndex 越界返回空列表 + 原 total，不是报错、也不是重复第一页。
"""
import json, os, sys, urllib.request

BASE = os.environ.get("SS_BASE", "").rstrip("/")
KEY = os.environ.get("SS_MCP_KEY", "")

# 目前接了口径的工具：(工具名, 参数, pageSize 上限)
CAPPED = [
    ("list_tasks", {"pageIndex": 1, "pageSize": 1000}, 200),
    ("list_assets", {"asset_type": "asset", "pageIndex": 1, "pageSize": 1000}, 200),
    ("list_assets", {"asset_type": "IPAsset", "pageIndex": 1, "pageSize": 1000}, 10),
    ("list_pocs", {"pageIndex": 1, "pageSize": 1000}, 200),
    # 2026-11-30：补上这两条后，所有带分页的列表工具都回了真实生效值
    ("list_sensitive_rules", {"pageIndex": 1, "pageSize": 1000}, 200),
    ("list_nuclei_results", {"pageIndex": 1, "pageSize": 1000}, 200),
]

# 还没接分页口径的工具：先记录，不判失败（避免一次改太多）
PENDING = []


def call(name, args):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": name, "arguments": args}}).encode()
    req = urllib.request.Request(BASE + "/mcp", data=body, method="POST", headers={
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        "X-API-Key": KEY,
    })
    raw = urllib.request.urlopen(req, timeout=120).read().decode()
    if raw.lstrip().startswith(("data:", "event:")):
        parts = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = parts[-1] if parts else raw
    d = json.loads(raw)
    res = d.get("result") or {}
    txt = "".join(c.get("text", "") for c in res.get("content") or [])
    if res.get("isError"):
        return {"_tool_error": txt[:120]}
    try:
        return json.loads(txt)
    except Exception:
        return {"_raw": txt[:120]}


def main():
    if not BASE or not KEY:
        print("需要 SS_BASE 与 SS_MCP_KEY")
        print("MCP_PAGING=FAIL")
        return 1
    bad = []
    for name, args, cap in CAPPED:
        d = call(name, args)
        label = name + "/" + str(args.get("asset_type", ""))
        if "_tool_error" in d or "_raw" in d:
            bad.append("%s 调用失败: %s" % (label, str(d)[:80]))
            continue
        size = d.get("pageSize")
        capped = d.get("pageSizeCapped")
        if size is None:
            bad.append("%s 回执缺 pageSize（调用方无法判断是否被收敛）" % label)
            continue
        if size > cap:
            bad.append("%s pageSize=%s 超过上限 %d" % (label, size, cap))
        if capped is None:
            bad.append("%s 请求 1000 却缺 pageSizeCapped" % label)
        elif capped != size:
            bad.append("%s pageSizeCapped=%s 与实际 pageSize=%s 不一致" % (label, capped, size))
    # 越界页：返回空列表 + 原 total，不报错
    for name, extra in (("list_tasks", {}), ("list_assets", {"asset_type": "asset"})):
        args = dict(extra)
        args.update({"pageIndex": 99999, "pageSize": 20})
        d = call(name, args)
        if "_tool_error" in d:
            bad.append("%s 越界 pageIndex 报错（应返回空列表）" % name)
            continue
        rows = d.get("list") or []
        if rows:
            bad.append("%s 越界 pageIndex 仍返回 %d 行" % (name, len(rows)))
        if not isinstance(d.get("total"), (int, float)) or d.get("total") <= 0:
            bad.append("%s 越界 pageIndex 丢了 total" % name)
    if bad:
        for item in bad:
            print("  ! " + item)
        print("MCP_PAGING=FAIL (%d 处)" % len(bad))
        return 1
    print("已接口径 %d 个工具；待接：%s" % (len(CAPPED), ", ".join(PENDING)))
    print("MCP_PAGING=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())