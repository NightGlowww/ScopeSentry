#!/usr/bin/env python3
"""证书透明日志（crt.sh）回填：给已知根域补充子域，写进 subdomain 库。

为什么需要（2026-12-04）：高价值候选只剩 8 个，机器再快也没活干。
证书透明日志能给**已有根域**持续产出新子域，而且天然是这家公司的资产。

注意：扫描节点所在的 IP 被 crt.sh 限流（HTTP 429），所以这个脚本**要在服务端跑**
（服务端 IP 实测 200）。

只写能解析的主机（getent 验证），type 记 "A"、带 ip —— 与节点写入的口径一致；
解析不到的跳过，不往库里灌死记录。

用法：
    python3 scripts/ops/ct_backfill.py --root marriott.com --dry-run
    python3 scripts/ops/ct_backfill.py --root marriott.com --limit 200
    python3 scripts/ops/ct_backfill.py --roots-file /home/ubuntu/ss-ops/roots.txt --limit 50 --max-roots 5
"""
import argparse
import datetime
import json
import socket
import subprocess
import sys
import time
import urllib.parse
import urllib.request

MONGO = ["sudo", "-n", "docker", "exec", "-i", "scopesentry-mongodb", "mongosh", "-u", "admin",
         "-p", "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin", "ScopeSentry", "--quiet"]


def sh(cmd):
    return subprocess.run(cmd, shell=isinstance(cmd, str), capture_output=True, text=True)


def crt_hosts(root, timeout=120, attempts=3):
    # crt.sh 对并发和慢请求会直接返回 404（不是空结果），所以必须重试 + 退避。
    # 2026-12-04 实测：同一个 URL 手工 curl 200、脚本 404 —— 差别就在请求头与节奏。
    url = "https://crt.sh/?q=%25." + urllib.parse.quote(root) + "&output=json"
    data = []
    for i in range(attempts):
        req = urllib.request.Request(url, headers={
            "User-Agent": "Mozilla/5.0 (compatible; scopessentry-ct/1.0)",
            "Accept": "application/json",
        })
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                data = json.loads(resp.read().decode("utf-8", "replace") or "[]")
            break
        except Exception as e:
            print("  ct fetch attempt %d failed: %s" % (i + 1, e), file=sys.stderr)
            if i + 1 < attempts:
                time.sleep(2 * (i + 1))
    if not data:
        return []
    hosts = set()
    for row in data:
        for name in str(row.get("name_value") or "").split("\n"):
            name = name.strip().lower().lstrip("*.")
            if name.endswith("." + root) or name == root:
                hosts.add(name)
    return sorted(hosts)


def known_hosts(root, local):
    js = ("db.getSiblingDB('ScopeSentry').subdomain.find({rootDomain:'%s'},{host:1})"
          ".forEach(function(d){print('H|'+d.host)});" % root)
    cmd = MONGO + ["--eval", js]
    p = subprocess.run(cmd, capture_output=True, text=True, timeout=120)
    out = set()
    for line in (p.stdout or "").splitlines():
        s = line.strip()
        if s.startswith("H|"):
            out.add(s[2:].strip().lower())
    return out


def resolves(host):
    try:
        return socket.gethostbyname(host)
    except Exception:
        return None


def upsert(host, root, ip):
    now = datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    js = ("db.getSiblingDB('ScopeSentry').subdomain.updateOne("
          "{host:%s},{ $set:{host:%s, rootDomain:%s, type:'A', ip:%s, time:%s, tags:null}}," % (
              json.dumps(host), json.dumps(host), json.dumps(root), json.dumps(ip), json.dumps(now)) +
          "{upsert:true});")
    p = subprocess.run(MONGO + ["--eval", js], capture_output=True, text=True, timeout=120)
    return p.returncode == 0


def process(root, limit, local, dry_run):
    print("== %s" % root)
    hosts = crt_hosts(root)
    print("   CT 返回 %d 个主机名" % len(hosts))
    have = known_hosts(root, local)
    fresh = [h for h in hosts if h not in have][:limit]
    print("   库里已有 %d，待补 %d（本次上限 %d）" % (len(have), len(fresh), limit))
    added = 0
    for h in fresh:
        ip = resolves(h)
        if not ip:
            continue
        if dry_run:
            print("   [dry] %s -> %s" % (h, ip))
        else:
            if upsert(h, root, ip):
                added += 1
    print("   %s 新增 %d 条" % ("将" if dry_run else "已", added if not dry_run else len(fresh)))
    return added


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--root")
    ap.add_argument("--roots-file")
    ap.add_argument("--max-roots", type=int, default=3)
    ap.add_argument("--limit", type=int, default=200)
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--local", action="store_true")
    args = ap.parse_args()
    roots = []
    if args.root:
        roots = [args.root.strip().lower()]
    elif args.roots_file:
        with open(args.roots_file, encoding="utf-8", errors="replace") as fh:
            roots = [l.strip().lower() for l in fh if l.strip() and "." in l][: args.max_roots]
    if not roots:
        print("需要 --root 或 --roots-file")
        return 1
    total = 0
    for r in roots:
        total += process(r, args.limit, args.local, args.dry_run)
    print("合计%s新增 %d 条" % ("将" if args.dry_run else "已", total))
    return 0


if __name__ == "__main__":
    sys.exit(main())
