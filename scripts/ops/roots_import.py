#!/usr/bin/env python3
"""从 Tranco 榜单里挑出「我们还不认识的根域」，补充候选池。

背景（2026-12-04）：高价值候选只剩 8 个，证书透明回填实测新增 0 条 ——
瓶颈是**根域**不够，不是根域下的子域不够。所以要接新的根域来源。

Tranco 是公开的域名排名榜（1M 条），比 Alexa 稳定、可下载。

这个脚本只做一件事：把榜里**不在库里的根域**挑出来，写成一份清单给 feeder 用；
不直接写库、不建任务 —— 让人先看一眼量级和抽样再决定。

用法：
    python3 scripts/ops/roots_import.py --tranco /tmp/tranco.zip --top 20000
    python3 scripts/ops/roots_import.py --tranco /tmp/tranco.zip --top 20000 --out /home/ubuntu/ss-ops/roots_new.txt
"""
import argparse
import io
import json
import subprocess
import sys
import zipfile

MONGO = ["sudo", "-n", "docker", "exec", "-i", "scopesentry-mongodb", "mongosh", "-u", "admin",
         "-p", "a873b84b7830de8b6bc296ee", "--authenticationDatabase", "admin", "ScopeSentry", "--quiet"]

RESERVED = ("example.com", "example.net", "example.org")
INFRA = ("amazonaws.com", "cloudfront.net", "azurewebsites.net", "cloudapp.net", "herokuapp.com",
         "appspot.com", "sharepoint.com", "github.io", "netlify.app", "vercel.app", "pages.dev",
         "workers.dev", "fastly.net", "akamaihd.net", "googleusercontent.com")


def known_roots():
    js = ("const s=new Set();"
          "db.getSiblingDB('ScopeSentry').subdomain.distinct('rootDomain').forEach(function(r){if(r)s.add(String(r).toLowerCase())});"
          "db.getSiblingDB('ScopeSentry').task.distinct('target').forEach(function(t){if(t)s.add(String(t).toLowerCase())});"
          "s.forEach(function(r){print('K|'+r)});")
    p = subprocess.run(MONGO + ["--eval", js], capture_output=True, text=True, timeout=300)
    out = set()
    for line in (p.stdout or "").splitlines():
        s = line.strip()
        if s.startswith("K|"):
            out.add(s[2:].strip())
    return out


def read_tranco(path, top, offset=0):
    # offset：跳过榜单前 N 名。Tranco 靠前的是 google/microsoft 这类巨型站，
    # 扫它们既慢又没意义（2026-12-04 实测前 2 万名几乎全是这类），所以要能取长尾。
    rows = []
    seen = 0
    if path.endswith(".zip"):
        with zipfile.ZipFile(path) as zf:
            name = zf.namelist()[0]
            with zf.open(name) as fh:
                for line in io.TextIOWrapper(fh, encoding="utf-8", errors="replace"):
                    parts = line.strip().split(",")
                    if len(parts) < 2:
                        continue
                    seen += 1
                    if seen <= offset:
                        continue
                    rows.append(parts[1].strip().lower())
                    if len(rows) >= top:
                        break
    else:
        with open(path, encoding="utf-8", errors="replace") as fh:
            for line in fh:
                parts = line.strip().split(",")
                if len(parts) < 2:
                    continue
                seen += 1
                if seen <= offset:
                    continue
                rows.append(parts[1].strip().lower())
                if len(rows) >= top:
                    break
    return rows


def skip(d):
    if not d or "." not in d:
        return True
    if d in RESERVED:
        return True
    for base in INFRA:
        if d == base or d.endswith("." + base):
            return True
    tld = d.rsplit(".", 1)[-1]
    return tld in ("test", "example", "invalid", "localhost", "local")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--tranco", required=True)
    ap.add_argument("--top", type=int, default=20000)
    ap.add_argument("--offset", type=int, default=0, help="跳过榜单前 N 名（取长尾）")
    ap.add_argument("--out")
    args = ap.parse_args()

    known = known_roots()
    print("库里已知根域（含任务目标）：%d" % len(known))
    rows = read_tranco(args.tranco, args.top, args.offset)
    print("Tranco 取第 %d-%d 名，共 %d 条" % (args.offset + 1, args.offset + len(rows), len(rows)))
    fresh, skipped = [], 0
    for d in rows:
        if skip(d):
            skipped += 1
            continue
        if d in known:
            continue
        fresh.append(d)
    print("跳过（保留/基础设施/无点）：%d" % skipped)
    print("**新根域：%d**（前 %d 里我们全没扫过）" % (len(fresh), len(rows)))
    print("抽样：%s" % json.dumps(fresh[:8], ensure_ascii=False))
    if args.out:
        with open(args.out, "w", encoding="utf-8") as fh:
            fh.write("\n".join(fresh) + "\n")
        print("已写入 %s（%d 行）" % (args.out, len(fresh)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
