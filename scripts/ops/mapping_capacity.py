#!/usr/bin/env python3
"""测绘容量报表：还有多少房源、跑得多快、扫完要多久。

为什么要有它：回答「资产发现太慢」时，人手算三个数（未扫根域、完成速率、节点并发）容易各算各的，
结论也就各说各话。这里一次算清，并把瓶颈点明：供给不足 / 队列太浅 / 节点饱和。

口径（与 mapping_feeder.py 保持一致）：
- 房源 = 库内 subdomain.rootDomain 归一化后的根域中，从未出现在任何 task.target 里的那些；
- 已扫 = task.target 去重个数；
- 速率 = task 集合里 endTime 落在最近 24 小时内的条数 / 24（按本地时区算窗口，
  不用 Mongo 的 date 比较 —— creatTime/endTime 是字符串，date 比较会静默错）；
- 低产 = 完成任务里 stats.asset<=0 且 stats.subdomain<=2（feeder 会记 7 天不再补）。

用法（在 prod 上走 ssh）：
    python3 scripts/ops/mapping_capacity.py
    python3 scripts/ops/mapping_capacity.py --local
"""
import argparse
import datetime
import json
import os
import subprocess
import tempfile
import sys

from roots import MULTI_SUFFIX, _SUFFIX_LEAD

MONGO = ["sudo", "-n", "docker", "exec", "-i", "scopesentry-mongodb", "mongosh", "-u", "admin",
         "-p", "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin", "ScopeSentry", "--quiet"]
SSH = ["ssh", "-o", "ConnectTimeout=25", "-J", "dev-tx-sh-app-01", "ubuntu@1.15.46.212"]

