#!/usr/bin/env python3
"""线上门禁：把 verify_all 里「没凭据就 SKIP」的那几条真正跑一遍，跑完把临时 key 删掉。

背景（2026-11-30）：verify_all 有 6 条门禁需要线上凭据，本地跑永远是 SKIP ——
column_field / mcp_output / mcp_smoke / mcp_budget / mcp_paging / mcp_rowspan /
filter_matrix / write_ghost / mcp_scope_enforce。这些门禁守的恰好是「接口和界面/库对不对得上」，
一直 SKIP 等于没守：本轮第一次全跑，一次全绿（50 项输出契约 / 53 个读工具冒烟 / 15 项过滤矩阵 / 14 个幽灵 id 探针）。

做法：登录拿 token → 建两把临时 key（全量 + asset:read 受限，后者给 scope 越权门禁用）→
带 env 调 verify_all.sh → finally 删 key。凭据只从环境读，不落盘、不写日志。

用法：
  SS_BASE=http://host:8082 SS_USER=admin SS_PASS=*** python3 scripts/ci/verify_prod.py
  # 或者把凭据写进 ~/.ss-verify.json（0600），env 可全省：
  #   {"base": "http://host:8082", "user": "admin", "pass": "***"}
  # 已经有 key 时可以跳过铸 key：SS_MCP_KEY=... SS_MCP_KEY_LIMITED=... 
"""
import json, os, subprocess, sys, time, urllib.request, urllib.error

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


DEFAULT_CRED_FILE = "~/.ss-verify.json"


def load_creds():
    """凭据优先级：环境变量 > 凭据文件。

    加文件这条路是因为手工传 SS_PASS 既麻烦又容易进 shell 历史（2026-11-30）。
    文件格式：{"base": "http://host:8082", "user": "ScopeSentry", "pass": "..."}
    权限要求 0600 —— 里面是管理员口令，不能给同机其他用户读。
    """
    path = os.environ.get("SS_CRED_FILE") or DEFAULT_CRED_FILE
    path = os.path.expanduser(path)
    if os.path.exists(path):
        mode = os.stat(path).st_mode & 0o777
        if mode & 0o077:
            print("VERIFY_PROD=FAIL 凭据文件 %s 权限过宽（%o），请 chmod 600" % (path, mode))
            raise SystemExit(1)
        try:
            data = json.loads(open(path, encoding="utf-8").read())
        except Exception as exc:
            print("VERIFY_PROD=FAIL 凭据文件解析失败：%s" % exc)
            raise SystemExit(1)
        for env_key, file_key in (("SS_BASE", "base"), ("SS_USER", "user"), ("SS_PASS", "pass")):
            if not os.environ.get(env_key) and data.get(file_key):
                os.environ[env_key] = str(data[file_key])


def req(path, body=None, token=None, method="POST"):
    url = os.environ["SS_BASE"].rstrip("/") + path
    data = None if body is None else json.dumps(body).encode()
    r = urllib.request.Request(url, data=data, method=method)
    r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(r, timeout=60) as resp:
        return json.loads(resp.read().decode("utf-8", "replace") or "{}")


def mint_key(name, scope):
    tok = req("/api/user/login", {"username": os.environ["SS_USER"],
                                  "password": os.environ["SS_PASS"]})
    return (tok.get("data") or {}).get("access_token")


def main():
    load_creds()
    for k in ("SS_BASE", "SS_USER", "SS_PASS"):
        if not os.environ.get(k):
            print("VERIFY_PROD=SKIP 需要 SS_BASE / SS_USER / SS_PASS"
                  "（写进 %s 或设 SS_CRED_FILE）" % DEFAULT_CRED_FILE)
            return 0
    tok = mint_key("", None)
    if not tok:
        print("VERIFY_PROD=FAIL 登录失败")
        return 1

    ts = time.strftime("%Y%m%d%H%M%S")
    keys = []
    try:
        env = dict(os.environ)
        env["SS_TOKEN"] = tok
        for label, scope, env_key in (
            ("full", ["*"], "SS_MCP_KEY"),
            ("limited", ["asset:read"], "SS_MCP_KEY_LIMITED"),
        ):
            if os.environ.get(env_key):
                continue
            data = req("/api/mcp/keys", {"name": "ci-gate-%s-%s" % (label, ts),
                                         "scope": scope, "tools": ["*"]}, tok).get("data") or {}
            if not data.get("key"):
                print("VERIFY_PROD=FAIL 铸 key 失败（%s）" % label)
                return 1
            env[env_key] = data["key"]
            keys.append(data)

        r = subprocess.run(["bash", "scripts/ci/verify_all.sh"], cwd=ROOT, env=env,
                           capture_output=True, text=True)
        sys.stdout.write(r.stdout)
        if r.stderr.strip():
            sys.stderr.write(r.stderr[-2000:])
        ok = "VERIFY_ALL=PASS" in r.stdout
        print("VERIFY_PROD=%s（临时 key 已回收 %d 把）" % ("PASS" if ok else "FAIL", len(keys)))
        return 0 if ok else 1
    finally:
        for k in keys:
            try:
                req("/api/mcp/keys/" + str(k.get("id")), None, tok, "DELETE")
            except Exception:
                print("WARN 删除临时 key 失败：" + str(k.get("name")))


if __name__ == "__main__":
    sys.exit(main())