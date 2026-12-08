#!/usr/bin/env python3
"""历史项目与资产归属收敛脚本（SEC-329）。

背景：
  ScopeSentry 生产库存在历史数据断层：
  - 仅有 2 个有效项目（etoro-2026-11、artex-own-infra）与 1 个 CI 脏项目（ci-rt-proj-*）；
  - 存在孤儿 ProjectTargetData（id="000000000000000000000000"）；
  - 4,500+ 条任务绝大多数 bindProject 为空（包括 131 个 HuntDeck program 的 444 条任务，
    以及大量 map-* / giant-* 自动测绘任务）；
  - asset / subdomain / UrlScan / vulnerability / PageMonitoring 绝大多数文档缺少 project 归属，
    项目卡片的 AssetCount 失真。

本脚本按六步幂等收敛：
  Step A: (--apply 时) 写全量备份 project.json / ProjectTargetData.json / task_bind_backup.json
  Step B: 清理 CI 脏项目（ci-rt-proj-*）与孤儿 ProjectTargetData（id=000000000000000000000000）
  Step C: 保留已有合法项目（ID 与 root_domains 不动），绑定显式前缀任务（etoro-* / artex-*）
  Step D: 解析 huntdeck-<platform>-<slug>-YYYYMMDD-HHMMSS...（可选从 HuntDeck SQLite 补充），
          为每个有历史任务（或 --include-zero-asset-programs 开启时的全部 program）创建/合并
          Project 与 ProjectTargetData，并绑定全部 huntdeck-* 任务
  Step E: 构建全局 root_domain -> set(project_id) 索引；对剩余未绑定任务按 PSL 根域精确匹配，
          仅当所有命中根域唯一落入同一个 project_id 时才绑定（多项目歧义任务跳过并计入报告）
  Step F: 批量回填 asset / subdomain / UrlScan / vulnerability / PageMonitoring 的 project 字段
          （不覆盖已有有效项目归属，跳过多项目歧义根域），并重算每个项目的 live AssetCount

默认模式为 --dry-run（只读分析，不写备份也不修改库）。确认无误后再加 --apply 执行。

零外部 pip 依赖：仅使用 Python 标准库 + scripts/ops/roots.py，通过 stdin 向 mongosh 传脚本执行。
"""

import argparse
import dataclasses
import datetime
import io
import ipaddress
import json
import os
import re
import shlex
import sqlite3
import struct
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.parse
from typing import Any, Callable, Dict, Iterable, List, Optional, Set, Tuple

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

from roots import MULTI_SUFFIX, looks_like_suffix, registrable  # noqa: E402


GARBAGE_PROJECT_PREFIX = "ci-rt-proj-"
ORPHAN_TARGET_ID = "000000000000000000000000"

# 与 internal/repositories/project/project.go CountProjectAssets / ListProjectsByTag 一致：
# project.AssetCount 仅统计 live asset 集合文档数（排序与项目卡片展示口径对齐）
ASSET_COUNT_COLLECTIONS = ("asset",)

# Step F 需要按 rootDomain / host / url 回填 string project 字段的集合
RESTAMP_COLLECTIONS = (
    "asset",
    "subdomain",
    "UrlScan",
    "vulnerability",
    "PageMonitoring",
)

RESERVED_DROP_TLDS = frozenset(("invalid", "localhost", "local", "test"))

# Step C 显式前缀 -> 目标已有项目名（大小写不敏感匹配，优先精确匹配）
EXPLICIT_TASK_PREFIX_RULES: Tuple[Tuple[str, str], ...] = (
    ("etoro-", "etoro-2026-11"),
    ("artex-", "artex-own-infra"),
)

_HUNTDECK_TS_RE = re.compile(
    r"^huntdeck-([a-z0-9_]+)-(.+?)-(\d{8}-\d{6})(?:-[a-z0-9_]+)*$",
    re.IGNORECASE,
)
_HUNTDECK_DATE_RE = re.compile(
    r"^huntdeck-([a-z0-9_]+)-(.+?)-(\d{8})(?:-[a-z0-9_]+)*$",
    re.IGNORECASE,
)
_HUNTDECK_BARE_RE = re.compile(
    r"^huntdeck-([a-z0-9_]+)-([a-z0-9][a-z0-9_-]*)$",
    re.IGNORECASE,
)

_OBJ_COUNTER = 0


def generate_object_id() -> str:
    """生成 24 位小写十六进制 MongoDB ObjectId（纯标准库实现）。"""
    global _OBJ_COUNTER
    _OBJ_COUNTER = (_OBJ_COUNTER + 1) & 0xFFFFFF
    ts = struct.pack(">I", int(time.time()))
    rand = os.urandom(5)
    cnt = struct.pack(">I", _OBJ_COUNTER)[1:]
    return (ts + rand + cnt).hex()


def _load_dotenv() -> Dict[str, str]:
    """读取脚本同目录或仓库根目录的 .env（只读解析，不修改环境变量）。"""
    candidates: List[str] = []
    if os.environ.get("SS_ENV_FILE"):
        candidates.append(os.environ["SS_ENV_FILE"])
    candidates.append(os.path.join(_HERE, ".env"))
    candidates.append(os.path.abspath(os.path.join(_HERE, "..", "..", ".env")))
    out: Dict[str, str] = {}
    for path in candidates:
        if not path or not os.path.isfile(path):
            continue
        try:
            with open(path, "r", encoding="utf-8", errors="ignore") as fh:
                for raw in fh:
                    line = raw.strip()
                    if not line or line.startswith("#") or "=" not in line:
                        continue
                    k, v = line.split("=", 1)
                    k = k.strip()
                    v = v.strip()
                    if len(v) >= 2 and ((v[0] == v[-1] == '"') or (v[0] == v[-1] == "'")):
                        v = v[1:-1]
                    if k and k not in out:
                        out[k] = v
        except OSError:
            continue
    return out


def _get_config_value(keys: Iterable[str], default: str = "") -> str:
    """按环境变量 -> .env -> 默认值查找配置，绝不打印凭据。"""
    for k in keys:
        v = os.environ.get(k)
        if v:
            return v
    dotenv = _load_dotenv()
    for k in keys:
        v = dotenv.get(k)
        if v:
            return v
    return default


def is_ip_address(value: str) -> bool:
    try:
        ipaddress.ip_address(value)
        return True
    except ValueError:
        return False


def _strip_host_from_target(raw: str) -> str:
    s = (raw or "").strip()
    if not s or s.startswith("#"):
        return ""
    upper = s.upper()
    if upper.startswith(("CMP:", "ICP:", "APP:", "APP-ID:")):
        return ""
    if "://" in s:
        parsed = urllib.parse.urlsplit(s)
        host = parsed.hostname or ""
    else:
        # 去掉路径、查询和 fragment
        head = s.split("/", 1)[0].split("?", 1)[0].split("#", 1)[0].strip()
        if "@" in head:
            head = head.rsplit("@", 1)[-1]
        if head.startswith("[") and "]" in head:
            host = head[1:head.index("]")]
        else:
            # 处理 host:port（避免把纯 IPv6 当成 host:port）
            if head.count(":") == 1:
                maybe_host, maybe_port = head.rsplit(":", 1)
                if maybe_port.isdigit():
                    head = maybe_host
            host = head
    host = host.strip().strip(".").lower()
    if host.startswith("*."):
        host = host[2:].strip(".")
    return host


def extract_root_domain(raw: str) -> str:
    """从域名 / URL / 通配符目标提取可注册根域（基于 scripts/ops/roots.py）。

    纯 IPv4/IPv6 返回规范化 IP 字符串；无效目标、保留脏后缀（.invalid/.local/.test）
    与公共后缀本身返回空串。
    """
    s = (raw or "").strip()
    if not s or s.startswith("#"):
        return ""
    # CIDR 网段不当作域名归并
    if "/" in s and "://" not in s:
        try:
            ipaddress.ip_network(s, strict=False)
            return ""
        except ValueError:
            pass
    host = _strip_host_from_target(s)
    if not host or any(c.isspace() for c in host):
        return ""
    if is_ip_address(host):
        return str(ipaddress.ip_address(host))
    if "." not in host:
        return ""
    tld = host.rsplit(".", 1)[-1]
    if tld in RESERVED_DROP_TLDS:
        return ""
    if looks_like_suffix(host):
        return ""
    root = registrable(host)
    if not root or looks_like_suffix(root):
        return ""
    return root


def extract_root_domains_from_target(raw_target: str) -> List[str]:
    """从任务或项目 target 文本提取保序去重的根域列表。"""
    if not raw_target:
        return []
    out: List[str] = []
    seen: Set[str] = set()
    for line in str(raw_target).replace("\r\n", "\n").split("\n"):
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        for token in re.split(r"[\s,;]+", stripped):
            if not token or token.startswith("#"):
                continue
            rd = extract_root_domain(token)
            if rd and rd not in seen:
                seen.add(rd)
                out.append(rd)
    return out


