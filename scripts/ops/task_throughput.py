#!/usr/bin/env python3
"""任务吞吐与资产增速的稳定口径报告。

两个坑（2026-11-30 踩过，写在这里免得再犯）：
  1. `endTime` 混用过两种格式：`YYYY-MM-DD HH:MM:SS`（服务端 helper.GetNowTimeString）
     和 `2026-11-29T10:17:21.292Z`（某次运维脚本用了 toISOString）。按字符串比较的窗口
     会把带 T 的永远算进窗口（T=0x54 > 空格=0x20），指标会凭空翻好几倍。
  2. 不要在 mongosh 里写 `{endTime:{$regex:/.../,$gte:x}}` —— 正则和范围比较混在一个字段里
     结果不可信（实测把 5 个算成 45 个）。**所有过滤都在 Python 里做**，mongo 只负责取原始行。

用法（在生产机上跑）：
  python3 task_throughput.py                # 最近 60 分钟
  python3 task_throughput.py --minutes 180 --json
"""
import argparse, datetime, json, re, subprocess, sys

MONGO = ["docker", "exec", "scopesentry-mongodb", "mongosh", "-u", "admin", "-p",
         "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin", "ScopeSentry", "--quiet"]
REDIS = ["docker", "exec", "scopesentry-redis", "redis-cli", "-a", "ac6b0cf473fb8d23a0e13ff3", "--no-auth-warning"]
NODE_KEY = "NodeTask:node-jp-01"
SPACE = re.compile(r"^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$")
FMT = "%Y-%m-%d %H:%M:%S"


def mongo_rows(js):
    p = subprocess.run(MONGO + ["--eval", js], capture_output=True, text=True)
    out = ((p.stdout or "") + (p.stderr or "")).strip()
    line = next((l for l in out.splitlines() if l.strip().startswith("[")), None)
    if line is None:
        raise SystemExit("mongo 输出无法解析：" + out[:400])
    return json.loads(line)


def redis(*args):
    p = subprocess.run(REDIS + list(args), capture_output=True, text=True)
    return (p.stdout or "").strip()


def parse_space(value):
    if not value or not SPACE.match(value):
        return None
    try:
        return datetime.datetime.strptime(value, FMT)
    except ValueError:
        return None


def report(minutes):
    rows = mongo_rows("var c=db.getCollection('task');"
                      "print(JSON.stringify(c.find({},{name:1,status:1,creatTime:1,endTime:1}).toArray()));")
    counts = mongo_rows("print(JSON.stringify([{sub:db.subdomain.countDocuments({}),"
                        "url:db.UrlScan.countDocuments({}),asset:db.asset.countDocuments({})}]));")[0]
    cutoff = datetime.datetime.now() - datetime.timedelta(minutes=minutes)
    done = failed = created = 0
    for r in rows:
        et = parse_space(r.get("endTime"))
        ct = parse_space(r.get("creatTime"))
        if ct and ct >= cutoff:
            created += 1
        if not et or et < cutoff:
            continue
        if r.get("status") == 3:
            done += 1
        elif r.get("status") == 4:
            failed += 1
    status = {s: sum(1 for r in rows if r.get("status") == s) for s in (0, 1, 2, 3, 4)}
    run_now = status[1]
    iso_endtime = sum(1 for r in rows if isinstance(r.get("endTime"), str) and "T" in r["endTime"])
    return {
        "window_minutes": minutes,
        "created": created,
        "done": done,
        "failed": failed,
        "tasks_per_hour": round(done * 60.0 / minutes, 1),
        "minutes_per_task": round(minutes / done, 2) if done else None,
        # 单任务墙钟 = 窗口 x 并发 / 完成数：3 并发跑 60 分钟完成 5 个约 36 分钟/个，
        # 和「平均多久出一个」差一个并发倍数，混用会让人以为任务只要 12 分钟。
        "wall_minutes_per_task": round(minutes * max(run_now, 1) / done, 1) if done else None,
        "pend": status[0], "run": status[1], "paused": status[2],
        "fin_total": status[3], "fail_total": status[4],
        "queue": int(redis("LLEN", NODE_KEY) or 0),
        "running_set": int(redis("SCARD", "node:node-jp-01:runningTasks") or 0),
        "iso_endtime": iso_endtime,
        "sub": counts["sub"], "url": counts["url"], "asset": counts["asset"],
    }


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--minutes", type=int, default=60)
    ap.add_argument("--json", action="store_true")
    args = ap.parse_args()
    d = report(args.minutes)
    # 并发口径取节点运行中集合（真实在跑的数量），不要用 status=1 的条数：
    # resume 会把任务立刻标成运行中，而节点可能还在排队里没领走（2026-11-30 实测 run=6 / set=3）。
    conc = d["running_set"] or d["run"] or 1
    if d["done"]:
        d["wall_minutes_per_task"] = round(d["window_minutes"] * conc / d["done"], 1)

    if args.json:
        print(json.dumps(d, ensure_ascii=False, indent=2))
        return 0
    print("窗口 %d 分钟" % d["window_minutes"])
    print("  完成 %d · 失败 %d · 新建 %d（%.1f 个/小时；平均 %.2f 分钟出一个，单任务墙钟约 %.1f 分钟）"
          % (d["done"], d["failed"], d["created"], d["tasks_per_hour"], d["minutes_per_task"] or 0, d["wall_minutes_per_task"] or 0))
    print("  待开始 %d · 运行中 %d · 已暂停 %d · 累计完成 %d · 累计失败 %d"
          % (d["pend"], d["run"], d["paused"], d["fin_total"], d["fail_total"]))
    print("  节点队列 %d · 运行中集合 %d" % (d["queue"], d["running_set"]))
    print("  资产：sub %d · url %d · asset %d" % (d["sub"], d["url"], d["asset"]))
    if d["iso_endtime"]:
        print("  ⚠ 仍有 %d 条 endTime 是 ISO 格式（窗口口径会漏算它们）" % d["iso_endtime"])
    return 0


if __name__ == "__main__":
    sys.exit(main())