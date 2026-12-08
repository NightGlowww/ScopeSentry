#!/usr/bin/env python3
"""Clean up leaked TaskInfo Redis keys that have no TTL (TTL == -1).

Background (SEC-330):
  Scanning nodes write `TaskInfo:tmp:<id>` and `TaskInfo:time:<id>` without a TTL.
  When tasks finish via reconcile / stale-sweep / deletion instead of normal 100%
  `ProcessTaskProgress`, those keys remain in Redis forever (`TTL == -1`).

Usage (on prod-tx-sh-app-01, dry-run by default):
  python3 scripts/ops/redis_cleanup_ttl.py
  python3 scripts/ops/redis_cleanup_ttl.py --apply

Credentials:
  Never hardcoded. Resolved from environment variables (`SS_REDIS_PASS` /
  `REDIS_PASSWORD` / `SS_MONGO_USER` / `SS_MONGO_PASS` / `MONGO_PASSWORD`),
  optional `.env` file, or container runtime configuration without printing
  any secrets.
"""
from __future__ import annotations

import argparse
import dataclasses
import json
import os
import re
import shlex
import subprocess
import sys
from typing import Callable, Dict, Iterable, List, Optional, Sequence, Set, Tuple

TASK_KEY_PREFIXES: Tuple[str, ...] = (
    "TaskInfo:tmp:",
    "TaskInfo:time:",
    "TaskInfo:progdone:",
    "TaskInfo:start:",
)
RUNNING_TASKS_PATTERN = "node:*:runningTasks"
PAUSED_TTL_SECONDS = 7 * 24 * 3600  # 604800s (7 days)
HEX24_RE = re.compile(r"^[0-9a-fA-F]{24}$")


@dataclasses.dataclass
class Credentials:
    redis_password: Optional[str] = None
    mongo_user: Optional[str] = None
    mongo_password: Optional[str] = None
    mongo_db: str = "ScopeSentry"
    mongo_auth_db: str = "admin"

    def secrets(self) -> List[str]:
        out: List[str] = []
        if self.redis_password:
            out.append(self.redis_password)
        if self.mongo_password:
            out.append(self.mongo_password)
        return out


@dataclasses.dataclass
class KeyClassification:
    key: str
    prefix: str
    task_id: str
    action: str  # "delete_terminal" | "delete_missing" | "expire_paused" | "skip_active" | "skip_unknown" | "skip_invalid"
    mongo_status: Optional[int] = None
    in_running_set: bool = False


@dataclasses.dataclass
class CleanupSummary:
    mode: str
    scanned_by_prefix: Dict[str, int]
    no_ttl_by_prefix: Dict[str, int]
    deleted_terminal: int = 0
    deleted_missing: int = 0
    expired_paused: int = 0
    skipped_active: int = 0
    skipped_unknown: int = 0
    skipped_invalid: int = 0
    memory_before_bytes: Optional[int] = None
    memory_before_human: str = "unknown"
    memory_after_bytes: Optional[int] = None
    memory_after_human: str = "unknown"

    @property
    def total_scanned(self) -> int:
        return sum(self.scanned_by_prefix.values())

    @property
    def total_no_ttl(self) -> int:
        return sum(self.no_ttl_by_prefix.values())

    @property
    def total_deleted(self) -> int:
        return self.deleted_terminal + self.deleted_missing


def redact_secrets(text: str, secrets: Sequence[str]) -> str:
    if not text:
        return text
    out = text
    for sec in secrets:
        if sec:
            out = out.replace(sec, "***")
    return out


def parse_env_file(path: str) -> Dict[str, str]:
    values: Dict[str, str] = {}
    if not path or not os.path.isfile(path):
        return values
    try:
        with open(path, "r", encoding="utf-8") as fh:
            for raw in fh:
                line = raw.strip()
                if not line or line.startswith("#") or "=" not in line:
                    continue
                if line.startswith("export "):
                    line = line[len("export "):].strip()
                k, v = line.split("=", 1)
                k = k.strip()
                v = v.strip()
                if len(v) >= 2 and ((v[0] == v[-1] == '"') or (v[0] == v[-1] == "'")):
                    v = v[1:-1]
                if k:
                    values[k] = v
    except OSError:
        return values
    return values