def is_garbage_project(proj: Dict[str, Any]) -> bool:
    """识别 CI 测试污染项目（ci-rt-proj-*）。"""
    name = str(proj.get("name") or "").strip().lower()
    return name.startswith(GARBAGE_PROJECT_PREFIX)


def is_orphan_target_doc(doc: Dict[str, Any], garbage_project_ids: Set[str]) -> bool:
    """识别孤儿 ProjectTargetData（全零 ID 或指向已被清理的 CI 脏项目）。"""
    tid = str(doc.get("id") or "").strip()
    return tid == ORPHAN_TARGET_ID or tid in garbage_project_ids


def parse_huntdeck_task_name(name: str) -> Optional[Tuple[str, str]]:
    """解析 huntdeck-<platform>-<slug>-YYYYMMDD-HHMMSS... 返回 (platform, slug)。"""
    s = (name or "").strip()
    if not s.lower().startswith("huntdeck-"):
        return None
    for pat in (_HUNTDECK_TS_RE, _HUNTDECK_DATE_RE, _HUNTDECK_BARE_RE):
        m = pat.match(s)
        if m:
            platform = m.group(1).strip().lower()
            slug = m.group(2).strip().lower().strip("-")
            if platform and slug:
                return platform, slug
    return None


def _parse_domain_blob(raw: Any) -> List[str]:
    """兼容 HuntDeck SQLite 里 JSON 数组或换行/逗号分隔的域名/scope 字段。"""
    if raw is None:
        return []
    if isinstance(raw, (list, tuple)):
        items = raw
    else:
        text = str(raw).strip()
        if not text:
            return []
        if text.startswith("["):
            try:
                loaded = json.loads(text)
                if isinstance(loaded, list):
                    items = loaded
                else:
                    items = [text]
            except ValueError:
                items = [text]
        else:
            items = [text]
    out: List[str] = []
    seen: Set[str] = set()
    for item in items:
        if isinstance(item, dict):
            # 某些 schema 存 {"target": "a.com", "in_scope": true}
            if item.get("in_scope") is False:
                continue
            item = item.get("target") or item.get("domain") or item.get("value") or item.get("asset") or ""
        for rd in extract_root_domains_from_target(str(item)):
            if rd not in seen:
                seen.add(rd)
                out.append(rd)
    return out


def _pick_col(cols: Set[str], candidates: Tuple[str, ...]) -> Optional[str]:
    lower_map = {c.lower(): c for c in cols}
    for cand in candidates:
        if cand in lower_map:
            return lower_map[cand]
    return None


def load_huntdeck_programs_from_sqlite(db_path: str) -> Dict[Tuple[str, str], Dict[str, Any]]:
    """只读打开 HuntDeck SQLite，读取 programs 表（及可选 scopes/targets 表）以补充元数据。"""
    if not db_path or not os.path.exists(db_path):
        raise FileNotFoundError(f"HuntDeck SQLite DB not found: {db_path}")
    uri = f"file:{os.path.abspath(db_path)}?mode=ro"
    conn = sqlite3.connect(uri, uri=True)
    conn.row_factory = sqlite3.Row
    try:
        cur = conn.cursor()
        tables = {
            r[0]
            for r in cur.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
        }
        if "programs" not in tables:
            return {}
        col_rows = cur.execute("PRAGMA table_info(programs)").fetchall()
        cols = {r["name"] for r in col_rows}
        c_id = _pick_col(cols, ("id", "program_id"))
        c_platform = _pick_col(cols, ("platform", "source", "tag", "vendor"))
        c_slug = _pick_col(cols, ("slug", "handle", "program_slug", "key", "code"))
        c_name = _pick_col(cols, ("name", "title", "program_name"))
        c_domains = _pick_col(
            cols,
            ("root_domains", "domains", "in_scope", "scope", "targets", "assets"),
        )
        if not (c_platform and c_slug):
            return {}

        programs: Dict[Tuple[str, str], Dict[str, Any]] = {}
        by_id: Dict[str, Tuple[str, str]] = {}
        for row in cur.execute("SELECT * FROM programs").fetchall():
            platform = str(row[c_platform] or "").strip().lower()
            slug = str(row[c_slug] or "").strip().lower().strip("-")
            if not platform or not slug:
                continue
            canonical_name = str(row[c_name] or "").strip() if c_name else ""
            roots = _parse_domain_blob(row[c_domains]) if c_domains else []
            key = (platform, slug)
            programs[key] = {
                "platform": platform,
                "slug": slug,
                "name": canonical_name or slug,
                "tag": platform,
                "root_domains": roots,
            }
            if c_id and row[c_id] is not None:
                by_id[str(row[c_id])] = key

        # 优先支持 HuntDeck 生产 schema: programs + scope_targets + scope_entries
        if "scope_targets" in tables:
            st_cols = {r["name"] for r in cur.execute("PRAGMA table_info(scope_targets)").fetchall()}
            st_pid = _pick_col(st_cols, ("program_id", "pid"))
            st_seid = _pick_col(st_cols, ("scope_entry_id", "entry_id"))
            st_fields = [c for c in ("apex", "host", "value", "target", "domain") if c in {x.lower() for x in st_cols}]
            if st_pid and st_fields:
                col_map = {x.lower(): x for x in st_cols}
                select_cols = ", ".join(f"st.{col_map[f]}" for f in st_fields)
                sql = f"SELECT st.{st_pid} AS __pid, {select_cols} FROM scope_targets st"
                if "scope_entries" in tables and st_seid:
                    se_cols = {r["name"].lower() for r in cur.execute("PRAGMA table_info(scope_entries)").fetchall()}
                    se_id = "id" if "id" in se_cols else None
                    if se_id:
                        sql += f" JOIN scope_entries se ON st.{st_seid} = se.{se_id}"
                        where_parts = []
                        if "in_scope" in se_cols:
                            where_parts.append("se.in_scope = 1")
                        if "removed_at" in se_cols:
                            where_parts.append("se.removed_at IS NULL")
                        if where_parts:
                            sql += " WHERE " + " AND ".join(where_parts)
                for srow in cur.execute(sql).fetchall():
                    key = by_id.get(str(srow["__pid"]))
                    if not key or key not in programs:
                        continue
                    existing = set(programs[key]["root_domains"])
                    for f in st_fields:
                        val = srow[col_map[f]]
                        if not val:
                            continue
                        for rd in _parse_domain_blob(val):
                            if rd not in existing:
                                existing.add(rd)
                                programs[key]["root_domains"].append(rd)

        # 兼容其他独立 scopes / targets / program_scopes 子表
        for sub_tbl in ("scopes", "targets", "program_scopes", "assets"):
            if sub_tbl not in tables:
                continue
            scols = {r["name"] for r in cur.execute(f"PRAGMA table_info({sub_tbl})").fetchall()}
            sc_pid = _pick_col(scols, ("program_id", "pid"))
            sc_val = _pick_col(scols, ("target", "domain", "root_domain", "value", "asset", "host", "identifier"))
            sc_in = _pick_col(scols, ("in_scope", "is_in_scope", "eligible"))
            if not (sc_pid and sc_val):
                continue
            for srow in cur.execute(f"SELECT * FROM {sub_tbl}").fetchall():
                if sc_in and srow[sc_in] in (0, "0", False, "false", "False"):
                    continue
                key = by_id.get(str(srow[sc_pid]))
                if not key or key not in programs:
                    continue
                existing = set(programs[key]["root_domains"])
                for rd in _parse_domain_blob(srow[sc_val]):
                    if rd not in existing:
                        existing.add(rd)
                        programs[key]["root_domains"].append(rd)
        return programs
    finally:
        conn.close()


_CONTAINER_SQLITE_PROBE = r"""
import glob, json, os, sqlite3, sys

db_path = os.environ.get("HUNTDECK_DB") or sys.argv[1] if len(sys.argv) > 1 and sys.argv[1] else ""
if not db_path:
    for root in ("/data", "/app", "/var/lib/huntdeck", "/opt"):
        if not os.path.isdir(root):
            continue
        for pat in ("*.db", "*.sqlite", "*.sqlite3"):
            hits = glob.glob(os.path.join(root, "**", pat), recursive=True)
            if hits:
                db_path = hits[0]
                break
        if db_path:
            break
if not db_path or not os.path.exists(db_path):
    print("HUNTDECK_JSON=" + json.dumps({"error": "db_not_found", "programs": []}))
    sys.exit(0)

conn = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
conn.row_factory = sqlite3.Row
cur = conn.cursor()
tables = {r[0] for r in cur.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()}
out = []
if "programs" in tables:
    scope_by_pid = {}
    if "scope_targets" in tables and "scope_entries" in tables:
        sql = (
            "SELECT st.program_id, st.apex, st.host, st.value "
            "FROM scope_targets st JOIN scope_entries se ON st.scope_entry_id = se.id "
            "WHERE se.in_scope = 1 AND se.removed_at IS NULL"
        )
        try:
            for r in cur.execute(sql).fetchall():
                pid = str(r["program_id"])
                vals = [r["apex"], r["host"], r["value"]]
                scope_by_pid.setdefault(pid, []).extend([v for v in vals if v])
        except Exception:
            pass
    for r in cur.execute("SELECT * FROM programs").fetchall():
        d = {k: r[k] for k in r.keys()}
        if "id" in d and str(d["id"]) in scope_by_pid:
            d["root_domains"] = scope_by_pid[str(d["id"])]
        out.append(d)
print("HUNTDECK_JSON=" + json.dumps({"db_path": db_path, "programs": out}, default=str))
"""


