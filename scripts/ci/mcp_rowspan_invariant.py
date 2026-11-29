#!/usr/bin/env python3
"""IPAsset 行跨度不变量门禁：ipRowSpan / portRowSpan 必须与实际行数一致。

为什么单独一条门禁（2026-11-30）：
  前端 IP.vue 直接用 row.ipRowSpan / row.portRowSpan 做 el-table 的合并单元格。
  这两个数一旦和实际行数脱节，表格就错位——而且错得很隐蔽：数据都在，只是格子跨错行。
  历史上踩过两次：一次是自己的裁剪代码砍了 payload（span 没错，是我错了），
  一次是单 IP 端口太多触发上限，必须让 IPRowSpan 跟着「实际吐出行数」走。

断言（各取 3 页 / 60 个 IP）：
  1. 每个 IP 的 ipRowSpan == 该 IP 在本页的行数；
  2. 每个 (ip, port) 连续段的 portRowSpan == 该段行数；
  3. 被截断的 IP（portsTruncated=true）必须带 portsTotal，且 portsTotal > 实际行数。
"""
import collections, json, os, sys, urllib.request


def call(base, key, name, args):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": name, "arguments": args}}).encode()
    req = urllib.request.Request(base + "/mcp", data=body, method="POST", headers={
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        "X-API-Key": key,
    })
    raw = urllib.request.urlopen(req, timeout=180).read().decode()
    if raw.lstrip().startswith(("data:", "event:")):
        parts = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = parts[-1] if parts else raw
    d = json.loads(raw)
    return "".join(c.get("text", "") for c in (d.get("result") or {}).get("content") or [])


def main():
    base = os.environ.get("SS_BASE", "").rstrip("/")
    key = os.environ.get("SS_MCP_KEY", "")
    if not base or not key:
        print("需要 SS_BASE 与 SS_MCP_KEY")
        print("MCP_ROWSPAN=FAIL")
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
            print('MCP_ROWSPAN=FAIL')
            return 1
        raise

    bad = []
    rows_total = 0
    groups_total = 0
    truncated_seen = 0
    for page in (1, 2, 3):
        d = json.loads(call(base, key, "list_assets",
                            {"asset_type": "IPAsset", "pageIndex": page, "pageSize": 20}))
        rows = d.get("list") or []
        rows_total += len(rows)
        per_ip = collections.Counter()
        ip_span = {}
        for row in rows:
            ip = row.get("ip")
            per_ip[ip] += 1
            ip_span.setdefault(ip, row.get("ipRowSpan"))
            if row.get("portsTruncated"):
                truncated_seen += 1
                if not row.get("portsTotal"):
                    bad.append(("ip %s 标了 portsTruncated 却没有 portsTotal" % ip))
                elif int(row["portsTotal"]) <= per_ip[ip]:
                    bad.append(("ip %s portsTotal=%s 不大于实际行数" % (ip, row["portsTotal"])))
        for ip, n in per_ip.items():
            span = ip_span.get(ip)
            if span is None:
                continue
            if int(span) != n:
                bad.append(("ip %s ipRowSpan=%s 实际 %d 行" % (ip, span, n)))
        i = 0
        while i < len(rows):
            cur = (rows[i].get("ip"), rows[i].get("port"))
            j = i
            while j < len(rows) and (rows[j].get("ip"), rows[j].get("port")) == cur:
                j += 1
            groups_total += 1
            pspan = rows[i].get("portRowSpan")
            if pspan and int(pspan) != (j - i):
                bad.append(("ip=%s port=%s portRowSpan=%s 实际 %d 行" % (cur[0], cur[1], pspan, j - i)))
            i = j

    if bad:
        for item in bad[:8]:
            # bad 里存的是字符串，不是元组（2026-11-30 打印成 "! i" 才发现）
            print("  ! " + str(item))
        print("MCP_ROWSPAN=FAIL (%d 处不一致 / %d 行)" % (len(bad), rows_total))
        return 1
    print("%d 行 · %d 个端口组 · 截断 IP %d 个，跨度全部一致" % (rows_total, groups_total, truncated_seen))
    print("MCP_ROWSPAN=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())