JS_TMPL = r"""
var out = {};
var cutoff = "__CUTOFF__";
// 根域归一：库里有 null 和 ".corp.example.com" 这种前导点脏值，它们永远匹配不上 task.target，
// 不归一的话「未扫根域」会被这些幽灵撑大（2026-12-02 实测 samples 里就有 null 与 "." 开头）。
var seen = {};
var dirty = 0;
db.task.distinct("target").forEach(function (t) {
  if (!t) return;
  var v = String(t).trim().replace(/^\.+/, "").toLowerCase();
  if (v) seen[v] = 1;
});
var roots = {};
db.subdomain.distinct("rootDomain").forEach(function (r) {
  if (r === null || r === undefined) { dirty++; return; }
  var v = String(r).trim().replace(/^\.+/, "").toLowerCase();
  if (!v || v.indexOf(".") < 0) { dirty++; return; }
  roots[v] = 1;
});
var all = Object.keys(roots);
out.rootsInLibrary = all.length;
// rootDomain 字段里混着非注册域（实测 qaa.priceline.com / qab.priceline.com 各算一个「根域」），
// 于是「房源」被撑大。这里再按「可注册域」归并一次：取最后两段，多段公共后缀单独处理。
var MULTI = __MULTI_JSON__;
// 用函数表达式而不是 function 声明：mongosh 是逐行 REPL，声明式在管道喂入时偶尔会
// 停在「等待补全」状态，整个脚本就静默跑不完（2026-12-02 踩到）。
var registrable = function (host) {
  var p = host.split(".");
  if (p.length <= 2) return host;
  var last2 = p.slice(-2).join(".");
  if (MULTI[last2]) return p.slice(-3).join(".");
  return last2;
};
var SUFFIX_LEAD = __SUFFIX_JSON__;
var reg = {};
all.forEach(function (h) {
  var g = registrable(h);
  // `org.au` / `com.do` 这种整行就是后缀，不是房源：库内 rootDomain 里也混着这类值
  var parts = g.split(".");
  if (parts.length === 2 && SUFFIX_LEAD[parts[0]]) return;
  reg[g] = 1;
});
out.registrableRoots = Object.keys(reg).length;
var regSeen = {};
Object.keys(seen).forEach(function (t) { regSeen[registrable(t)] = 1; });
out.registrableNeverScanned = Object.keys(reg).filter(function (r) { return !regSeen[r] }).length;
out.dirtyRoots = dirty;
out.scannedTargets = Object.keys(seen).length;
var allReg = Object.keys(reg);
var pending = all.filter(function (r) { return !seen[r] });
out.neverScanned = pending.length;
var pendingReg = allReg.filter(function (r) { return !regSeen[r] });
pending = pendingReg; // 后面的样本一律取自「可注册域且未扫」这一集合
// 样本也要归并：`qaa.priceline.com` 这种其实是 priceline.com 的子域，直接展示会让人以为
// 还有一堆奇怪房源没扫（2026-12-02）。
var sampleReg = [];
var sampleSeen = {};
pending.forEach(function (r) {
  var g = registrable(r);
  if (sampleSeen[g]) return;
  sampleSeen[g] = 1;
  sampleReg.push(g);
});
out.samples = sampleReg.slice(0, 5);
out.finished24h = db.task.countDocuments({ endTime: { $gte: cutoff } });
out.finishedAll = db.task.countDocuments({ status: 3 });
out.lowYield = db.task.countDocuments({ status: 3, "stats.asset": { $lte: 0 }, "stats.subdomain": { $lte: 2 } });
out.lowYield24h = db.task.countDocuments({ status: 3, endTime: { $gte: cutoff },
  "stats.asset": { $type: "number", $lte: 0 }, "stats.subdomain": { $type: "number", $lte: 2 } });
// 墙钟取中位数而不是均值：均值会被「历史上卡在队列里好几天才收尾」的任务拉爆
// （2026-12-02 实测最长一条 8722 分钟 = 6 天，那是队列卡死时代的残留，不是扫描耗时）。
var walls = [];
db.task.find({ status: 3, endTime: { $gte: cutoff } }, { creatTime: 1, endTime: 1 }).forEach(function (t) {
  if (!t.creatTime || !t.endTime) return;
  var a = new Date(String(t.creatTime).replace(/-/g, "/")).getTime();
  var b = new Date(String(t.endTime).replace(/-/g, "/")).getTime();
  if (isNaN(a) || isNaN(b)) return;
  var m = Math.round((b - a) / 60000);
  if (m >= 0) walls.push(m);
});
walls.sort(function (x, y) { return x - y });
out.wallSamples = walls.length;
out.medianWallMin = walls.length ? walls[Math.floor(walls.length / 2)] : null;
out.p90WallMin = walls.length ? walls[Math.min(walls.length - 1, Math.floor(walls.length * 0.9))] : null;
out.pending = db.task.countDocuments({ status: 0 });
out.running = db.task.countDocuments({ status: 1 });
print("CAPACITY=" + JSON.stringify(out));
"""


