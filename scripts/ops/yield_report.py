#!/usr/bin/env python3
"""产出一页纸：入库曲线 + 每任务产出 + 候选池。

为什么单独一个脚本：这几个数我一天里用临时 mongosh 查了十几次，每次口径都略有差别，
有两次还因为窗口选错得出了相反结论（见 docs/audit/MAPPING_BASELINE.md 2026-12-03 的两次纠正）。
口径固化在这里：

  - 产出看**资产入库时间**（asset.time），不看任务的 creatTime ——
    按 creatTime 分桶会把「昨天创建、今天跑完」和「今天创建、今晚跑完」混在一起；
  - 每任务产出按**任务完成时间**（task.endTime）分窗口；
  - 候选池按「库内子域条数 × 距今多少天没扫过」统计，用于判断还能不能喂饱节点。

用法：
    python3 scripts/ops/yield_report.py                # 最近 6 小时
    python3 scripts/ops/yield_report.py --hours 12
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
var since = "__SINCE__";
function num(v){ if(v===null||v===undefined) return 0; if(typeof v==="number") return v; try{return Number(v.toString())}catch(e){return 0} }

// 1) 资产入库曲线：每 10 分钟一格，看的是「库在长多快」
var curve = {};
db.asset.find({time:{$gte:since}},{time:1}).forEach(function(r){
  var t=(r.time||""); if(t.length<16) return;
  var k=t.slice(11,15)+"0"; curve[k]=(curve[k]||0)+1;
});
var curveOut=[]; Object.keys(curve).sort().forEach(function(k){ curveOut.push([k,curve[k]]); });

// 2) 每任务产出：按完成时间窗口统计
var rows=db.task.find({status:3,endTime:{$gte:since}},{stats:1}).toArray();
var a=0,z=0;
rows.forEach(function(r){ var v=num(r.stats&&r.stats.asset); a+=v; if(!v)z++; });

// 3) 候选池：按库内子域条数分档 × 最近 N 天是否扫过
function pool(days){
  var d=new Date(Date.now()-days*86400000);
  var cut=d.getFullYear()+"-"+("0"+(d.getMonth()+1)).slice(-2)+"-"+("0"+d.getDate()).slice(-2)+" "+
          ("0"+d.getHours()).slice(-2)+":"+("0"+d.getMinutes()).slice(-2)+":"+("0"+d.getSeconds()).slice(-2);
  var recent={};
  db.task.find({creatTime:{$gte:cut}},{target:1}).forEach(function(t){ if(t.target) recent[t.target]=1; });
  var agg={};
  db.subdomain.aggregate([{$group:{_id:"$rootDomain",n:{$sum:1}}}]).forEach(function(x){ if(x._id) agg[x._id]=x.n; });
  var out={"6-19":0,"20-299":0,"300+":0};
  Object.keys(agg).forEach(function(r){
    if(recent[r]) return;
    var n=agg[r];
    var b = n>=6&&n<=19?"6-19":(n>=20&&n<=299?"20-299":(n>=300?"300+":null));
    if(b) out[b]+=1;
  });
  return out;
}
print("YIELD="+JSON.stringify({
  curve: curveOut,
  tasks: rows.length, assets: a, zero: z,
  pool7: pool(7), pool3: pool(3), pool1: pool(1)
}));
"""


def run(js: str, local: bool) -> dict:
    with tempfile.NamedTemporaryFile("w", suffix=".js", delete=False, encoding="utf-8") as fh:
        fh.write(js)
        tmp = fh.name
    try:
        # 远端跑法：stdin 直接透传给 ssh，由远端 mongosh 读；
        # 不要在远端命令里写 `< /tmp/xxx` —— 那个路径是**本机**的临时文件，远端不存在。
        cmd = MONGO if local else SSH + [" ".join(MONGO)]
        with open(tmp, "rb") as stdin:
            p = subprocess.run(cmd, stdin=stdin, capture_output=True, text=True, timeout=300)
    finally:
        os.unlink(tmp)
    for line in (p.stdout or "").splitlines():
        i = line.find("YIELD=")
        if i >= 0:
            return json.loads(line[i + len("YIELD="):])
    raise SystemExit("拿不到产出数据：\n" + (p.stdout or "")[-500:] + (p.stderr or "")[-300:])


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--hours", type=float, default=6.0, help="回看多少小时，默认 6")
    ap.add_argument("--local", action="store_true", help="在数据库所在机器上直接跑")
    args = ap.parse_args()

    since = (datetime.datetime.now() - datetime.timedelta(hours=args.hours)).strftime("%Y-%m-%d %H:%M:%S")
    d = run(JS.replace("__SINCE__", since), args.local)
    tasks, assets, zero = d["tasks"], d["assets"], d["zero"]

    print("窗口 %s → 现在（%.1f 小时）" % (since, args.hours))
    print("完成任务 %d · 资产 %d · 每任务 %.0f · 零产出 %d%%"
          % (tasks, assets, (assets / tasks if tasks else 0), int(round(zero * 100.0 / tasks)) if tasks else 0))
    print()
    print("资产入库（每 10 分钟）")
    for k, v in d["curve"]:
        bar = "#" * min(40, v // 5)
        print("  %s  %5d  %s" % (k, v, bar))
    print()
    print("候选池（未被最近 N 天扫过的根域数）")
    print("  %-8s %8s %8s %8s" % ("档位", "7 天", "3 天", "1 天"))
    for band in ("6-19", "20-299", "300+"):
        print("  %-8s %8d %8d %8d" % (band, d["pool7"][band], d["pool3"][band], d["pool1"][band]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