def _first_nonempty(mapping: Dict[str, str], keys: Sequence[str]) -> Optional[str]:
    for k in keys:
        v = mapping.get(k)
        if v is not None and str(v).strip() != "":
            return str(v).strip()
    return None


def parse_config_yaml_credentials(yaml_text: str) -> Dict[str, str]:
    """Extract redis/mongodb user/password/database from config.yaml without PyYAML."""
    found: Dict[str, str] = {}
    section = ""
    section_indent = -1
    for raw in (yaml_text or "").splitlines():
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if ":" not in stripped:
            continue
        k, v = stripped.split(":", 1)
        k = k.strip().lower()
        v = v.strip()
        if v == "" or v.startswith("#"):
            section = k
            section_indent = indent
            continue
        if indent <= section_indent:
            section = ""
            section_indent = -1
        if " #" in v:
            v = v.split(" #", 1)[0].strip()
        if len(v) >= 2 and ((v[0] == v[-1] == '"') or (v[0] == v[-1] == "'")):
            v = v[1:-1]
        if not v:
            continue
        if section == "redis" and k == "password":
            found["redis_password"] = v
        elif section == "mongodb":
            if k in ("user", "username"):
                found["mongo_user"] = v
            elif k == "password":
                found["mongo_password"] = v
            elif k == "database":
                found["mongo_db"] = v
    return found


def parse_redis_conf_password(conf_text: str) -> Optional[str]:
    for raw in (conf_text or "").splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split(None, 1)
        if len(parts) == 2 and parts[0].lower() == "requirepass":
            val = parts[1].strip()
            if len(val) >= 2 and ((val[0] == val[-1] == '"') or (val[0] == val[-1] == "'")):
                val = val[1:-1]
            return val or None
    return None


def _parse_docker_env_list(env_list: Sequence[str]) -> Dict[str, str]:
    out: Dict[str, str] = {}
    for item in env_list:
        if isinstance(item, str) and "=" in item:
            k, v = item.split("=", 1)
            out[k] = v
    return out


def _extract_flag_value(args: Sequence[str], flag: str) -> Optional[str]:
    for idx, item in enumerate(args):
        if item == flag and idx + 1 < len(args):
            return str(args[idx + 1])
        if item.startswith(flag + "="):
            return item.split("=", 1)[1]
    return None


class CommandRunner:
    """Executes docker commands locally or over SSH without logging secrets."""

    def __init__(
        self,
        ssh_host: Optional[str] = None,
        use_sudo: bool = False,
        exec_fn: Optional[Callable[..., subprocess.CompletedProcess]] = None,
    ):
        self.ssh_host = ssh_host
        self.use_sudo = use_sudo
        self.exec_fn = exec_fn or subprocess.run

    def _wrap(self, cmd: List[str]) -> List[str]:
        full = (["sudo", "-n"] if self.use_sudo else []) + cmd
        if self.ssh_host:
            return ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=20", self.ssh_host, shlex.join(full)]
        return full

    def run(
        self,
        cmd: List[str],
        stdin_text: Optional[str] = None,
        secrets: Sequence[str] = (),
        timeout: int = 120,
    ) -> str:
        wrapped = self._wrap(cmd)
        proc = self.exec_fn(
            wrapped,
            input=stdin_text,
            capture_output=True,
            text=True,
            timeout=timeout,
        )
        if proc.returncode != 0:
            err_msg = redact_secrets((proc.stderr or proc.stdout or "").strip(), secrets)
            safe_cmd = redact_secrets(" ".join(cmd), secrets)
            raise RuntimeError(f"command failed ({proc.returncode}): {safe_cmd}: {err_msg}")
        return proc.stdout or ""


