#!/usr/bin/env python3
"""测绘产出分档统计：回答「哪些房源值得扫、策略换了之后有没有变好」。

为什么要单独一个脚本：这些数之前是我临时敲 mongosh 敲出来的，口径散在三处 ——
分档用「该根域当前库内子域条数」，低产用 stats.asset=0 且 stats.subdomain<=2。
换个窗口重算时，谁都不记得上次是怎么算的。

注意一个测量陷阱：分档是按**当前**库存算的，不是派任务时的库存。
一个派单时库存为 0 的根域，扫完可能产出上百条子域，于是它出现在「20~299」档里。
所以「0 条」这一档的实测样本天然偏少 —— 它是对的方向，不是精确的队列快照。

用法（走 ssh，prod 上直接跑加 --local）：
    python3 scripts/ops/mapping_yield.py --since "2026-12-02 18:00:00"
    python3 scripts/ops/mapping_yield.py --since ... --until ...
"""
import argparse
import datetime
import json
import os
import subprocess
import sys
import tempfile

MONGO = ["sudo", "-n", "docker", "exec", "-i", "scopesentry-mongodb", "mongosh", "-u", "admin",
         "-p", "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin", "ScopeSentry", "--quiet"]
SSH = ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=25", "-J", "dev-tx-sh-app-01",
       "ubuntu@1.15.46.212"]

JS = r"""
var since = "__SINCE__", until = "__UNTIL__";
var q = { status: 3, endTime: { $gte: since } };
if (until) q.endTime.$lt = until;
function num(v) {
  if (v === null || v === undefined) return 0;
  if (typeof v === "number") return v;
  try { return Number(v.toString()) } catch (e) { return 0 }
}
var rows = db.task.find(q, { target: 1, stats: 1 }).toArray();
var roots = rows.map(function (r) { return r.target }).filter(Boolean);
var inv = {};
db.subdomain.aggregate([{ $match: { rootDomain: { $in: roots } } },
  { $group: { _id: "$rootDomain", n: { $sum: 1 } } }]).forEach(function (x) { inv[x._id] = x.n });
function band(k) {
  if (k === 0) return "0";
  if (k <= 5) return "1-5";
  if (k <= 19) return "6-19";
  if (k <= 299) return "20-299";
  return "300+";
}
var agg = {}, total = { n: 0, zero: 0, low: 0 };
rows.forEach(function (r) {
  var a = num(r.stats && r.stats.asset), s = num(r.stats && r.stats.subdomain);
  var b = band(inv[r.target] || 0);
  var x = agg[b] || (agg[b] = { n: 0, asset: 0, zero: 0, low: 0 });
  x.n++; x.asset += a;
  if (a === 0) { x.zero++; total.zero++ }
  if (a === 0 && s <= 2) { x.low++; total.low++ }
  total.n++;
});
print("YIELD=" + JSON.stringify({ total: total, bands: agg }));
"""


def run(js: str, local: bool) -> dict:
    with tempfile.NamedTemporaryFile("w", suffix=".js", delete=False, encoding="utf-8") as fh:
        fh.write(js)
        tmp = fh.name
    try:
        with open(tmp, "rb") as stdin:
            if local:
                p = subprocess.run(MONGO, stdin=stdin, capture_output=True, text=True, timeout=300)
            else:
                p = subprocess.run(SSH + [" ".join(MONGO)], stdin=stdin, capture_output=True,
                                   text=True, timeout=300)
    finally:
        os.unlink(tmp)
    for line in (p.stdout or "").splitlines():
        i = line.find("YIELD=")
        if i >= 0:
            return json.loads(line[i + len("YIELD="):])
    raise SystemExit("拿不到分档数据：\n" + (p.stdout or "")[-600:] + (p.stderr or "")[-300:])


def pct(a: int, b: int) -> int:
    return int(round(a * 100.0 / b)) if b else 0


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--since", required=True, help="起始时间 YYYY-MM-DD HH:MM:SS（本地时区）")
    ap.add_argument("--until", default="", help="结束时间（可选）")
    ap.add_argument("--local", action="store_true")
    args = ap.parse_args()

    js = JS.replace("__SINCE__", args.since).replace("__UNTIL__", args.until)
    d = run(js, args.local)
    t, bands = d["total"], d["bands"]
    if not t["n"]:
        print("窗口内没有已完成任务")
        return 0

    print("窗口 %s → %s：%d 个完成任务" % (args.since, args.until or "现在", t["n"]))
    print("零资产 %d（%d%%）· 低产 %d（%d%%）"
          % (t["zero"], pct(t["zero"], t["n"]), t["low"], pct(t["low"], t["n"])))
    print()
    print("%-8s %6s %10s %8s %8s" % ("库存档", "任务", "均产出", "零产出", "低产"))
    for key in ["0", "1-5", "6-19", "20-299", "300+"]:
        x = bands.get(key)
        if not x:
            continue
        print("%-8s %6d %10.1f %7d%% %7d%%"
              % (key, x["n"], x["asset"] / float(x["n"]), pct(x["zero"], x["n"]), pct(x["low"], x["n"])))
    print()
    print("注：库存按「当前」子域条数算，不是派单时的值；派单时库存为 0 的根域扫完会落到更高的档。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