def _copy_huntdeck_db_from_container(
    container: str,
    db_path: Optional[str] = None,
    ssh_host: Optional[str] = None,
    use_sudo: bool = False,
) -> Dict[Tuple[str, str], Dict[str, Any]]:
    """当容器内无 python3 时，通过 docker cp 复制 /data/huntdeck.db（含 -wal/-shm）到临时目录后只读解析。"""
    container_db = db_path or "/data/huntdeck.db"
    prefix = (["sudo", "-n"] if use_sudo else []) + ["docker"]
    with tempfile.TemporaryDirectory() as tmpdir:
        local_db = os.path.join(tmpdir, os.path.basename(container_db) or "huntdeck.db")
        if not ssh_host:
            cp_main = subprocess.run(
                prefix + ["cp", f"{container}:{container_db}", local_db],
                capture_output=True,
                text=True,
                timeout=60,
            )
            if cp_main.returncode != 0 or not os.path.exists(local_db):
                print(
                    f"[warn] HuntDeck docker cp failed ({container}:{container_db}): {(cp_main.stderr or cp_main.stdout).strip()[:200]}",
                    file=sys.stderr,
                )
                return {}
            for ext in ("-wal", "-shm"):
                subprocess.run(
                    prefix + ["cp", f"{container}:{container_db}{ext}", local_db + ext],
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
        else:
            # 远端通过 docker cp ... - 输出 tar 流，在本地临时目录解包，不在远端留临时文件
            for ext in ("", "-wal", "-shm"):
                src = f"{container}:{container_db}{ext}"
                remote_cmd = " ".join(shlex.quote(x) for x in (prefix + ["cp", src, "-"]))
                p = subprocess.run(
                    ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=25", ssh_host, remote_cmd],
                    capture_output=True,
                    timeout=60,
                )
                if p.returncode != 0 or not p.stdout:
                    if ext == "":
                        err = (p.stderr or b"").decode("utf-8", errors="replace").strip()[:200]
                        print(f"[warn] HuntDeck remote docker cp failed ({src}): {err}", file=sys.stderr)
                        return {}
                    continue
                try:
                    with tarfile.open(fileobj=io.BytesIO(p.stdout), mode="r|*") as tf:
                        for member in tf:
                            if member.isfile():
                                fh = tf.extractfile(member)
                                if fh is not None:
                                    with open(local_db + ext, "wb") as out_f:
                                        out_f.write(fh.read())
                                    break
                except (tarfile.TarError, OSError):
                    if ext == "":
                        return {}

        return load_huntdeck_programs_from_sqlite(local_db)


def load_huntdeck_programs_from_container(
    container: str,
    db_path: Optional[str] = None,
    ssh_host: Optional[str] = None,
    use_sudo: bool = False,
) -> Dict[Tuple[str, str], Dict[str, Any]]:
    """通过 docker exec 只读探测 HuntDeck 容器内的 programs 表；无 python3 时回退 docker cp。"""
    docker_cmd = (["sudo", "-n"] if use_sudo else []) + [
        "docker",
        "exec",
        "-i",
        container,
        "python3",
        "-",
        db_path or "",
    ]
    if ssh_host:
        remote_cmd = " ".join(shlex.quote(x) for x in docker_cmd)
        cmd = ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=25", ssh_host, remote_cmd]
    else:
        cmd = docker_cmd

    try:
        p = subprocess.run(cmd, input=_CONTAINER_SQLITE_PROBE, capture_output=True, text=True, timeout=60)
    except OSError:
        return _copy_huntdeck_db_from_container(container, db_path=db_path, ssh_host=ssh_host, use_sudo=use_sudo)

    if p.returncode != 0:
        return _copy_huntdeck_db_from_container(container, db_path=db_path, ssh_host=ssh_host, use_sudo=use_sudo)

    payload = None
    for line in (p.stdout or "").splitlines():
        if line.startswith("HUNTDECK_JSON="):
            payload = json.loads(line[len("HUNTDECK_JSON="):])
            break
    if not payload or payload.get("error"):
        print(
            f"[warn] HuntDeck DB not found inside container {container}: {payload}",
            file=sys.stderr,
        )
        return {}

    programs: Dict[Tuple[str, str], Dict[str, Any]] = {}
    for row in payload.get("programs") or []:
        lower_row = {str(k).lower(): v for k, v in row.items()}
        platform = str(
            lower_row.get("platform")
            or lower_row.get("source")
            or lower_row.get("tag")
            or lower_row.get("vendor")
            or ""
        ).strip().lower()
        slug = str(
            lower_row.get("slug")
            or lower_row.get("handle")
            or lower_row.get("program_slug")
            or lower_row.get("key")
            or lower_row.get("code")
            or ""
        ).strip().lower().strip("-")
        if not platform or not slug:
            continue
        cname = str(
            lower_row.get("name") or lower_row.get("title") or lower_row.get("program_name") or ""
        ).strip()
        blob = (
            lower_row.get("root_domains")
            or lower_row.get("domains")
            or lower_row.get("in_scope")
            or lower_row.get("scope")
            or lower_row.get("targets")
            or lower_row.get("assets")
        )
        programs[(platform, slug)] = {
            "platform": platform,
            "slug": slug,
            "name": cname or slug,
            "tag": platform,
            "root_domains": _parse_domain_blob(blob),
        }
    return programs


@dataclasses.dataclass
class ConsolidationPlan:
    garbage_project_ids: List[str]
    garbage_project_names: List[str]
    garbage_target_ids: List[str]
    preserved_projects: List[Dict[str, Any]]
    created_projects: List[Dict[str, Any]]
    updated_projects: List[Dict[str, Any]]
    targets_to_upsert: List[Dict[str, str]]
    task_bindings: List[Dict[str, str]]
    task_stats: Dict[str, int]
    ambiguous_task_samples: List[Dict[str, Any]]
    unambiguous_root_to_project: Dict[str, str]
    ambiguous_roots: List[str]
    valid_project_ids: List[str]
    all_projects_after: List[Dict[str, Any]]
    huntdeck_extra_stats: Dict[str, Any] = dataclasses.field(default_factory=dict)


def _doc_id(doc: Dict[str, Any]) -> str:
    raw = doc.get("_id") if doc.get("_id") is not None else doc.get("id")
    if isinstance(raw, dict) and "$oid" in raw:
        return str(raw["$oid"])
    return str(raw or "")


def _unique_project_name(
    preferred: str,
    platform: str,
    slug: str,
    used_names_lower: Set[str],
) -> str:
    candidates = [preferred.strip(), slug, f"{platform}-{slug}"]
    for cand in candidates:
        if cand and cand.lower() not in used_names_lower:
            used_names_lower.add(cand.lower())
            return cand
    idx = 2
    while True:
        cand = f"{platform}-{slug}-{idx}"
        if cand.lower() not in used_names_lower:
            used_names_lower.add(cand.lower())
            return cand
        idx += 1


def _find_explicit_project(prefix: str, target_name: str, valid_projects: List[Dict[str, Any]]) -> Optional[str]:
    target_lower = target_name.lower()
    for p in valid_projects:
        if str(p.get("name") or "").strip().lower() == target_lower:
            return _doc_id(p)
    for p in valid_projects:
        if str(p.get("name") or "").strip().lower().startswith(prefix.lower()):
            return _doc_id(p)
    return None


def _lookup_huntdeck_program(
    platform: str,
    slug: str,
    huntdeck_programs: Dict[Tuple[str, str], Dict[str, Any]],
) -> Tuple[Optional[Tuple[str, str]], Dict[str, Any]]:
    """按 (platform, slug) 精确匹配；若任务 slug 在约 32 字符处被截断，则在同 platform 下做唯一前缀匹配。"""
    exact = huntdeck_programs.get((platform, slug))
    if exact is not None:
        return (platform, slug), exact
    if len(slug) >= 24:
        matches = [
            (k, meta)
            for k, meta in huntdeck_programs.items()
            if k[0] == platform and k[1].startswith(slug)
        ]
        if len(matches) == 1:
            return matches[0]
    return None, {}


def _match_existing_huntdeck_project(
    platform: str,
    slug: str,
    canonical_name: str,
    valid_projects: List[Dict[str, Any]],
    canonical_slug: Optional[str] = None,
) -> Optional[Dict[str, Any]]:
    slugs = [s for s in (slug, canonical_slug) if s]
    names_l = {s.lower() for s in ([canonical_name] + slugs + [f"{platform}-{s}" for s in slugs]) if s}
    # 1) 同 tag 且同 name（幂等重跑时最精确命中）
    for p in valid_projects:
        ptag = str(p.get("tag") or "").strip().lower()
        pname = str(p.get("name") or "").strip().lower()
        if ptag == platform and pname in names_l:
            return p
    # 2) tag 为空但 name 精确等于 slug 或 <platform>-<slug>
    bare_l = {s.lower() for s in (slugs + [f"{platform}-{s}" for s in slugs])}
    for p in valid_projects:
        ptag = str(p.get("tag") or "").strip().lower()
        pname = str(p.get("name") or "").strip().lower()
        if not ptag and pname in bare_l:
            return p
    return None


def _merge_ordered_unique(base: Iterable[str], extra: Iterable[str]) -> List[str]:
    out: List[str] = []
    seen: Set[str] = set()
    for seq in (base, extra):
        for item in seq:
            v = (item or "").strip()
            if not v or v in seen:
                continue
            seen.add(v)
            out.append(v)
    return out


def _build_new_project_doc(
    pid: str,
    proj_name: str,
    platform: str,
    root_domains: List[str],
) -> Dict[str, Any]:
    return {
        "id": pid,
        "name": proj_name,
        "tag": platform,
        "logo": "",
        "target": "",
        "scheduledTasks": False,
        "hour": 24,
        "allNode": True,
        "node": [],
        "duplicates": "",
        "ignore": "",
        "template": "",
        "tp": "project",
        "root_domains": root_domains,
        "AssetCount": 0,
    }


def _index_project_roots(
    valid_projects: List[Dict[str, Any]],
) -> Tuple[Dict[str, Set[str]], Set[str], Dict[str, str], List[str]]:
    root_to_projects: Dict[str, Set[str]] = {}
    valid_pid_set: Set[str] = set()
    for p in valid_projects:
        pid = p["id"]
        valid_pid_set.add(pid)
        for raw_rd in p.get("root_domains") or []:
            rd = extract_root_domain(str(raw_rd))
            if rd:
                root_to_projects.setdefault(rd, set()).add(pid)
    unambiguous_root_to_project: Dict[str, str] = {}
    ambiguous_roots: List[str] = []
    for rd, pids in sorted(root_to_projects.items()):
        if len(pids) == 1:
            unambiguous_root_to_project[rd] = next(iter(pids))
        elif len(pids) > 1:
            ambiguous_roots.append(rd)
    return root_to_projects, valid_pid_set, unambiguous_root_to_project, ambiguous_roots


def _task_root_category(tname_l: str) -> str:
    if tname_l.startswith("map-"):
        return "bound_map"
    if tname_l.startswith("giant-"):
        return "bound_giant"
    return "bound_other"


def build_consolidation_plan(
    projects: List[Dict[str, Any]],
    target_docs: List[Dict[str, Any]],
    tasks: List[Dict[str, Any]],
    huntdeck_programs: Optional[Dict[Tuple[str, str], Dict[str, Any]]] = None,
    include_zero_asset_programs: bool = False,
    include_matched_huntdeck_programs: bool = False,
    id_generator: Callable[[], str] = generate_object_id,
) -> ConsolidationPlan:
    """根据当前库快照纯函数生成完整的项目收敛计划（可离线单测）。"""
    huntdeck_programs = huntdeck_programs or {}

    # Step B: 垃圾识别
    garbage_projects = [p for p in projects if is_garbage_project(p)]
    garbage_project_ids = [_doc_id(p) for p in garbage_projects]
    garbage_pid_set = set(garbage_project_ids)
    garbage_project_names = [str(p.get("name") or "") for p in garbage_projects]

    garbage_target_ids = sorted(
        {
            str(d.get("id") or "")
            for d in target_docs
            if is_orphan_target_doc(d, garbage_pid_set)
        }
        | ({ORPHAN_TARGET_ID} if any(str(d.get("id") or "") == ORPHAN_TARGET_ID for d in target_docs) else set())
    )

    # Step C: 保留有效项目
    valid_projects: List[Dict[str, Any]] = []
    target_by_pid: Dict[str, str] = {}
    for d in target_docs:
        did = str(d.get("id") or "").strip()
        if did and did != ORPHAN_TARGET_ID and did not in garbage_pid_set:
            target_by_pid[did] = str(d.get("target") or "")

    used_names_lower: Set[str] = set()
    for p in projects:
        if _doc_id(p) in garbage_pid_set:
            continue
        p_copy = dict(p)
        p_copy["id"] = _doc_id(p)
        p_copy["root_domains"] = list(p.get("root_domains") or [])
        if not p_copy["root_domains"] and target_by_pid.get(p_copy["id"]):
            p_copy["root_domains"] = extract_root_domains_from_target(target_by_pid[p_copy["id"]])
        valid_projects.append(p_copy)
        if p_copy.get("name"):
            used_names_lower.add(str(p_copy["name"]).strip().lower())

    preserved_projects = [dict(p) for p in valid_projects]

    # Step D: 解析 huntdeck-* 任务与程序合并
    hd_groups: Dict[Tuple[str, str], List[Dict[str, Any]]] = {}
    hd_roots_by_prog: Dict[Tuple[str, str], List[str]] = {}
    for t in tasks:
        parsed = parse_huntdeck_task_name(str(t.get("name") or ""))
        if not parsed:
            continue
        hd_groups.setdefault(parsed, []).append(t)
        rds = extract_root_domains_from_target(str(t.get("target") or ""))
        hd_roots_by_prog[parsed] = _merge_ordered_unique(hd_roots_by_prog.get(parsed, []), rds)

    all_prog_keys: List[Tuple[str, str]] = sorted(hd_groups.keys())
    if include_zero_asset_programs:
        for k in sorted(huntdeck_programs.keys()):
            if k not in hd_groups:
                all_prog_keys.append(k)

    created_projects: List[Dict[str, Any]] = []
    updated_projects: List[Dict[str, Any]] = []
    targets_to_upsert: List[Dict[str, str]] = []
    prog_to_pid: Dict[Tuple[str, str], str] = {}
    matched_db_keys: Set[Tuple[str, str]] = set()

    for key in all_prog_keys:
        platform, slug = key
        db_key, meta = _lookup_huntdeck_program(platform, slug, huntdeck_programs)
        if db_key is not None:
            matched_db_keys.add(db_key)
        canonical_slug = str(meta.get("slug") or slug).strip().lower() or slug
        canonical_name = str(meta.get("name") or canonical_slug).strip() or canonical_slug
        merged_roots = sorted(
            set(_merge_ordered_unique(hd_roots_by_prog.get(key, []), meta.get("root_domains") or []))
        )

        existing = _match_existing_huntdeck_project(
            platform, slug, canonical_name, valid_projects, canonical_slug=canonical_slug
        )
        if existing is not None:
            pid = existing["id"]
            prog_to_pid[key] = pid
            old_roots = list(existing.get("root_domains") or [])
            combined_roots = _merge_ordered_unique(old_roots, merged_roots)
            need_update = (
                combined_roots != old_roots
                or str(existing.get("tag") or "").strip().lower() != platform
            )
            if need_update:
                existing["root_domains"] = combined_roots
                existing["tag"] = platform
                updated_projects.append({
                    "id": pid,
                    "name": existing.get("name"),
                    "tag": platform,
                    "root_domains": combined_roots,
                })
            target_text = "\n".join(combined_roots)
            if target_text and target_by_pid.get(pid, "") != target_text:
                # 仅在已有目标缺失或有新增根域时补齐 ProjectTargetData
                existing_targets = extract_root_domains_from_target(target_by_pid.get(pid, ""))
                merged_target_lines = _merge_ordered_unique(
                    [l.strip() for l in target_by_pid.get(pid, "").splitlines() if l.strip()],
                    combined_roots,
                )
                if not target_by_pid.get(pid) or set(combined_roots) - set(existing_targets):
                    targets_to_upsert.append({"id": pid, "target": "\n".join(merged_target_lines)})
        else:
            pid = id_generator()
            proj_name = _unique_project_name(canonical_name, platform, slug, used_names_lower)
            new_proj = _build_new_project_doc(pid, proj_name, platform, merged_roots)
            valid_projects.append(new_proj)
            created_projects.append(new_proj)
            prog_to_pid[key] = pid
            if merged_roots:
                targets_to_upsert.append({"id": pid, "target": "\n".join(merged_roots)})

    # 构建 root_domain -> set(project_id) 索引（覆盖全部有效项目）
    root_to_projects, valid_pid_set, unambiguous_root_to_project, ambiguous_roots = _index_project_roots(valid_projects)

    # 显式前缀映射解析
    explicit_targets: List[Tuple[str, str]] = []
    for prefix, pname in EXPLICIT_TASK_PREFIX_RULES:
        pid = _find_explicit_project(prefix, pname, valid_projects)
        if pid:
            explicit_targets.append((prefix.lower(), pid))

    # Step C / D / E: 任务绑定
    task_binding_map: Dict[str, str] = {}
    ambiguous_task_samples: List[Dict[str, Any]] = []
    task_stats: Dict[str, int] = {
        "total": len(tasks),
        "already_bound": 0,
        "bound_explicit": 0,
        "bound_huntdeck": 0,
        "bound_map": 0,
        "bound_giant": 0,
        "bound_other": 0,
        "cleared_garbage": 0,
        "ambiguous_skipped": 0,
        "unmatched": 0,
    }

    unmatched_tasks_detail: List[Tuple[str, str, str, List[str], str]] = []

    for t in tasks:
        tid = _doc_id(t)
        tname = str(t.get("name") or "")
        tname_l = tname.strip().lower()
        cur_bind = str(t.get("bindProject") or "").strip()

        # 已有合法 bindProject 且未指向垃圾项目 -> 保持不动（幂等）
        if cur_bind and cur_bind in valid_pid_set:
            task_stats["already_bound"] += 1
            continue

        new_pid: Optional[str] = None
        category: Optional[str] = None

        # Step C: 显式前缀（etoro-* / artex-*）
        for prefix_l, pid in explicit_targets:
            if tname_l.startswith(prefix_l):
                new_pid = pid
                category = "bound_explicit"
                break

        # Step D: huntdeck-* 任务
        if new_pid is None:
            parsed = parse_huntdeck_task_name(tname)
            if parsed and parsed in prog_to_pid:
                new_pid = prog_to_pid[parsed]
                category = "bound_huntdeck"

        # Step E: PSL 根域无歧义匹配
        if new_pid is None:
            task_roots = extract_root_domains_from_target(str(t.get("target") or ""))
            matched_pids: Set[str] = set()
            matched_roots: List[str] = []
            for rd in task_roots:
                if rd in root_to_projects:
                    matched_pids |= root_to_projects[rd]
                    matched_roots.append(rd)
            if len(matched_pids) == 1:
                new_pid = next(iter(matched_pids))
                category = _task_root_category(tname_l)
            elif len(matched_pids) > 1:
                task_stats["ambiguous_skipped"] += 1
                if len(ambiguous_task_samples) < 20:
                    ambiguous_task_samples.append({
                        "task_id": tid,
                        "name": tname,
                        "roots": matched_roots,
                        "candidate_projects": sorted(matched_pids),
                    })
                if cur_bind in garbage_pid_set:
                    task_binding_map[tid] = ""
                    task_stats["cleared_garbage"] += 1
                continue
            else:
                task_stats["unmatched"] += 1
                unmatched_tasks_detail.append((tid, tname, tname_l, task_roots, cur_bind))
                if cur_bind in garbage_pid_set:
                    task_binding_map[tid] = ""
                    task_stats["cleared_garbage"] += 1
                continue

        if new_pid and category:
            task_binding_map[tid] = new_pid
            task_stats[category] += 1

    # 统计未匹配任务（map-auto / giant / other）能命中多少尚未建项目的 HuntDeck DB program
    huntdeck_extra_stats: Dict[str, Any] = {
        "total_programs": len(huntdeck_programs),
        "matched_unmatched_tasks": 0,
        "matched_map_tasks": 0,
        "matched_giant_tasks": 0,
        "matched_other_tasks": 0,
        "distinct_extra_programs": 0,
        "promoted_projects": 0,
        "skipped_dedup": 0,
        "sample_programs": [],
    }
    if huntdeck_programs and unmatched_tasks_detail:
        extra_root_to_progs: Dict[str, Set[Tuple[str, str]]] = {}
        for db_key, meta in huntdeck_programs.items():
            if db_key in matched_db_keys or db_key in prog_to_pid:
                continue
            for rd in meta.get("root_domains") or []:
                norm_rd = extract_root_domain(str(rd))
                if norm_rd:
                    extra_root_to_progs.setdefault(norm_rd, set()).add(db_key)
        extra_progs_hit: Set[Tuple[str, str]] = set()
        for _tid, _tname, tname_l, task_roots, _cur_bind in unmatched_tasks_detail:
            hits: Set[Tuple[str, str]] = set()
            for rd in task_roots:
                if rd in extra_root_to_progs:
                    hits |= extra_root_to_progs[rd]
            if len(hits) == 1:
                prog_key = next(iter(hits))
                extra_progs_hit.add(prog_key)
                huntdeck_extra_stats["matched_unmatched_tasks"] += 1
                if tname_l.startswith("map-"):
                    huntdeck_extra_stats["matched_map_tasks"] += 1
                elif tname_l.startswith("giant-"):
                    huntdeck_extra_stats["matched_giant_tasks"] += 1
                else:
                    huntdeck_extra_stats["matched_other_tasks"] += 1
        huntdeck_extra_stats["distinct_extra_programs"] = len(extra_progs_hit)
        huntdeck_extra_stats["sample_programs"] = [
            f"{k[0]}/{k[1]}" for k in sorted(extra_progs_hit)[:5]
        ]

        # --include-matched-huntdeck-programs: 只为被历史任务命中的额外 HuntDeck DB program 建项目，并带去重护栏
        if include_matched_huntdeck_programs and not include_zero_asset_programs and extra_progs_hit:
            added_any = False
            for prog_key in sorted(extra_progs_hit):
                platform, handle = prog_key
                meta = huntdeck_programs.get(prog_key) or {}
                canonical_name = str(meta.get("name") or handle).strip() or handle
                prog_roots = sorted(
                    {
                        rd
                        for rd in (extract_root_domain(str(r)) for r in (meta.get("root_domains") or []))
                        if rd
                    }
                )
                if not prog_roots:
                    continue
                # 去重护栏：已有/已创建项目同名（大小写不敏感）或已拥有任一该 program 根域，则跳过以避免制造重复或歧义
                name_taken = (
                    canonical_name.lower() in used_names_lower
                    or handle.lower() in used_names_lower
                )
                root_taken = any(rd in root_to_projects for rd in prog_roots)
                if name_taken or root_taken:
                    huntdeck_extra_stats["skipped_dedup"] += 1
                    continue

                pid = id_generator()
                proj_name = _unique_project_name(canonical_name, platform, handle, used_names_lower)
                new_proj = _build_new_project_doc(pid, proj_name, platform, prog_roots)
                valid_projects.append(new_proj)
                created_projects.append(new_proj)
                prog_to_pid[prog_key] = pid
                targets_to_upsert.append({"id": pid, "target": "\n".join(prog_roots)})
                for rd in prog_roots:
                    root_to_projects.setdefault(rd, set()).add(pid)
                huntdeck_extra_stats["promoted_projects"] += 1
                added_any = True

            if added_any:
                root_to_projects, valid_pid_set, unambiguous_root_to_project, ambiguous_roots = _index_project_roots(
                    valid_projects
                )
                for tid, tname, tname_l, task_roots, cur_bind in unmatched_tasks_detail:
                    matched_pids = set()
                    matched_roots = []
                    for rd in task_roots:
                        if rd in root_to_projects:
                            matched_pids |= root_to_projects[rd]
                            matched_roots.append(rd)
                    if len(matched_pids) == 1:
                        new_pid = next(iter(matched_pids))
                        task_binding_map[tid] = new_pid
                        task_stats["unmatched"] -= 1
                        if cur_bind in garbage_pid_set:
                            task_stats["cleared_garbage"] -= 1
                        task_stats[_task_root_category(tname_l)] += 1
                    elif len(matched_pids) > 1:
                        task_stats["unmatched"] -= 1
                        task_stats["ambiguous_skipped"] += 1
                        if len(ambiguous_task_samples) < 20:
                            ambiguous_task_samples.append({
                                "task_id": tid,
                                "name": tname,
                                "roots": matched_roots,
                                "candidate_projects": sorted(matched_pids),
                            })

    task_bindings = [{"id": tid, "bindProject": pid} for tid, pid in task_binding_map.items()]

    return ConsolidationPlan(
        garbage_project_ids=garbage_project_ids,
        garbage_project_names=garbage_project_names,
        garbage_target_ids=garbage_target_ids,
        preserved_projects=preserved_projects,
        created_projects=created_projects,
        updated_projects=updated_projects,
        targets_to_upsert=targets_to_upsert,
        task_bindings=task_bindings,
        task_stats=task_stats,
        ambiguous_task_samples=ambiguous_task_samples,
        unambiguous_root_to_project=unambiguous_root_to_project,
        ambiguous_roots=ambiguous_roots,
        valid_project_ids=sorted(valid_pid_set),
        all_projects_after=valid_projects,
        huntdeck_extra_stats=huntdeck_extra_stats,
    )


class MongoshRunner:
    """无第三方依赖的 mongosh 执行器：通过 stdin 传脚本，零密码落盘/回显。"""

    def __init__(
        self,
        db_name: str = "ScopeSentry",
        container: str = "scopesentry-mongodb",
        ssh_host: Optional[str] = None,
        use_sudo: bool = False,
        mongo_uri: Optional[str] = None,
        mongo_user: Optional[str] = None,
        mongo_pass: Optional[str] = None,
    ) -> None:
        self.db_name = db_name
        self.container = container
        self.ssh_host = ssh_host
        self.use_sudo = use_sudo
        self.mongo_uri = mongo_uri
        self.mongo_user = mongo_user or "admin"
        self.mongo_pass = mongo_pass or ""

    def run_json(self, js_body: str, timeout: int = 300) -> Dict[str, Any]:
        auth_js = (
            'const __u = process.env.SS_MU || process.env.MONGO_INITDB_ROOT_USERNAME || "admin";\n'
            'const __p = process.env.SS_MP || process.env.MONGO_INITDB_ROOT_PASSWORD || "";\n'
            'if (__p && !db.getSiblingDB("admin").auth(__u, __p)) {\n'
            '  throw new Error("mongodb authentication failed");\n'
            '}\n'
        )
        script = (auth_js if not self.mongo_uri else "") + js_body + "\n"

        if self.mongo_uri and not self.ssh_host:
            # 本机直接用 mongosh 连 URI（不把 URI 写进错误/日志），--file /dev/stdin 抑制交互提示符
            cmd = ["mongosh", self.mongo_uri, "--quiet", "--file", "/dev/stdin"]
            p = subprocess.run(cmd, input=script, capture_output=True, text=True, timeout=timeout)
        elif not self.ssh_host:
            prefix = ["sudo", "-n"] if self.use_sudo else []
            cmd = prefix + ["docker", "exec", "-i", "-e", f"SS_MU={self.mongo_user}"]
            if self.mongo_pass:
                cmd += ["-e", f"SS_MP={self.mongo_pass}"]
            cmd += [self.container, "mongosh", self.db_name, "--quiet", "--file", "/dev/stdin"]
            p = subprocess.run(cmd, input=script, capture_output=True, text=True, timeout=timeout)
        else:
            prefix = "sudo -n " if self.use_sudo else ""
            if self.mongo_pass:
                remote = (
                    f"IFS= read -r SS_MP; export SS_MP; export SS_MU={shlex.quote(self.mongo_user)}; "
                    f"exec {prefix}docker exec -i -e SS_MU -e SS_MP {shlex.quote(self.container)} "
                    f"mongosh {shlex.quote(self.db_name)} --quiet --file /dev/stdin"
                )
                stdin_data = self.mongo_pass + "\n" + script
            else:
                remote = (
                    f"{prefix}docker exec -i {shlex.quote(self.container)} "
                    f"mongosh {shlex.quote(self.db_name)} --quiet --file /dev/stdin"
                )
                stdin_data = script
            cmd = ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=25", self.ssh_host, "sh -c " + shlex.quote(remote)]
            p = subprocess.run(cmd, input=stdin_data, capture_output=True, text=True, timeout=timeout)

        if p.returncode != 0:
            err_tail = (p.stderr or p.stdout or "").strip()[-400:]
            raise RuntimeError(f"mongosh exited with {p.returncode}: {err_tail}")

        marker = "__CONSOLIDATE_JSON__="
        for line in (p.stdout or "").splitlines():
            idx = line.find(marker)
            if idx != -1:
                return json.loads(line[idx + len(marker):])

        out_tail = (p.stdout or "").strip()[-400:]
        raise RuntimeError(f"mongosh did not emit __CONSOLIDATE_JSON__: {out_tail}")


def fetch_db_snapshot(runner: MongoshRunner) -> Tuple[List[Dict[str, Any]], List[Dict[str, Any]], List[Dict[str, Any]]]:
    """一次拉取 project、ProjectTargetData、task 精简快照（用于备份和规划）。"""
    js = r"""
const projects = db.project.find({}).toArray().map(d => {
  const out = Object.assign({}, d);
  out._id = d._id.toString();
  return out;
});
const targets = db.ProjectTargetData.find({}).toArray().map(d => {
  const out = Object.assign({}, d);
  if (out._id && typeof out._id === "object") out._id = out._id.toString();
  return out;
});
const tasks = db.task.find(
  {},
  { _id: 1, id: 1, name: 1, bindProject: 1, project: 1, target: 1, creatTime: 1, status: 1 }
).toArray().map(d => {
  const out = Object.assign({}, d);
  out._id = d._id.toString();
  return out;
});
print("__CONSOLIDATE_JSON__=" + JSON.stringify({ projects, targets, tasks }));
"""
    data = runner.run_json(js, timeout=300)
    return data.get("projects") or [], data.get("targets") or [], data.get("tasks") or []


def write_backups(
    backup_dir: str,
    projects: List[Dict[str, Any]],
    target_docs: List[Dict[str, Any]],
    tasks: List[Dict[str, Any]],
) -> List[str]:
    """Step A: 变更前落盘三份 JSON 备份。"""
    os.makedirs(backup_dir, exist_ok=True)
    files = [
        ("project.json", projects),
        ("ProjectTargetData.json", target_docs),
        ("task_bind_backup.json", tasks),
    ]
    written: List[str] = []
    for fname, payload in files:
        fpath = os.path.join(backup_dir, fname)
        with open(fpath, "w", encoding="utf-8") as fh:
            json.dump(payload, fh, ensure_ascii=False, indent=2)
        written.append(fpath)
    return written


def _build_step_f_js(plan: ConsolidationPlan, apply: bool) -> str:
    """生成 Step F 在 mongosh 内部执行的资产关联统计 / 批量回填 JS。"""
    multi_suffix_sorted = sorted(MULTI_SUFFIX)
    cfg = {
        "apply": bool(apply),
        "collections": list(RESTAMP_COLLECTIONS),
        "assetCountCollections": list(ASSET_COUNT_COLLECTIONS),
        "unambiguousRootToProject": plan.unambiguous_root_to_project,
        "ambiguousRoots": plan.ambiguous_roots,
        "validProjectIds": plan.valid_project_ids,
        "garbageProjectIds": plan.garbage_project_ids,
        "multiSuffix": multi_suffix_sorted,
        "reservedDropTlds": sorted(RESERVED_DROP_TLDS),
    }
    return f"""
(() => {{
const CFG = {json.dumps(cfg)};
const MULTI_SUFFIX = new Set(CFG.multiSuffix);
const DROP_TLDS = new Set(CFG.reservedDropTlds);
const VALID_PIDS = new Set(CFG.validProjectIds);
const GARBAGE_PIDS = new Set(CFG.garbageProjectIds);
const AMBIG_ROOTS = new Set(CFG.ambiguousRoots);
const ROOT_TO_PID = CFG.unambiguousRootToProject;
const SUFFIX_LEAD = new Set(["com","net","org","co","gov","edu","ac","or","ne","go","mil","nic"]);

const looksLikeSuffix = (host) => {{
  const parts = String(host || "").trim().replace(/^\\.+|\\.+$/g, "").toLowerCase().split(".");
  return parts.length === 2 && SUFFIX_LEAD.has(parts[0]);
}};

const registrable = (host) => {{
  const h = String(host || "").trim().replace(/^\\.+|\\.+$/g, "").toLowerCase();
  if (!h) return "";
  const parts = h.split(".");
  if (parts.length <= 2) return h;
  if (MULTI_SUFFIX.has(parts.slice(-2).join("."))) {{
    return parts.slice(-3).join(".");
  }}
  return parts.slice(-2).join(".");
}};

const extractRootDomain = (raw) => {{
  let s = String(raw || "").trim();
  if (!s || s.startsWith("#")) return "";
  const up = s.toUpperCase();
  if (up.startsWith("CMP:") || up.startsWith("ICP:") || up.startsWith("APP:") || up.startsWith("APP-ID:")) return "";
  const schemeIdx = s.indexOf("://");
  if (schemeIdx > 0 && /^[a-zA-Z][a-zA-Z0-9+.-]*$/.test(s.slice(0, schemeIdx))) {{
    s = s.slice(schemeIdx + 3);
  }}
  s = s.split("/")[0].split("?")[0].split("#")[0].trim();
  if (s.includes("@")) s = s.slice(s.lastIndexOf("@") + 1);
  if (s.startsWith("[") && s.includes("]")) {{
    s = s.slice(1, s.indexOf("]"));
  }} else {{
    const firstColon = s.indexOf(":");
    const lastColon = s.lastIndexOf(":");
    if (firstColon > 0 && firstColon === lastColon) {{
      const p = s.slice(lastColon + 1);
      if (/^\\d+$/.test(p)) s = s.slice(0, lastColon);
    }}
  }}
  s = s.replace(/^\\.+|\\.+$/g, "").toLowerCase();
  if (s.startsWith("*.")) s = s.slice(2).replace(/^\\.+|\\.+$/g, "");
  if (!s || /\\s/.test(s)) return "";
  if (/^\\d+\\.\\d+\\.\\d+\\.\\d+$/.test(s)) return s;
  if (!s.includes(".")) return "";
  const tld = s.slice(s.lastIndexOf(".") + 1);
  if (DROP_TLDS.has(tld) || looksLikeSuffix(s)) return "";
  const root = registrable(s);
  if (!root || looksLikeSuffix(root)) return "";
  return root;
}};

// 按 pid 分组无歧义根域，便于快速 updateMany
const pidToExactRoots = {{}};
for (const [rd, pid] of Object.entries(ROOT_TO_PID)) {{
  if (!pidToExactRoots[pid]) pidToExactRoots[pid] = [];
  pidToExactRoots[pid].push(rd);
}}

const existingColls = new Set(db.getCollectionNames());
const collReport = {{}};

for (const cname of CFG.collections) {{
  if (!existingColls.has(cname)) {{
    collReport[cname] = {{ exists: false, total: 0, before_stamped: 0, updated: 0, cleared_garbage: 0, ambiguous_skipped: 0, unmatched: 0, after_stamped: 0 }};
    continue;
  }}
  const coll = db.getCollection(cname);
  const total = coll.countDocuments({{}});
  const beforeStamped = CFG.validProjectIds.length > 0
    ? coll.countDocuments({{ project: {{ $in: CFG.validProjectIds }} }})
    : 0;

  let updated = 0;
  let clearedGarbage = 0;
  let ambiguousSkipped = 0;
  let unmatched = 0;

  const missingOrInvalidFilter = CFG.validProjectIds.length > 0
    ? {{ $or: [ {{ project: {{ $exists: false }} }}, {{ project: "" }}, {{ project: null }}, {{ project: {{ $nin: CFG.validProjectIds }} }} ] }}
    : {{}};

  // 1) 快速索引路径：rootDomain 精确等于无歧义根域
  if (CFG.apply) {{
    for (const [pid, rds] of Object.entries(pidToExactRoots)) {{
      for (let i = 0; i < rds.length; i += 500) {{
        const chunk = rds.slice(i, i + 500);
        const res = coll.updateMany(
          {{ $and: [ {{ rootDomain: {{ $in: chunk }} }}, missingOrInvalidFilter ] }},
          {{ $set: {{ project: pid }} }}
        );
        updated += Number(res.modifiedCount || 0);
      }}
    }}
  }}

  // 2) 扫描仍缺少合法 project 的文档（包含 UrlScan/PageMonitoring/3段 rootDomain 等）
  const flushByPid = {{}};
  const garbageClearIds = [];
  const FLUSH_BATCH = 1000;

  const flushPid = (pid) => {{
    const ids = flushByPid[pid];
    if (!ids || ids.length === 0) return;
    if (CFG.apply) {{
      const res = coll.updateMany({{ _id: {{ $in: ids }} }}, {{ $set: {{ project: pid }} }});
      updated += Number(res.modifiedCount || 0);
    }} else {{
      updated += ids.length;
    }}
    flushByPid[pid] = [];
  }};

  const cursor = coll.find(
    missingOrInvalidFilter,
    {{ _id: 1, project: 1, rootDomain: 1, host: 1, url: 1, output: 1, input: 1 }}
  ).batchSize(2000);

  while (cursor.hasNext()) {{
    const doc = cursor.next();
    let rd = "";
    for (const rawField of [doc.rootDomain, doc.host, doc.url, doc.output, doc.input]) {{
      if (!rawField) continue;
      rd = extractRootDomain(rawField);
      if (rd) break;
    }}
    if (rd && AMBIG_ROOTS.has(rd)) {{
      ambiguousSkipped += 1;
      if (doc.project && GARBAGE_PIDS.has(String(doc.project))) {{
        garbageClearIds.push(doc._id);
      }}
      continue;
    }}
    const pid = rd ? ROOT_TO_PID[rd] : undefined;
    if (pid) {{
      if (!flushByPid[pid]) flushByPid[pid] = [];
      flushByPid[pid].push(doc._id);
      if (flushByPid[pid].length >= FLUSH_BATCH) flushPid(pid);
    }} else {{
      unmatched += 1;
      if (doc.project && GARBAGE_PIDS.has(String(doc.project))) {{
        garbageClearIds.push(doc._id);
      }}
    }}
  }}

  for (const pid of Object.keys(flushByPid)) {{
    flushPid(pid);
  }}

  if (garbageClearIds.length > 0) {{
    if (CFG.apply) {{
      for (let i = 0; i < garbageClearIds.length; i += 1000) {{
        const res = coll.updateMany(
          {{ _id: {{ $in: garbageClearIds.slice(i, i + 1000) }} }},
          {{ $set: {{ project: "" }} }}
        );
        clearedGarbage += Number(res.modifiedCount || 0);
      }}
    }} else {{
      clearedGarbage = garbageClearIds.length;
    }}
  }}

  const afterStamped = CFG.apply
    ? (CFG.validProjectIds.length > 0 ? coll.countDocuments({{ project: {{ $in: CFG.validProjectIds }} }}) : 0)
    : (beforeStamped + updated);

  collReport[cname] = {{
    exists: true,
    total,
    before_stamped: beforeStamped,
    updated,
    cleared_garbage: clearedGarbage,
    ambiguous_skipped: ambiguousSkipped,
    unmatched,
    after_stamped: afterStamped,
  }};
}}

// 计算并回填 project.AssetCount（与 internal/repositories/project/project.go CountProjectAssets 一致）
const projectCounts = {{}};
for (const pid of CFG.validProjectIds) projectCounts[pid] = 0;
if (CFG.validProjectIds.length > 0) {{
  for (const cname of CFG.assetCountCollections) {{
    if (!existingColls.has(cname)) continue;
    const rows = db.getCollection(cname).aggregate([
      {{ $match: {{ project: {{ $in: CFG.validProjectIds }} }} }},
      {{ $group: {{ _id: "$project", n: {{ $sum: 1 }} }} }}
    ]).toArray();
    for (const r of rows) {{
      if (r._id && Object.prototype.hasOwnProperty.call(projectCounts, r._id)) {{
        projectCounts[r._id] += Number(r.n || 0);
      }}
    }}
  }}
}}

let assetCountUpdated = 0;
if (CFG.apply) {{
  for (const [pid, cnt] of Object.entries(projectCounts)) {{
    try {{
      const res = db.project.updateOne(
        {{ _id: new ObjectId(pid) }},
        {{ $set: {{ AssetCount: cnt }} }}
      );
      assetCountUpdated += Number(res.modifiedCount || 0);
    }} catch (e) {{
      // 忽略非标准 ObjectId
    }}
  }}
}}

print("__CONSOLIDATE_JSON__=" + JSON.stringify({{
  collections: collReport,
  projectCounts,
  assetCountUpdated,
}}));
}})();
"""


def apply_plan_to_mongo(runner: MongoshRunner, plan: ConsolidationPlan) -> Dict[str, Any]:
    """在 --apply 模式下执行 Step B -> Step E 的幂等写库操作。"""
    payload = {
        "garbageProjectIds": plan.garbage_project_ids,
        "garbageTargetIds": plan.garbage_target_ids,
        "createdProjects": plan.created_projects,
        "updatedProjects": plan.updated_projects,
        "targetsToUpsert": plan.targets_to_upsert,
        "taskBindings": plan.task_bindings,
    }
    js = f"""
const PLAN = {json.dumps(payload)};
let deletedProjects = 0;
if (PLAN.garbageProjectIds.length > 0) {{
  const oids = PLAN.garbageProjectIds.map(id => new ObjectId(id));
  deletedProjects = Number(db.project.deleteMany({{ _id: {{ $in: oids }} }}).deletedCount || 0);
}}

let deletedTargets = 0;
if (PLAN.garbageTargetIds.length > 0) {{
  deletedTargets = Number(db.ProjectTargetData.deleteMany({{ id: {{ $in: PLAN.garbageTargetIds }} }}).deletedCount || 0);
}}

let createdProjects = 0;
if (PLAN.createdProjects.length > 0) {{
  const docs = PLAN.createdProjects.map(p => {{
    const d = Object.assign({{}}, p);
    const idHex = d.id;
    delete d.id;
    d._id = new ObjectId(idHex);
    return d;
  }});
  const res = db.project.insertMany(docs, {{ ordered: false }});
  createdProjects = Object.keys(res.insertedIds || {{}}).length;
}}

let updatedProjects = 0;
for (const u of PLAN.updatedProjects) {{
  const res = db.project.updateOne(
    {{ _id: new ObjectId(u.id) }},
    {{ $set: {{ tag: u.tag, root_domains: u.root_domains }} }}
  );
  updatedProjects += Number(res.modifiedCount || 0);
}}

let upsertedTargets = 0;
for (const td of PLAN.targetsToUpsert) {{
  const res = db.ProjectTargetData.updateOne(
    {{ id: td.id }},
    {{ $set: {{ target: td.target }} }},
    {{ upsert: true }}
  );
  upsertedTargets += Number(res.modifiedCount || 0) + Number(res.upsertedCount || 0);
}}

let updatedTasks = 0;
for (let i = 0; i < PLAN.taskBindings.length; i += 500) {{
  const batch = PLAN.taskBindings.slice(i, i + 500).map(tb => ({{
    updateOne: {{
      filter: {{ _id: new ObjectId(tb.id) }},
      update: {{ $set: {{ bindProject: tb.bindProject }} }}
    }}
  }}));
  if (batch.length > 0) {{
    const res = db.task.bulkWrite(batch, {{ ordered: false }});
    updatedTasks += Number(res.modifiedCount || 0);
  }}
}}

print("__CONSOLIDATE_JSON__=" + JSON.stringify({{
  deletedProjects,
  deletedTargets,
  createdProjects,
  updatedProjects,
  upsertedTargets,
  updatedTasks,
}}));
"""
    return runner.run_json(js, timeout=300)


def format_report(
    plan: ConsolidationPlan,
    step_f_res: Dict[str, Any],
    apply: bool,
    backup_files: Optional[List[str]] = None,
    apply_res: Optional[Dict[str, Any]] = None,
) -> str:
    lines: List[str] = []
    mode = "APPLY" if apply else "DRY-RUN"
    lines.append(f"=== ScopeSentry Project Consolidation ({mode}) ===")
    if backup_files:
        lines.append(f"Backups written ({len(backup_files)}): {', '.join(backup_files)}")
    lines.append(
        "Step B (Garbage): projects=%d (%s) | orphan ProjectTargetData=%d"
        % (
            len(plan.garbage_project_ids),
            ", ".join(plan.garbage_project_names) if plan.garbage_project_names else "none",
            len(plan.garbage_target_ids),
        )
    )
    lines.append(
        "Step C/D (Projects): kept=%d | created=%d | updated=%d | total_after=%d | target_docs_upsert=%d"
        % (
            len(plan.preserved_projects),
            len(plan.created_projects),
            len(plan.updated_projects),
            len(plan.all_projects_after),
            len(plan.targets_to_upsert),
        )
    )
    ts = plan.task_stats
    lines.append(
        "Step C/D/E (Tasks total=%d): already_bound=%d | explicit=%d | huntdeck=%d | map=%d | giant=%d | other=%d | ambiguous_skipped=%d | unmatched=%d"
        % (
            ts["total"],
            ts["already_bound"],
            ts["bound_explicit"],
            ts["bound_huntdeck"],
            ts["bound_map"],
            ts["bound_giant"],
            ts["bound_other"],
            ts["ambiguous_skipped"],
            ts["unmatched"],
        )
    )
    lines.append(
        "Root-domain index: unambiguous=%d | ambiguous_multi_project=%d"
        % (len(plan.unambiguous_root_to_project), len(plan.ambiguous_roots))
    )
    hde = plan.huntdeck_extra_stats or {}
    if hde.get("total_programs", 0) > 0:
        lines.append(
            "HuntDeck DB extra match (unmatched tasks vs extra DB programs): total_db_programs=%d | matched_unmatched_tasks=%d (map=%d, giant=%d, other=%d) -> distinct_extra_programs=%d | promoted=%d | skipped_dedup=%d%s"
            % (
                hde.get("total_programs", 0),
                hde.get("matched_unmatched_tasks", 0),
                hde.get("matched_map_tasks", 0),
                hde.get("matched_giant_tasks", 0),
                hde.get("matched_other_tasks", 0),
                hde.get("distinct_extra_programs", 0),
                hde.get("promoted_projects", 0),
                hde.get("skipped_dedup", 0),
                (f" sample={hde['sample_programs']}" if hde.get("sample_programs") else ""),
            )
        )
    if apply_res:
        lines.append(
            "Mongo write counts: deletedProjects=%d deletedTargets=%d createdProjects=%d updatedProjects=%d upsertedTargets=%d updatedTasks=%d"
            % (
                apply_res.get("deletedProjects", 0),
                apply_res.get("deletedTargets", 0),
                apply_res.get("createdProjects", 0),
                apply_res.get("updatedProjects", 0),
                apply_res.get("upsertedTargets", 0),
                apply_res.get("updatedTasks", 0),
            )
        )
    lines.append("Step F (Assets per collection):")
    for cname in RESTAMP_COLLECTIONS:
        c = (step_f_res.get("collections") or {}).get(cname) or {}
        if not c.get("exists", True):
            lines.append(f"  - {cname}: (collection not present)")
            continue
        lines.append(
            "  - %-16s total=%7d before=%7d %s=%7d ambig_skip=%6d unmatched=%7d after=%7d"
            % (
                cname,
                c.get("total", 0),
                c.get("before_stamped", 0),
                "updated" if apply else "would_update",
                c.get("updated", 0),
                c.get("ambiguous_skipped", 0),
                c.get("unmatched", 0),
                c.get("after_stamped", 0),
            )
        )
    if plan.ambiguous_task_samples:
        lines.append("Sample ambiguous tasks skipped (up to 5):")
        for item in plan.ambiguous_task_samples[:5]:
            lines.append(
                f"  - {item['name']} roots={item['roots']} candidates={len(item['candidate_projects'])}"
            )
    return "\n".join(lines)


def build_arg_parser() -> argparse.ArgumentParser:
    ts = datetime.datetime.now().strftime("%Y%m%d-%H%M%S")
    ap = argparse.ArgumentParser(
        description="Consolidate ScopeSentry historical projects, task bindings, and asset project stamps."
    )
    mode = ap.add_mutually_exclusive_group()
    mode.add_argument(
        "--dry-run",
        action="store_true",
        default=True,
        help="Read-only preview without modifying DB or writing backups (default)",
    )
    mode.add_argument(
        "--apply",
        action="store_true",
        help="Write JSON backups first, then apply project/task/asset consolidation to MongoDB",
    )
    ap.add_argument(
        "--backup-dir",
        default=f"/home/ubuntu/ss-ops/backups/project-consolidation-{ts}",
        help="Directory to store JSON backups before --apply",
    )
    ap.add_argument(
        "--from-huntdeck-container",
        nargs="?",
        const="huntdeck",
        default=None,
        help="Optional HuntDeck docker container name to inspect programs SQLite read-only",
    )
    ap.add_argument(
        "--huntdeck-db",
        default=None,
        help="Optional local path (or container path with --from-huntdeck-container) to HuntDeck SQLite DB",
    )
    ap.add_argument(
        "--include-zero-asset-programs",
        action="store_true",
        default=False,
        help="Also create projects for HuntDeck DB programs with zero historical tasks/assets",
    )
    ap.add_argument(
        "--include-matched-huntdeck-programs",
        action="store_true",
        default=False,
        help="Also create projects for HuntDeck DB programs uniquely matched by unmatched tasks (with dedup guard)",
    )
    ap.add_argument(
        "--local",
        action="store_true",
        default=True,
        help="Run docker exec locally on DB host (default)",
    )
    ap.add_argument(
        "--ssh",
        dest="ssh_host",
        default=None,
        help="Run docker exec via SSH on remote host (e.g. prod-tx-sh-app-01)",
    )
    ap.add_argument(
        "--mongo-container",
        default="scopesentry-mongodb",
        help="MongoDB container name (default: scopesentry-mongodb)",
    )
    ap.add_argument(
        "--db",
        default="ScopeSentry",
        help="MongoDB database name (default: ScopeSentry)",
    )
    ap.add_argument(
        "--sudo",
        action="store_true",
        default=False,
        help="Prefix docker commands with sudo -n",
    )
    return ap


def main(argv: Optional[List[str]] = None) -> int:
    ap = build_arg_parser()
    args = ap.parse_args(argv)
    apply_mode = bool(args.apply)

    mongo_uri = _get_config_value(["MONGODB_URI"])
    mongo_user = _get_config_value(["SS_MONGO_USER", "MONGO_USER", "MONGO_INITDB_ROOT_USERNAME"], "admin")
    mongo_pass = _get_config_value(["SS_MONGO_PASS", "MONGO_PASS", "MONGO_INITDB_ROOT_PASSWORD"])

    runner = MongoshRunner(
        db_name=args.db,
        container=args.mongo_container,
        ssh_host=args.ssh_host,
        use_sudo=args.sudo,
        mongo_uri=mongo_uri or None,
        mongo_user=mongo_user,
        mongo_pass=mongo_pass,
    )

    huntdeck_programs: Dict[Tuple[str, str], Dict[str, Any]] = {}
    if args.from_huntdeck_container:
        huntdeck_programs = load_huntdeck_programs_from_container(
            args.from_huntdeck_container,
            db_path=args.huntdeck_db,
            ssh_host=args.ssh_host,
            use_sudo=args.sudo,
        )
    elif args.huntdeck_db:
        huntdeck_programs = load_huntdeck_programs_from_sqlite(args.huntdeck_db)

    projects, target_docs, tasks = fetch_db_snapshot(runner)
    plan = build_consolidation_plan(
        projects=projects,
        target_docs=target_docs,
        tasks=tasks,
        huntdeck_programs=huntdeck_programs,
        include_zero_asset_programs=args.include_zero_asset_programs,
        include_matched_huntdeck_programs=args.include_matched_huntdeck_programs,
    )

    backup_files: Optional[List[str]] = None
    apply_res: Optional[Dict[str, Any]] = None
    if apply_mode:
        backup_files = write_backups(args.backup_dir, projects, target_docs, tasks)
        apply_res = apply_plan_to_mongo(runner, plan)

    step_f_res = runner.run_json(_build_step_f_js(plan, apply=apply_mode), timeout=600)
    print(format_report(plan, step_f_res, apply=apply_mode, backup_files=backup_files, apply_res=apply_res))
    return 0


if __name__ == "__main__":
    sys.exit(main())