def resolve_credentials(
    runner: CommandRunner,
    redis_container: str,
    mongo_container: str,
    server_container: str,
    env_file: Optional[str] = None,
    environ: Optional[Dict[str, str]] = None,
) -> Credentials:
    """Resolve Redis & Mongo credentials from env vars, .env, or container runtime config."""
    merged_env: Dict[str, str] = {}
    script_dir = os.path.dirname(os.path.abspath(__file__))
    if env_file:
        candidate_env_files = [env_file]
    else:
        candidate_env_files = [
            os.path.join(os.getcwd(), ".env"),
            os.path.join(script_dir, ".env"),
            "/opt/scopesentry/.env",
        ]
    for path in candidate_env_files:
        if path and os.path.isfile(path):
            for k, v in parse_env_file(path).items():
                merged_env.setdefault(k, v)
    src_env = dict(os.environ if environ is None else environ)
    merged_env.update(src_env)

    creds = Credentials(
        redis_password=_first_nonempty(merged_env, ("SS_REDIS_PASS", "REDIS_PASSWORD", "REDIS_PASS", "REDISCLI_AUTH")),
        mongo_user=_first_nonempty(merged_env, ("SS_MONGO_USER", "MONGO_USER", "MONGO_INITDB_ROOT_USERNAME")),
        mongo_password=_first_nonempty(merged_env, ("SS_MONGO_PASS", "MONGO_PASSWORD", "MONGO_PASS", "MONGO_INITDB_ROOT_PASSWORD")),
        mongo_db=_first_nonempty(merged_env, ("SS_MONGO_DB", "MONGO_DB", "MONGO_DATABASE")) or "ScopeSentry",
        mongo_auth_db=_first_nonempty(merged_env, ("SS_MONGO_AUTH_DB", "MONGO_AUTH_DB")) or "admin",
    )

    if not creds.redis_password:
        try:
            raw = runner.run(["docker", "inspect", "--format", "{{json .Config}}", redis_container], timeout=15)
            cfg = json.loads(raw.strip() or "{}")
            c_env = _parse_docker_env_list(cfg.get("Env") or [])
            creds.redis_password = _first_nonempty(c_env, ("REDIS_PASSWORD", "REDIS_PASS", "REDISCLI_AUTH", "SS_REDIS_PASS"))
            if not creds.redis_password:
                cmd_args = [str(x) for x in (cfg.get("Cmd") or [])] + [str(x) for x in (cfg.get("Entrypoint") or [])]
                creds.redis_password = _extract_flag_value(cmd_args, "--requirepass")
        except Exception:
            pass

    if not creds.redis_password:
        try:
            conf = runner.run(
                ["docker", "exec", redis_container, "sh", "-c", "cat /usr/local/etc/redis/redis.conf /etc/redis/redis.conf 2>/dev/null || true"],
                timeout=15,
            )
            creds.redis_password = parse_redis_conf_password(conf)
        except Exception:
            pass

    if not creds.mongo_password or not creds.mongo_user:
        try:
            raw = runner.run(["docker", "inspect", "--format", "{{json .Config.Env}}", mongo_container], timeout=15)
            c_env = _parse_docker_env_list(json.loads(raw.strip() or "[]"))
            if not creds.mongo_user:
                creds.mongo_user = _first_nonempty(c_env, ("MONGO_INITDB_ROOT_USERNAME", "MONGO_USER", "SS_MONGO_USER"))
            if not creds.mongo_password:
                creds.mongo_password = _first_nonempty(c_env, ("MONGO_INITDB_ROOT_PASSWORD", "MONGO_PASSWORD", "SS_MONGO_PASS"))
        except Exception:
            pass

    if not creds.redis_password or not creds.mongo_password or not creds.mongo_user:
        try:
            raw = runner.run(["docker", "inspect", "--format", "{{json .Config.Env}}", server_container], timeout=15)
            c_env = _parse_docker_env_list(json.loads(raw.strip() or "[]"))
            if not creds.redis_password:
                creds.redis_password = _first_nonempty(c_env, ("SS_REDIS_PASS", "REDIS_PASSWORD", "REDIS_PASS"))
            if not creds.mongo_user:
                creds.mongo_user = _first_nonempty(c_env, ("SS_MONGO_USER", "MONGO_USER"))
            if not creds.mongo_password:
                creds.mongo_password = _first_nonempty(c_env, ("SS_MONGO_PASS", "MONGO_PASSWORD", "MONGO_PASS"))
        except Exception:
            pass

    if not creds.redis_password or not creds.mongo_password:
        try:
            yaml_text = runner.run(
                ["docker", "exec", server_container, "sh", "-c", "cat /apps/config/config.yaml /app/config/config.yaml config/config.yaml 2>/dev/null || true"],
                timeout=15,
            )
            y_creds = parse_config_yaml_credentials(yaml_text)
            if not creds.redis_password and y_creds.get("redis_password"):
                creds.redis_password = y_creds["redis_password"]
            if not creds.mongo_user and y_creds.get("mongo_user"):
                creds.mongo_user = y_creds["mongo_user"]
            if not creds.mongo_password and y_creds.get("mongo_password"):
                creds.mongo_password = y_creds["mongo_password"]
            if y_creds.get("mongo_db") and not _first_nonempty(merged_env, ("SS_MONGO_DB", "MONGO_DB")):
                creds.mongo_db = y_creds["mongo_db"]
        except Exception:
            pass

    return creds


