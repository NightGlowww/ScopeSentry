#!/usr/bin/env python3
"""MCP 权限边界验证：受限 key 只能看到、也只能调用它 scope 内的工具。

为什么单独一条：其它门禁都用全权 key 跑，**验的是「能不能用」，不是「该不该允许」**。
权限边界破了不会报错——一个 asset:read 的 key 照样能删任务，而且谁都看不出来。

跑法（需要一个只有 asset:read 的 key）：
  SS_BASE=http://host:8082 SS_MCP_KEY_LIMITED=ssk_xxx python3 scripts/ci/mcp_scope_enforcement.py

断言：
  1) tools/list 数量严格小于全权 key 看到的总数；
  2) 读工具（list_assets）成功；
  3) 写/其它域的写工具（delete_task / create_scan_task）返回 insufficient scope 类错误；
  4) 错误信息里点名缺的 scope（便于调用方修 key 配置）。
"""
import json, os, sys, time, urllib.error, urllib.request

BASE = os.environ.get("SS_BASE", "").rstrip("/")
KEY = os.environ.get("SS_MCP_KEY_LIMITED", "")
# 可选：给 SS_TOKEN 时额外验「限速」与「过期」两条边界（会用 REST 临时建 key，跑完即删）
TOKEN = os.environ.get("SS_TOKEN", "")
FULL_COUNT = int(os.environ.get("SS_MCP_FULL_TOOL_COUNT", "111"))


def rpc(method, params=None):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params or {}}).encode()
    req = urllib.request.Request(BASE + "/mcp", data=body, method="POST", headers={
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        "X-API-Key": KEY,
    })
    try:
        raw = urllib.request.urlopen(req, timeout=60).read().decode()
    except urllib.error.HTTPError as e:
        # scope 不足时服务端直接回 HTTP 403（不是 JSON-RPC error），
        # 不接住就会把「正确地拒绝了」当成脚本崩溃（本轮实测踩到）。
        raw = e.read().decode() or ""
        if e.code == 403:
            return {"error": {"code": 403, "message": raw[:200] or "forbidden (insufficient scope)"}}
    if raw.lstrip().startswith(("data:", "event:")):
        parts = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = parts[-1] if parts else raw
    return json.loads(raw)


def call(name, args):
    d = rpc("tools/call", {"name": name, "arguments": args})
    if d.get("error"):
        return "DENY", str(d["error"].get("message", ""))[:120]
    res = d.get("result") or {}
    txt = "".join(c.get("text", "") for c in (res.get("content") or []) if c.get("type") == "text")
    return ("ERR" if res.get("isError") else "OK"), txt[:120]


def rest(path, body=None, method="POST"):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method, headers={
        "Content-Type": "application/json",
        "Authorization": "Bearer " + TOKEN,
    })
    raw = urllib.request.urlopen(req, timeout=60).read().decode()
    return json.loads(raw) if raw.strip().startswith("{") else {}


def mint_key(name, extra=None):
    payload = {"name": name, "scope": ["asset:read"], "tools": ["*"]}
    if extra:
        payload.update(extra)
    d = rest("/api/mcp/keys", payload).get("data") or {}
    return d.get("key"), d.get("id")


def drop_key(kid):
    if kid:
        try:
            rest("/api/mcp/keys/" + str(kid), None, "DELETE")
        except Exception:
            pass


def call_with(key, name, args):
    """用一个临时 key 调一次，返回 (http_status, 解析后的 body)。"""
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": name, "arguments": args}}).encode()
    req = urllib.request.Request(BASE + "/mcp", data=body, method="POST", headers={
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        "X-API-Key": key,
    })
    try:
        resp = urllib.request.urlopen(req, timeout=60)
        return resp.getcode(), {}
    except urllib.error.HTTPError as e:
        return e.code, {}


def auth_boundaries(bad):
    """限速与过期：这两条在中间件里，需要额外 key 才能验。"""
    rl_key, rl_id = mint_key("ci-gate-rl", {"rateLimitPerMin": 2})
    exp_key = exp_id = None
    try:
        if not rl_key:
            bad.append("无法创建限速测试 key（SS_TOKEN 权限不足？）")
        else:
            codes = [call_with(rl_key, "list_assets", {"asset_type": "asset", "pageIndex": 1, "pageSize": 1})[0]
                     for _ in range(4)]
            print("限速（limit=2）4 次调用 -> %s" % codes)
            if 429 not in codes:
                bad.append("限速没生效：4 次调用没有出现 429（%s）" % codes)
    finally:
        drop_key(rl_id)
    past = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - 3600))
    exp_key, exp_id = mint_key("ci-gate-exp", {"expiresAt": past})
    try:
        if exp_key:
            code, body = call_with(exp_key, "list_assets", {"asset_type": "asset", "pageIndex": 1, "pageSize": 1})
            print("过期 key 调用 -> %s" % code)
            if code != 403:
                bad.append("过期 key 没有被拒（HTTP %s）" % code)
    finally:
        drop_key(exp_id)


def main():
    if not BASE or not KEY:
        print("需要 SS_BASE 与 SS_MCP_KEY_LIMITED（只含 asset:read 的 key）")
        print("MCP_SCOPE_ENFORCE=SKIP")
        return 0
    bad = []
    tl = rpc("tools/list")
    tools = (tl.get("result") or {}).get("tools") or []
    n = len(tools)
    print("受限 key 可见工具数：%d（全权 %d）" % (n, FULL_COUNT))
    if n >= FULL_COUNT:
        bad.append("tools/list 未按 scope 过滤（受限 key 看到了全部 %d 个）" % n)
    kind, txt = call("list_assets", {"asset_type": "asset", "pageIndex": 1, "pageSize": 1})
    print("  list_assets -> %s" % kind)
    if kind != "OK":
        bad.append("asset:read 的 key 调 list_assets 失败：%s" % txt)
    for name, args in (("delete_task", {"ids": ["000000000000000000000000"]}),
                       ("create_scan_task", {"name": "x", "target": "x.invalid", "node": ["n"], "template": "t"})):
        kind, txt = call(name, args)
        print("  %-18s -> %s %s" % (name, kind, txt[:70]))
        if kind != "DENY":
            bad.append("%s 没有被 scope 拦住（返回 %s）" % (name, kind))
        elif "scope" not in txt:
            bad.append("%s 的拒绝信息里没说缺哪个 scope：%s" % (name, txt))
    if TOKEN:
        auth_boundaries(bad)
    if bad:
        for b in bad:
            print("  ! " + b)
        print("MCP_SCOPE_ENFORCE=FAIL (%d 处)" % len(bad))
        return 1
    print("MCP_SCOPE_ENFORCE=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())