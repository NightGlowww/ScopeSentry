#!/usr/bin/env python3
"""按根域统计「新增资产」，用来判断候选池质量。

为什么要这个脚本：
  任务统计里的 stats.asset 统计的是「碰到」的资产（去重后可能一条都没新增），
  2026-12-04 实测：6 个任务统计 558 个「资产」，资产库只新增 1 条。
  所以判断候选好不好，必须看 asset 集合里**新出现的文档**按根域怎么分布。

输出两列对照：
  - 本次窗口内该根域新增了多少资产；
  - 该根域在库里的子域总数（作为「这块面有多大」的分母）。

用法：
    python3 scripts/ops/new_asset_by_root.py --hours 6
    python3 scripts/ops/new_asset_by_root.py --hours 6 --top 30
"""
import argparse
import datetime
import json
import subprocess
import sys
import tempfile

MONGO = ["sudo", "-n", "docker", "exec", "-i", "scopesentry-mongodb", "mongosh", "-u", "admin",
         "-p", "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin", "ScopeSentry", "--quiet"]
SSH = ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=25", "-J", "dev-tx-sh-app-01",
       "ubuntu@1.15.46.212"]

JS = r"""
var since = "__SINCE__";
var out = {};
db.asset.find({time:{$gte:since}},{host:1}).forEach(function(a){
  var h = (a.host||"").toLowerCase(); if (!h) return;
  out[h] = (out[h]||0) + 1;
});
var subs = {};
db.subdomain.aggregate([{$group:{_id:"$rootDomain",n:{$sum:1}}}]).forEach(function(x){ if(x._id) subs[x._id]=x.n; });
print("DATA=" + JSON.stringify({hosts: out, subs: subs}));
"""


def run(js, local):
    with tempfile.NamedTemporaryFile("w", suffix=".js", delete=False, encoding="utf-8") as fh:
        fh.write(js)
        tmp = fh.name
    cmd = MONGO if local else SSH + [" ".join(MONGO)]
    with open(tmp, "rb") as stdin:
        p = subprocess.run(cmd, stdin=stdin, capture_output=True, text=True, timeout=300)
    for line in (p.stdout or "").splitlines():
        i = line.find("DATA=")
        if i >= 0:
            return json.loads(line[i + 5:])
    raise SystemExit("no data:\n" + (p.stdout or "")[-400:] + (p.stderr or "")[-300:])


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--hours", type=float, default=6.0)
    ap.add_argument("--top", type=int, default=20)
    ap.add_argument("--local", action="store_true")
    args = ap.parse_args()

    since = (datetime.datetime.now() - datetime.timedelta(hours=args.hours)).strftime("%Y-%m-%d %H:%M:%S")
    d = run(JS.replace("__SINCE__", since), args.local)
    hosts, subs = d["hosts"], d["subs"]
    # host -> 根域：用最后两段近似（够用来排序，精确口径在服务端的 rootdomain 包）
    roots = {}
    for h in hosts:
        parts = h.split(".")
        if len(parts) >= 2:
            roots[".".join(parts[-2:])] = roots.get(".".join(parts[-2:]), 0) + 1
    rows = sorted(roots.items(), key=lambda kv: -kv[1])[:args.top]
    print("窗口 %s → 现在（%.1f 小时）：新增 %d 个资产主机，覆盖 %d 个根域" % (since, args.hours, len(hosts), len(roots)))
    print()
    print("%-32s %8s %8s %8s" % ("根域", "新增资产", "库内子域", "资产/子域"))
    for r, n in rows:
        s = subs.get(r, 0)
        print("%-32s %8d %8d %8s" % (r, n, s, ("%.2f" % (n / s)) if s else "-"))


if __name__ == "__main__":
    sys.exit(main())