def format_redis_cli_arg(value: str) -> str:
    escaped = value.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n").replace("\r", "\\r")
    return f'"{escaped}"'


class RedisDockerClient:
    def __init__(self, runner: CommandRunner, container: str, creds: Credentials):
        self.runner = runner
        self.container = container
        self.creds = creds

    def _base_cmd(self, raw: bool = True) -> List[str]:
        cmd = ["docker", "exec"]
        if self.creds.redis_password:
            cmd.extend(["-e", f"REDISCLI_AUTH={self.creds.redis_password}"])
        cmd.append("-i")
        cmd.extend([self.container, "redis-cli", "--no-auth-warning"])
        if raw:
            cmd.append("--raw")
        return cmd

    def _exec(self, args: List[str], stdin_text: Optional[str] = None, raw: bool = True) -> str:
        return self.runner.run(
            self._base_cmd(raw=raw) + args,
            stdin_text=stdin_text,
            secrets=self.creds.secrets(),
        )

    def scan_pattern(self, pattern: str, count: int = 500) -> List[str]:
        cursor = "0"
        seen: Set[str] = set()
        ordered: List[str] = []
        while True:
            out = self._exec(["SCAN", cursor, "MATCH", pattern, "COUNT", str(count)], raw=True)
            lines = out.splitlines()
            if not lines:
                break
            cursor = lines[0].strip() or "0"
            for key in lines[1:]:
                if key and key not in seen:
                    seen.add(key)
                    ordered.append(key)
            if cursor == "0":
                break
        return ordered

    def get_ttls(self, keys: Sequence[str], batch_size: int = 500) -> Dict[str, int]:
        ttls: Dict[str, int] = {}
        for i in range(0, len(keys), batch_size):
            chunk = list(keys[i : i + batch_size])
            payload = "\n".join(f"TTL {format_redis_cli_arg(k)}" for k in chunk) + "\n"
            out = self._exec([], stdin_text=payload, raw=True)
            lines = [ln.strip() for ln in out.splitlines() if ln.strip() != ""]
            if len(lines) != len(chunk):
                raise RuntimeError(
                    f"TTL batch line count mismatch: expected {len(chunk)}, got {len(lines)}"
                )
            for k, val in zip(chunk, lines):
                ttls[k] = int(val)
        return ttls

    def get_running_task_ids(self) -> Set[str]:
        active: Set[str] = set()
        set_keys = self.scan_pattern(RUNNING_TASKS_PATTERN, count=200)
        for sk in set_keys:
            ktype = self._exec(["TYPE", sk], raw=True).strip()
            if ktype != "set":
                continue
            out = self._exec(["SMEMBERS", sk], raw=True)
            for member in out.splitlines():
                tid = member.strip()
                if tid:
                    active.add(tid)
        return active

    def delete_keys(self, keys: Sequence[str], batch_size: int = 200) -> int:
        deleted = 0
        for i in range(0, len(keys), batch_size):
            chunk = list(keys[i : i + batch_size])
            out = self._exec(["DEL"] + chunk, raw=True).strip()
            if out:
                deleted += int(out.splitlines()[-1].strip())
        return deleted

    def expire_keys(self, keys: Sequence[str], ttl_seconds: int, batch_size: int = 200) -> int:
        updated = 0
        for i in range(0, len(keys), batch_size):
            chunk = list(keys[i : i + batch_size])
            payload = "\n".join(
                f"EXPIRE {format_redis_cli_arg(k)} {int(ttl_seconds)}" for k in chunk
            ) + "\n"
            out = self._exec([], stdin_text=payload, raw=True)
            for ln in out.splitlines():
                s = ln.strip()
                if s in ("0", "1"):
                    updated += int(s)
        return updated

    def get_memory_info(self) -> Tuple[Optional[int], str]:
        out = self._exec(["INFO", "memory"], raw=True)
        used_bytes: Optional[int] = None
        used_human = "unknown"
        for line in out.splitlines():
            if ":" not in line:
                continue
            k, v = line.split(":", 1)
            k = k.strip()
            v = v.strip()
            if k == "used_memory":
                try:
                    used_bytes = int(v)
                except ValueError:
                    pass
            elif k == "used_memory_human":
                used_human = v
        return used_bytes, used_human


