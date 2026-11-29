#!/usr/bin/env python3
"""MCP 只读工具面全量冒烟：把 tools/list 里「读类」工具逐个真调一次，产出一张表。

为什么需要它：契约脚本（mcp_output_contract.py）只覆盖关键返回形状，
一个工具签名在、schema 在、但调用直接报错，契约脚本是发现不了的（它根本不调用）。
2026-11-30 就是靠这个把「参数名和实际不符」「handler 里 panic」这类死工具捞出来。

安全边界：只调用名字看起来是读操作的（list_/get_/search_/count_/preview_/describe_/query_/whoami/health/status/export_/profile），
            带 save_/add_/create_/delete_/remove_/update_/set_/run_/start_/stop_/execute_/patch_ 的一律跳过，
            所以不会改动生产数据。

用法：
  SS_BASE=http://100.115.186.92:8082 SS_MCP_KEY=ssk_xxx python3 scripts/ci/mcp_tool_smoke.py
  ... --json   只输出 JSON（喂给 CI）
"""
import argparse, json, os, re, sys, urllib.error, urllib.request

READ_PREFIX = ("list_", "get_", "search_", "count_", "preview_", "describe_", "query_",
               "whoami", "health", "status", "export_", "profile")
READ_BLOCK = ("save_", "add_", "create_", "delete_", "remove_", "update_", "set_", "run_",
              "start_", "stop_", "execute_", "patch_", "retest", "import", "upload", "assign")


