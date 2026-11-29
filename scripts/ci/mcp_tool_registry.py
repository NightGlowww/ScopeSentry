#!/usr/bin/env python3
"""声明的 MCP 工具必须真的注册到服务端（tools/list 里能找到）。

背景（2026-11-30）：create_export_task 因为一个 jsonschema tag 让 go-sdk panic，
addTool 的 recover 把它静默跳过 —— tools/list 里没有它，客户端只看到 unknown tool，
而本地所有门禁全绿。日志里其实有一行 ERROR，但没人看日志。

这条门禁把「声明 vs 实际注册」变成可执行断言：源码里的工具名集合 ⊆ 线上 tools/list。
少一个就说明注册期 panic 了；多一个说明服务端跑着旧版本（或源码少提交）。

需要 SS_BASE + SS_MCP_KEY；没有就 SKIP。
"""
import json, os, pathlib, re, sys, urllib.request

ROOT = pathlib.Path(__file__).resolve().parents[2]
SRC_FILES = [ROOT / "internal/mcp/tools.go"] + sorted((ROOT / "internal/mcp").glob("tools_*.go"))


def declared_names():
    names = set()
    for p in SRC_FILES:
        if p.exists():
            names.update(re.findall(r'Name:\s+"([a-z0-9_]+)"', p.read_text(encoding="utf-8")))
    return names


def live_names(base, key):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": {}}).encode()
    req = urllib.request.Request(base.rstrip("/") + "/mcp", data=body, method="POST", headers={
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        "X-API-Key": key,
    })
    raw = urllib.request.urlopen(req, timeout=90).read().decode()
    if raw.lstrip().startswith(("data:", "event:")):
        parts = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = parts[-1] if parts else raw
    d = json.loads(raw)
    return {t.get("name") for t in (d.get("result") or {}).get("tools") or []}


def main():
    base = os.environ.get("SS_BASE", "").rstrip("/")
    key = os.environ.get("SS_MCP_KEY", "")
    if not base or not key:
        print("MCP_TOOL_REGISTRY=SKIP 需要 SS_BASE + SS_MCP_KEY")
        return 0
    want = declared_names()
    if len(want) < 10:
        print("MCP_TOOL_REGISTRY=FAIL 解析源码工具名失败（只拿到 %d 个）" % len(want))
        return 1
    try:
        got = live_names(base, key)
    except Exception as exc:
        print("MCP_TOOL_REGISTRY=FAIL 拉 tools/list 失败：%s" % exc)
        return 1
    missing = sorted(want - got)
    extra = sorted(got - want)
    if missing:
        print("声明了但服务端没注册（注册期 panic，客户端看到 unknown tool）：")
        for n in missing:
            print("  ! " + n)
    if extra:
        print("服务端有、源码里没有（线上跑着旧版或漏提交）：")
        for n in extra:
            print("  ? " + n)
    if missing or extra:
        print("MCP_TOOL_REGISTRY=FAIL (missing=%d extra=%d)" % (len(missing), len(extra)))
        return 1
    print("声明 %d 个工具，线上 tools/list 一致" % len(want))
    print("MCP_TOOL_REGISTRY=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())