def build_mongo_status_js(task_ids: Sequence[str]) -> str:
    hex_ids = [tid for tid in task_ids if HEX24_RE.match(tid)]
    str_ids = list(dict.fromkeys(task_ids))
    return (
        f"const hexIds = {json.dumps(hex_ids)};\n"
        f"const strIds = {json.dumps(str_ids)};\n"
        "const oids = hexIds.map(h => ObjectId(h));\n"
        "const clauses = [];\n"
        "if (oids.length > 0) clauses.push({ _id: { $in: oids } });\n"
        "if (strIds.length > 0) clauses.push({ id: { $in: strIds } });\n"
        "const out = {};\n"
        "if (clauses.length > 0) {\n"
        "  const filter = clauses.length === 1 ? clauses[0] : { $or: clauses };\n"
        "  db.task.find(filter, { _id: 1, id: 1, status: 1 }).forEach(doc => {\n"
        "    const st = typeof doc.status === 'number' ? doc.status : Number(doc.status);\n"
        "    if (doc._id) out[doc._id.toString()] = st;\n"
        "    if (doc.id) out[String(doc.id)] = st;\n"
        "  });\n"
        "}\n"
        "print('TASK_STATUS_JSON=' + JSON.stringify(out));\n"
    )


def parse_mongo_status_output(stdout: str) -> Dict[str, Optional[int]]:
    for line in (stdout or "").splitlines():
        idx = line.find("TASK_STATUS_JSON=")
        if idx >= 0:
            payload = line[idx + len("TASK_STATUS_JSON="):].strip()
            raw = json.loads(payload)
            out: Dict[str, Optional[int]] = {}
            for k, v in raw.items():
                if v is None:
                    out[k] = None
                else:
                    try:
                        out[k] = int(v)
                    except (TypeError, ValueError):
                        out[k] = None
            return out
    raise RuntimeError("missing TASK_STATUS_JSON marker in mongosh output")


class MongoDockerClient:
    def __init__(self, runner: CommandRunner, container: str, creds: Credentials):
        self.runner = runner
        self.container = container
        self.creds = creds

    def fetch_task_statuses(self, task_ids: Sequence[str], batch_size: int = 500) -> Dict[str, Optional[int]]:
        unique_ids = list(dict.fromkeys(tid for tid in task_ids if tid))
        statuses: Dict[str, Optional[int]] = {}
        for i in range(0, len(unique_ids), batch_size):
            chunk = unique_ids[i : i + batch_size]
            js = build_mongo_status_js(chunk)
            cmd = ["docker", "exec"]
            if self.creds.mongo_password:
                cmd.extend(["-e", f"SS_MONGOSH_PASS={self.creds.mongo_password}"])
            cmd.extend(["-i", self.container])
            if self.creds.mongo_user and self.creds.mongo_password:
                cmd.extend([
                    "sh",
                    "-c",
                    'exec mongosh -u "$1" -p "$SS_MONGOSH_PASS" --authenticationDatabase "$2" "$3" --quiet',
                    "sh",
                    self.creds.mongo_user,
                    self.creds.mongo_auth_db,
                    self.creds.mongo_db,
                ])
            else:
                cmd.extend(["mongosh", self.creds.mongo_db, "--quiet"])
            out = self.runner.run(cmd, stdin_text=js, secrets=self.creds.secrets(), timeout=120)
            statuses.update(parse_mongo_status_output(out))
        return statuses


def extract_task_id(key: str, prefix: str) -> str:
    if not key.startswith(prefix):
        return ""
    return key[len(prefix):].strip()