def run(local: bool, cutoff: str) -> dict:
    js = (JS_TMPL.replace("__CUTOFF__", cutoff)
          .replace("__MULTI_JSON__", json.dumps({k: 1 for k in sorted(MULTI_SUFFIX)}))
          .replace("__SUFFIX_JSON__", json.dumps({k: 1 for k in sorted(_SUFFIX_LEAD)})))
    # 占位符没被替换就等于把 JS 里的裸标识符抛给 mongosh：那条语句静默抛错、
    # 后续语句照跑，结果是一份「看起来有数」的错误报告（2026-12-02 踩到，registrableRoots 变 0）。
    for ph in ("__CUTOFF__", "__MULTI_JSON__", "__SUFFIX_JSON__"):
        if ph in js:
            raise SystemExit("占位符未替换：%s（脚本自身的问题，不要相信这次输出）" % ph)
    # 走临时文件而不是 input=js：mongosh 是逐行 REPL，用管道喂字符串时偶尔会停在
    # 「等待补全」状态、脚本静默跑不完（同一份脚本用 `< file` 喂就一定成功，2026-12-02 踩到）。
    with tempfile.NamedTemporaryFile("w", suffix=".js", delete=False, encoding="utf-8") as fh:
        fh.write(js)
        tmp = fh.name
    try:
        with open(tmp, "rb") as stdin:
            if local:
                p = subprocess.run(["docker", "exec", "-i", "scopesentry-mongodb", "mongosh", "-u", "admin",
                                    "-p", "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin",
                                    "ScopeSentry", "--quiet"], stdin=stdin, capture_output=True, text=True, timeout=180)
            else:
                p = subprocess.run(SSH + [" ".join(MONGO)], stdin=stdin, capture_output=True, text=True, timeout=180)
    finally:
        os.unlink(tmp)
    # mongosh 会把提示符（`ScopeSentry> `）打在输出行前面，不能只认行首。
    for line in (p.stdout or "").splitlines():
        idx = line.find("CAPACITY=")
        if idx >= 0:
            return json.loads(line[idx + len("CAPACITY="):])
    raise SystemExit("拿不到容量数据：\n" + (p.stdout or "")[-800:] + (p.stderr or "")[-400:])


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--local", action="store_true", help="在 prod 主机上直接跑（不经过 ssh）")
    args = ap.parse_args()
    # 本地时区（Asia/Shanghai）的「24 小时前」，格式与库里的字符串一致
    cutoff = (datetime.datetime.utcnow() + datetime.timedelta(hours=8)
              - datetime.timedelta(days=1)).strftime("%Y-%m-%d %H:%M:%S")
    d = run(args.local, cutoff)

    # 口径以「可注册域」为准：rootDomain 字段混着 3 段主机名，按原值算房源会虚高 2~3 倍
    never = d["registrableNeverScanned"]
    rate = d["finished24h"] / 24.0
    eta_days = (never / rate / 24.0) if rate > 0 else float("inf")
    low_ratio = (d["lowYield"] / d["finishedAll"] * 100.0) if d["finishedAll"] else 0.0

    print("窗口起点 %s（本地时区，24h）" % cutoff)
    print("库内 rootDomain 去重 %d（脏值跳过 %d）· 其中可注册域 %d"
          % (d["rootsInLibrary"], d["dirtyRoots"], d["registrableRoots"]))
    print("已作为目标扫过 %d · 从未主动测绘 %d（按可注册域归并后 %d）"
          % (d["scannedTargets"], never, d["registrableNeverScanned"]))
    print("近 24h 收尾 %d 个（%.1f/h）· 全部完成 %d · 低产 %d（%.0f%%）"
          % (d["finished24h"], rate, d["finishedAll"], d["lowYield"], low_ratio))
    if d.get("medianWallMin") is not None:
        print("墙钟（创建→完成，近 24h %d 个样本）：中位 %d 分钟 · P90 %d 分钟"
              % (d["wallSamples"], d["medianWallMin"], d["p90WallMin"]))
    print("队列：待开始 %d · 运行中 %d" % (d["pending"], d["running"]))
    if d["samples"]:
        print("未扫样本：%s" % ", ".join(d["samples"]))

    if never == 0:
        print("结论：房源已扫完，慢只是「没有新根域」，不是系统问题。")
    elif d["pending"] <= 2:
        print("结论：供给不足 —— 有 %d 个未扫根域但队列是空的，问题在 feeder 的 limit/max-queue 闸门。" % never)
    elif rate > 0 and eta_days <= 7:
        print("结论：健康。按当前 %.1f/h，剩余房源约 %.1f 天扫完。" % (rate, eta_days))
    else:
        print("结论：节点饱和 —— 队列有货、速率被节点吞吐卡住：按 %.1f/h 剩余 %.0f 天。"
              "要提高只能加节点或加核，继续加大 max-queue 只会把队列拉长。" % (rate, eta_days))
    return 0


if __name__ == "__main__":
    sys.exit(main())