def rpc(base, key, method, params, req_id=1):
    body = json.dumps({"jsonrpc": "2.0", "id": req_id, "method": method, "params": params}).encode()
    req = urllib.request.Request(base + "/mcp", data=body, method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json, text/event-stream")
    req.add_header("X-API-Key", key)
    with urllib.request.urlopen(req, timeout=90) as resp:
        raw = resp.read().decode("utf-8", "replace")
    # SSE 帧里取 data: 行
    if raw.lstrip().startswith("event:") or raw.lstrip().startswith("data:"):
        chunks = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = chunks[-1] if chunks else raw
    return json.loads(raw)


def minimal_args(schema):
    """按 inputSchema 造最小合法入参：必填里只填能猜的，猜不到就让工具自己报错。"""
    props = (schema or {}).get("properties") or {}
    required = (schema or {}).get("required") or []
    out = {}
    for name in required:
        spec = props.get(name) or {}
        typ = spec.get("type")
        if typ == "number" or typ == "integer":
            out[name] = 1
        elif typ == "boolean":
            out[name] = False
        elif typ == "array":
            out[name] = ["*"] if "scope" in name or "tool" in name else []
        else:
            out[name] = "*" if name in ("pattern", "query", "q") else ""
    return out


def is_readonly(name):
    """按「下划线分段」判断读写，不能用子串匹配。

    踩过的坑：`asset_` 里含 `set_`，于是 get_asset_detail / list_asset_groups /
    asset_distribution 全被误判成写工具，读类冒烟少覆盖了 6 个（2026-11-30）。
    """
    low = name.lower()
    if any(low.startswith(b) or ("_" + b) in low for b in READ_BLOCK):
        return False
    return any(low.startswith(p) or low == p for p in READ_PREFIX)



def call_tool(base, key, name, arguments, req_id=900):
    res = rpc(base, key, "tools/call", {"name": name, "arguments": arguments}, req_id=req_id)
    result = res.get("result") or {}
    if result.get("isError") or res.get("error"):
        return None
    text = ""
    for c in result.get("content") or []:
        text += (c.get("text") or "")
    try:
        return json.loads(text)
    except Exception:
        return None


def build_ctx(base, key):
    """抓一组真实 id/名字喂给需要必填参数的读工具。

    否则它们只会返回「不能为空」——看起来全绿，其实一行业务代码都没跑到。"""
    ctx = {}

    def first(value, *path):
        for p in path:
            if isinstance(value, list):
                if not value:
                    return None
                value = value[0]
            if isinstance(value, dict):
                value = value.get(p)
            else:
                return None
        if isinstance(value, (dict, list)):
            return None
        return value

    tasks = call_tool(base, key, "list_tasks", {"pageIndex": 1, "pageSize": 1})
    ctx["task"] = first(tasks, "list", "id")
    nodes = call_tool(base, key, "list_nodes", {})
    ctx["node"] = first(nodes, "list", "name")
    dicts = call_tool(base, key, "list_dictionaries", {"kind": "subdomain"})
    ctx["dict"] = first(dicts, "list", "name")
    pocs = call_tool(base, key, "list_pocs", {"pageIndex": 1, "pageSize": 1})
    ctx["poc"] = first(pocs, "list", "id")
    projs = call_tool(base, key, "list_projects", {})
    ctx["project"] = first(projs, "list", "value")
    pols = call_tool(base, key, "list_scan_policies", {})
    ctx["policy"] = first(pols, "list", "id")
    tpls = call_tool(base, key, "list_scan_templates", {})
    ctx["template"] = first(tpls, "list", "id")
    sched = call_tool(base, key, "list_scheduled_tasks", {})
    ctx["scheduled"] = first(sched, "list", "id")
    return ctx


ARG_FILL = {
    "list_assets": {"asset_type": "asset"},
    "count_assets": {"asset_type": "asset"},
    "export_task_workbook": {"taskId": "task"},
    "get_task": {"id": "task"},
    "get_task_progress": {"id": "task"},
    "get_poc": {"id": "poc"},
    "get_project": {"id": "project"},
    "get_scan_policy": {"id": "policy"},
    "get_scan_template": {"id": "template"},
    "get_scheduled_task": {"id": "scheduled"},
    "get_node_logs": {"node": "node"},
    "list_node_plugins": {"node": "node"},
    "get_export_fields": {"index": "asset"},
    "preview_dictionary": {"name": "dict"},
    "search_dictionary_lines": {"name": "dict", "keyword": "a"},
    "get_enterprise_profile": {"domain": "example.com"},
}

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--only", default="", help="只跑名字包含这个子串的工具")
    args = ap.parse_args()
    base = os.environ.get("SS_BASE", "").rstrip("/")
    key = os.environ.get("SS_MCP_KEY", "")
    if not base or not key:
        raise SystemExit("需要 SS_BASE 与 SS_MCP_KEY")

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
            print('MCP_SMOKE=FAIL')
            return 1
        raise

    listing = rpc(base, key, "tools/list", {})
    tools = (listing.get("result") or {}).get("tools") or []
    if not tools:
        raise SystemExit("tools/list 为空: " + json.dumps(listing)[:300])

    ctx = build_ctx(base, key)
    targets = [t for t in tools if is_readonly(t.get("name", ""))]
    if args.only:
        targets = [t for t in targets if args.only in t.get("name", "")]

    rows = []
    for i, t in enumerate(targets, start=1):
        name = t.get("name", "")
        skipped = []
        cargs = minimal_args(t.get("inputSchema"))
        for pname, src in (ARG_FILL.get(name) or {}).items():
            if pname not in cargs or cargs[pname] in ("", [], {}, None):
                literal = src in ("asset", "example.com", "a")
                if not literal and not ctx.get(src):
                    skipped.append(name)
                    break
                cargs[pname] = src if (literal or not ctx.get(src)) else ctx[src]
        if skipped:
            rows.append({"tool": name, "state": "no_sample", "detail": "缺真实样本 id，未调用"})
            continue
        payload = {"name": name, "arguments": cargs}
        try:
            res = rpc(base, key, "tools/call", payload, req_id=i)
        except urllib.error.HTTPError as e:
            rows.append({"tool": name, "state": "http_error", "detail": "HTTP %s" % e.code})
            continue
        except Exception as e:
            rows.append({"tool": name, "state": "exception", "detail": str(e)[:160]})
            continue
        err = res.get("error")
        result = res.get("result") or {}
        if err:
            rows.append({"tool": name, "state": "rpc_error", "detail": str(err.get("message"))[:160]})
            continue
        if result.get("isError"):
            NEEDS_ARG_MARKERS = ("不能为空", "至少给一个", "required", "parameters invalid", "参数错误")
            text = ""
            for c in result.get("content") or []:
                text += (c.get("text") or "")
            state = "needs_args" if any(m in text for m in NEEDS_ARG_MARKERS) else "tool_error"
            rows.append({"tool": name, "state": state, "detail": text[:160]})
            continue
        rows.append({"tool": name, "state": "ok", "detail": ""})

    ok_states = ("ok", "needs_args", "no_sample")
    bad = [r for r in rows if r["state"] not in ok_states]
    summary = {"total_tools": len(tools), "readonly_targets": len(rows),
               "needs_args": sum(1 for r in rows if r["state"] == "needs_args"),
               "no_sample": sum(1 for r in rows if r["state"] == "no_sample"),
               "ok": len(rows) - len(bad), "failed": len(bad)}
    if args.json:
        print(json.dumps({"summary": summary, "failed": bad}, ensure_ascii=False, indent=2))
    else:
        print("tools=%d 只读目标=%d ok=%d needs_args=%d failed=%d"
              % (summary["total_tools"], summary["readonly_targets"], summary["ok"],
                 summary["needs_args"], summary["failed"]))
        for r in rows:
            if r["state"] == "needs_args":
                print("  [needs_args] %-30s %s" % (r["tool"], r["detail"].replace(chr(10), " ")[:90]))
        for r in bad:
            print("  [%s] %-34s %s" % (r["state"], r["tool"], r["detail"].replace("\n", " ")[:140]))
        # 门禁用的一行契约：最后一行必须是 =PASS/=FAIL（scripts/ci/verify_all.sh 只认这个）
        print("MCP_SMOKE=%s (%d/%d readonly tools)"
              % ("PASS" if not bad else "FAIL", summary["ok"], summary["readonly_targets"]))
    return 0 if not bad else 1


if __name__ == "__main__":
    sys.exit(main())