def classify_key(
    key: str,
    prefix: str,
    active_running_ids: Set[str],
    mongo_statuses: Dict[str, Optional[int]],
) -> KeyClassification:
    task_id = extract_task_id(key, prefix)
    if not task_id:
        return KeyClassification(key=key, prefix=prefix, task_id="", action="skip_invalid")

    in_running = task_id in active_running_ids
    status = mongo_statuses.get(task_id)

    if in_running or status in (0, 1):
        return KeyClassification(
            key=key,
            prefix=prefix,
            task_id=task_id,
            action="skip_active",
            mongo_status=status,
            in_running_set=in_running,
        )
    if status in (3, 4):
        return KeyClassification(
            key=key,
            prefix=prefix,
            task_id=task_id,
            action="delete_terminal",
            mongo_status=status,
        )
    if status is None:
        return KeyClassification(
            key=key,
            prefix=prefix,
            task_id=task_id,
            action="delete_missing",
            mongo_status=None,
        )
    if status == 2:
        return KeyClassification(
            key=key,
            prefix=prefix,
            task_id=task_id,
            action="expire_paused",
            mongo_status=status,
        )
    return KeyClassification(
        key=key,
        prefix=prefix,
        task_id=task_id,
        action="skip_unknown",
        mongo_status=status,
    )


def run_cleanup(
    redis_client,
    mongo_client,
    apply: bool = False,
    prefixes: Sequence[str] = TASK_KEY_PREFIXES,
    scan_count: int = 500,
    batch_size: int = 200,
) -> Tuple[CleanupSummary, List[KeyClassification]]:
    mem_before_bytes, mem_before_human = redis_client.get_memory_info()
    scanned_by_prefix: Dict[str, int] = {p: 0 for p in prefixes}
    no_ttl_by_prefix: Dict[str, int] = {p: 0 for p in prefixes}
    no_ttl_pairs: List[Tuple[str, str]] = []

    for prefix in prefixes:
        keys = redis_client.scan_pattern(prefix + "*", count=scan_count)
        scanned_by_prefix[prefix] = len(keys)
        if not keys:
            continue
        ttls = redis_client.get_ttls(keys, batch_size=max(batch_size, 500))
        for k in keys:
            if ttls.get(k) == -1:
                no_ttl_by_prefix[prefix] += 1
                no_ttl_pairs.append((prefix, k))

    active_running_ids = redis_client.get_running_task_ids()
    task_ids = [extract_task_id(k, p) for p, k in no_ttl_pairs if extract_task_id(k, p)]
    mongo_statuses = mongo_client.fetch_task_statuses(task_ids) if task_ids else {}

    classifications: List[KeyClassification] = []
    keys_to_delete: List[str] = []
    keys_to_expire: List[str] = []

    summary = CleanupSummary(
        mode="APPLY" if apply else "DRY-RUN",
        scanned_by_prefix=scanned_by_prefix,
        no_ttl_by_prefix=no_ttl_by_prefix,
        memory_before_bytes=mem_before_bytes,
        memory_before_human=mem_before_human,
        memory_after_bytes=mem_before_bytes,
        memory_after_human=mem_before_human,
    )

    for prefix, key in no_ttl_pairs:
        cls = classify_key(key, prefix, active_running_ids, mongo_statuses)
        classifications.append(cls)
        if cls.action == "delete_terminal":
            summary.deleted_terminal += 1
            keys_to_delete.append(key)
        elif cls.action == "delete_missing":
            summary.deleted_missing += 1
            keys_to_delete.append(key)
        elif cls.action == "expire_paused":
            summary.expired_paused += 1
            keys_to_expire.append(key)
        elif cls.action == "skip_active":
            summary.skipped_active += 1
        elif cls.action == "skip_unknown":
            summary.skipped_unknown += 1
        else:
            summary.skipped_invalid += 1

    if apply:
        if keys_to_delete:
            redis_client.delete_keys(keys_to_delete, batch_size=batch_size)
        if keys_to_expire:
            redis_client.expire_keys(keys_to_expire, PAUSED_TTL_SECONDS, batch_size=batch_size)
        mem_after_bytes, mem_after_human = redis_client.get_memory_info()
        summary.memory_after_bytes = mem_after_bytes
        summary.memory_after_human = mem_after_human

    return summary, classifications


def format_summary(summary: CleanupSummary) -> str:
    verb = "applied" if summary.mode == "APPLY" else "planned"
    lines = [
        f"=== Redis TaskInfo TTL Cleanup ({summary.mode}) ===",
        f"Keys scanned: {summary.total_scanned}",
    ]
    for prefix, count in summary.scanned_by_prefix.items():
        no_ttl = summary.no_ttl_by_prefix.get(prefix, 0)
        lines.append(f"  - {prefix}* : scanned={count}, ttl=-1={no_ttl}")
    lines.extend([
        f"No-TTL (TTL == -1) total: {summary.total_no_ttl}",
        f"Deleted ({verb}): {summary.total_deleted} "
        f"(terminal={summary.deleted_terminal}, missing_in_mongo={summary.deleted_missing})",
        f"Expired 7d/{PAUSED_TTL_SECONDS}s ({verb}, paused): {summary.expired_paused}",
        f"Skipped (active in runningTasks or status in [0,1]): {summary.skipped_active}",
    ])
    if summary.skipped_unknown or summary.skipped_invalid:
        lines.append(
            f"Skipped (other): unknown_status={summary.skipped_unknown}, invalid_key={summary.skipped_invalid}"
        )
    before_str = (
        f"{summary.memory_before_human} ({summary.memory_before_bytes} bytes)"
        if summary.memory_before_bytes is not None
        else summary.memory_before_human
    )
    after_str = (
        f"{summary.memory_after_human} ({summary.memory_after_bytes} bytes)"
        if summary.memory_after_bytes is not None
        else summary.memory_after_human
    )
    lines.append(f"Redis memory before: {before_str}")
    if summary.mode == "APPLY":
        delta = ""
        if summary.memory_before_bytes is not None and summary.memory_after_bytes is not None:
            diff = summary.memory_after_bytes - summary.memory_before_bytes
            delta = f" (delta={diff:+d} bytes)"
        lines.append(f"Redis memory after:  {after_str}{delta}")
    else:
        lines.append(f"Redis memory after:  {after_str} (dry-run, unchanged)")
    return "\n".join(lines)


def build_arg_parser() -> argparse.ArgumentParser:
    ap = argparse.ArgumentParser(
        description="Scan TaskInfo Redis keys with TTL == -1 and safely clean terminal/missing tasks."
    )
    mode = ap.add_mutually_exclusive_group()
    mode.add_argument("--dry-run", action="store_true", help="Inspect and report only (default)")
    mode.add_argument("--apply", action="store_true", help="Execute DEL / EXPIRE mutations in Redis")
    ap.add_argument("--ssh", default=None, help="Optional SSH target host (default: run docker locally)")
    ap.add_argument("--sudo", action="store_true", help="Prefix docker commands with sudo -n")
    ap.add_argument("--redis-container", default="scopesentry-redis", help="Redis docker container name")
    ap.add_argument("--mongo-container", default="scopesentry-mongodb", help="MongoDB docker container name")
    ap.add_argument("--server-container", default="scope-sentry", help="ScopeSentry server container name (fallback config)")
    ap.add_argument("--env-file", default=None, help="Optional .env file for credentials")
    ap.add_argument("--scan-count", type=int, default=500, help="Redis SCAN COUNT hint")
    ap.add_argument("--batch-size", type=int, default=200, help="Batch size for DEL / EXPIRE")
    ap.add_argument("--json", action="store_true", help="Print JSON summary instead of text")
    return ap


def main(argv: Optional[Sequence[str]] = None) -> int:
    ap = build_arg_parser()
    args = ap.parse_args(argv)

    runner = CommandRunner(ssh_host=args.ssh, use_sudo=args.sudo)
    creds = resolve_credentials(
        runner=runner,
        redis_container=args.redis_container,
        mongo_container=args.mongo_container,
        server_container=args.server_container,
        env_file=args.env_file,
    )
    redis_client = RedisDockerClient(runner, args.redis_container, creds)
    mongo_client = MongoDockerClient(runner, args.mongo_container, creds)

    try:
        summary, _ = run_cleanup(
            redis_client=redis_client,
            mongo_client=mongo_client,
            apply=bool(args.apply),
            scan_count=args.scan_count,
            batch_size=args.batch_size,
        )
    except Exception as exc:
        print(f"ERROR: {redact_secrets(str(exc), creds.secrets())}", file=sys.stderr)
        return 1

    if args.json:
        payload = dataclasses.asdict(summary)
        payload["total_scanned"] = summary.total_scanned
        payload["total_no_ttl"] = summary.total_no_ttl
        payload["total_deleted"] = summary.total_deleted
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(format_summary(summary))
    return 0


if __name__ == "__main__":
    sys.exit(main())
