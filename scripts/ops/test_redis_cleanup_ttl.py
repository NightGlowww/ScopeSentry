#!/usr/bin/env python3
"""Unit tests for scripts/ops/redis_cleanup_ttl.py."""
from __future__ import annotations

import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from typing import Dict, List, Optional, Sequence, Set, Tuple

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import redis_cleanup_ttl as mod  # noqa: E402


class FakeExec:
    """Scriptable subprocess.run replacement for testing CommandRunner & Docker clients."""

    def __init__(self, handler):
        self.handler = handler
        self.calls: List[Tuple[List[str], Optional[str]]] = []

    def __call__(self, cmd, input=None, capture_output=True, text=True, timeout=None):
        self.calls.append((list(cmd), input))
        rc, out, err = self.handler(cmd, input)
        return subprocess.CompletedProcess(cmd, rc, stdout=out, stderr=err)


class FakeRedisClient:
    def __init__(
        self,
        keys_by_pattern: Dict[str, List[str]],
        ttls: Dict[str, int],
        running_ids: Set[str],
        mem_before: Tuple[int, str] = (10_000_000, "9.54M"),
        mem_after: Tuple[int, str] = (4_000_000, "3.81M"),
    ):
        self.keys_by_pattern = keys_by_pattern
        self.ttls = ttls
        self.running_ids = running_ids
        self.mem_before = mem_before
        self.mem_after = mem_after
        self.deleted: List[str] = []
        self.expired: List[Tuple[str, int]] = []
        self._mem_calls = 0

    def scan_pattern(self, pattern: str, count: int = 500) -> List[str]:
        return list(self.keys_by_pattern.get(pattern, []))

    def get_ttls(self, keys: Sequence[str], batch_size: int = 500) -> Dict[str, int]:
        return {k: self.ttls[k] for k in keys if k in self.ttls}

    def get_running_task_ids(self) -> Set[str]:
        return set(self.running_ids)

    def delete_keys(self, keys: Sequence[str], batch_size: int = 200) -> int:
        self.deleted.extend(keys)
        return len(keys)

    def expire_keys(self, keys: Sequence[str], ttl_seconds: int, batch_size: int = 200) -> int:
        for k in keys:
            self.expired.append((k, ttl_seconds))
        return len(keys)

    def get_memory_info(self) -> Tuple[Optional[int], str]:
        self._mem_calls += 1
        if self._mem_calls == 1:
            return self.mem_before
        return self.mem_after


class FakeMongoClient:
    def __init__(self, statuses: Dict[str, Optional[int]]):
        self.statuses = statuses
        self.queried_ids: List[str] = []

    def fetch_task_statuses(self, task_ids: Sequence[str], batch_size: int = 500) -> Dict[str, Optional[int]]:
        self.queried_ids = list(task_ids)
        return {tid: self.statuses[tid] for tid in task_ids if tid in self.statuses}


class TestClassificationAndExtraction(unittest.TestCase):
    def test_extract_task_id(self):
        self.assertEqual(mod.extract_task_id("TaskInfo:tmp:6b180fb9bca012448b02654d", "TaskInfo:tmp:"), "6b180fb9bca012448b02654d")
        self.assertEqual(mod.extract_task_id("TaskInfo:time:abc", "TaskInfo:time:"), "abc")
        self.assertEqual(mod.extract_task_id("TaskInfo:progdone:abc", "TaskInfo:progdone:"), "abc")
        self.assertEqual(mod.extract_task_id("TaskInfo:start:abc", "TaskInfo:start:"), "abc")
        self.assertEqual(mod.extract_task_id("TaskInfo:tmp:", "TaskInfo:tmp:"), "")
        self.assertEqual(mod.extract_task_id("other:abc", "TaskInfo:tmp:"), "")

    def test_classify_running_set_overrides_mongo_terminal(self):
        cls = mod.classify_key(
            "TaskInfo:tmp:id1",
            "TaskInfo:tmp:",
            active_running_ids={"id1"},
            mongo_statuses={"id1": 3},
        )
        self.assertEqual(cls.action, "skip_active")
        self.assertTrue(cls.in_running_set)

    def test_classify_mongo_statuses(self):
        for status, want in [
            (0, "skip_active"),
            (1, "skip_active"),
            (2, "expire_paused"),
            (3, "delete_terminal"),
            (4, "delete_terminal"),
            (99, "skip_unknown"),
        ]:
            cls = mod.classify_key(
                f"TaskInfo:time:t{status}",
                "TaskInfo:time:",
                active_running_ids=set(),
                mongo_statuses={f"t{status}": status},
            )
            self.assertEqual(cls.action, want, f"status={status}")

    def test_classify_missing_in_mongo_deletes(self):
        cls = mod.classify_key(
            "TaskInfo:tmp:gone123",
            "TaskInfo:tmp:",
            active_running_ids=set(),
            mongo_statuses={},
        )
        self.assertEqual(cls.action, "delete_missing")


class TestRunCleanup(unittest.TestCase):
    def _sample_fixtures(self):
        keys_by_pattern = {
            "TaskInfo:tmp:*": [
                "TaskInfo:tmp:active_mongo_0",
                "TaskInfo:tmp:active_running_set",
                "TaskInfo:tmp:term_3",
                "TaskInfo:tmp:missing_1",
                "TaskInfo:tmp:already_has_ttl",
            ],
            "TaskInfo:time:*": [
                "TaskInfo:time:term_4",
                "TaskInfo:time:paused_2",
            ],
            "TaskInfo:progdone:*": [
                "TaskInfo:progdone:active_mongo_1",
                "TaskInfo:progdone:term_3",
            ],
            "TaskInfo:start:*": [
                "TaskInfo:start:paused_2",
                "TaskInfo:start:vanished_ttl_minus2",
            ],
        }
        ttls = {
            "TaskInfo:tmp:active_mongo_0": -1,
            "TaskInfo:tmp:active_running_set": -1,
            "TaskInfo:tmp:term_3": -1,
            "TaskInfo:tmp:missing_1": -1,
            "TaskInfo:tmp:already_has_ttl": 3600,
            "TaskInfo:time:term_4": -1,
            "TaskInfo:time:paused_2": -1,
            "TaskInfo:progdone:active_mongo_1": -1,
            "TaskInfo:progdone:term_3": -1,
            "TaskInfo:start:paused_2": -1,
            "TaskInfo:start:vanished_ttl_minus2": -2,
        }
        statuses: Dict[str, Optional[int]] = {
            "active_mongo_0": 0,
            "active_mongo_1": 1,
            "active_running_set": 4,  # still in runningTasks -> must skip!
            "paused_2": 2,
            "term_3": 3,
            "term_4": 4,
            # missing_1 intentionally omitted
        }
        return keys_by_pattern, ttls, {"active_running_set"}, statuses

    def test_dry_run_makes_no_mutations_and_summarizes(self):
        keys_by_pattern, ttls, running_ids, statuses = self._sample_fixtures()
        rc = FakeRedisClient(keys_by_pattern, ttls, running_ids)
        mc = FakeMongoClient(statuses)

        summary, _ = mod.run_cleanup(rc, mc, apply=False)

        self.assertEqual(summary.mode, "DRY-RUN")
        self.assertEqual(summary.total_scanned, 11)
        self.assertEqual(summary.total_no_ttl, 9)
        self.assertEqual(summary.no_ttl_by_prefix["TaskInfo:tmp:"], 4)
        self.assertEqual(summary.no_ttl_by_prefix["TaskInfo:time:"], 2)
        self.assertEqual(summary.no_ttl_by_prefix["TaskInfo:progdone:"], 2)
        self.assertEqual(summary.no_ttl_by_prefix["TaskInfo:start:"], 1)
        self.assertEqual(summary.deleted_terminal, 3)  # tmp:term_3, time:term_4, progdone:term_3
        self.assertEqual(summary.deleted_missing, 1)   # tmp:missing_1
        self.assertEqual(summary.expired_paused, 2)    # time:paused_2, start:paused_2
        self.assertEqual(summary.skipped_active, 3)    # active_mongo_0, active_running_set, active_mongo_1
        self.assertEqual(rc.deleted, [])
        self.assertEqual(rc.expired, [])
        self.assertEqual(summary.memory_before_bytes, 10_000_000)
        self.assertEqual(summary.memory_after_bytes, 10_000_000)

        rendered = mod.format_summary(summary)
        self.assertIn("DRY-RUN", rendered)
        self.assertIn("Deleted (planned): 4", rendered)
        self.assertIn("Expired 7d/604800s (planned, paused): 2", rendered)
        self.assertIn("Skipped (active", rendered)

    def test_apply_executes_del_and_expire_and_reads_memory_after(self):
        keys_by_pattern, ttls, running_ids, statuses = self._sample_fixtures()
        rc = FakeRedisClient(keys_by_pattern, ttls, running_ids)
        mc = FakeMongoClient(statuses)

        summary, _ = mod.run_cleanup(rc, mc, apply=True)

        self.assertEqual(summary.mode, "APPLY")
        self.assertEqual(
            set(rc.deleted),
            {
                "TaskInfo:tmp:term_3",
                "TaskInfo:tmp:missing_1",
                "TaskInfo:time:term_4",
                "TaskInfo:progdone:term_3",
            },
        )
        self.assertEqual(
            set(rc.expired),
            {
                ("TaskInfo:time:paused_2", 604800),
                ("TaskInfo:start:paused_2", 604800),
            },
        )
        self.assertEqual(summary.memory_before_bytes, 10_000_000)
        self.assertEqual(summary.memory_after_bytes, 4_000_000)

        rendered = mod.format_summary(summary)
        self.assertIn("delta=-6000000 bytes", rendered)


class TestDockerClientsAndParsers(unittest.TestCase):
    def test_scan_pattern_cursor_pagination_and_dedup(self):
        def handler(cmd, stdin):
            idx = cmd.index("SCAN")
            cursor = cmd[idx + 1]
            if cursor == "0":
                return 0, "42\nTaskInfo:tmp:a\nTaskInfo:tmp:b\n", ""
            return 0, "0\nTaskInfo:tmp:b\nTaskInfo:tmp:c\n", ""

        runner = mod.CommandRunner(exec_fn=FakeExec(handler))
        rc = mod.RedisDockerClient(runner, "scopesentry-redis", mod.Credentials())
        got = rc.scan_pattern("TaskInfo:tmp:*", count=2)
        self.assertEqual(got, ["TaskInfo:tmp:a", "TaskInfo:tmp:b", "TaskInfo:tmp:c"])

    def test_get_ttls_batches_and_escapes_keys(self):
        seen_stdin: List[str] = []

        def handler(cmd, stdin):
            seen_stdin.append(stdin or "")
            lines = (stdin or "").strip().splitlines()
            if len(lines) == 2:
                return 0, "-1\n300\n", ""
            return 0, "-2\n", ""

        runner = mod.CommandRunner(exec_fn=FakeExec(handler))
        rc = mod.RedisDockerClient(runner, "scopesentry-redis", mod.Credentials())
        got = rc.get_ttls(["TaskInfo:tmp:a", 'TaskInfo:tmp:b"c', "TaskInfo:tmp:d"], batch_size=2)
        self.assertEqual(got, {"TaskInfo:tmp:a": -1, 'TaskInfo:tmp:b"c': 300, "TaskInfo:tmp:d": -2})
        self.assertIn('TTL "TaskInfo:tmp:b\\"c"', seen_stdin[0])

    def test_get_running_task_ids_filters_non_sets(self):
        def handler(cmd, stdin):
            if "SCAN" in cmd:
                return 0, "0\nnode:n1:runningTasks\nnode:n2:runningTasks\n", ""
            if "TYPE" in cmd:
                return (0, "set\n", "") if "n1" in cmd[-1] else (0, "string\n", "")
            if "SMEMBERS" in cmd:
                return 0, "idA\nidB\n", ""
            return 1, "", "unexpected"

        runner = mod.CommandRunner(exec_fn=FakeExec(handler))
        rc = mod.RedisDockerClient(runner, "scopesentry-redis", mod.Credentials())
        self.assertEqual(rc.get_running_task_ids(), {"idA", "idB"})

    def test_get_memory_info(self):
        def handler(cmd, stdin):
            return 0, "# Memory\nused_memory:1234567\nused_memory_human:1.18M\n", ""

        runner = mod.CommandRunner(exec_fn=FakeExec(handler))
        rc = mod.RedisDockerClient(runner, "scopesentry-redis", mod.Credentials())
        self.assertEqual(rc.get_memory_info(), (1234567, "1.18M"))

    def test_build_mongo_status_js_handles_hex_and_nonhex_safely(self):
        oid = "6b180fb9bca012448b02654d"
        js = mod.build_mongo_status_js([oid, "not-an-oid"])
        self.assertIn(f'["{oid}"]', js)
        self.assertIn("TASK_STATUS_JSON=", js)
        # Ensure non-hex string is only in strIds, not hexIds passed to ObjectId(...)
        first_line = js.splitlines()[0]
        self.assertNotIn("not-an-oid", first_line)

    def test_parse_mongo_status_output_ignores_noise(self):
        raw = "some mongosh warning\nTASK_STATUS_JSON={\"abc\":4,\"def\":3}\n"
        self.assertEqual(mod.parse_mongo_status_output(raw), {"abc": 4, "def": 3})


class TestCredentialsAndSecretRedaction(unittest.TestCase):
    def test_parse_config_yaml_and_redis_conf(self):
        yaml_text = """
redis:
  ip: 127.0.0.1
  password: "r-secret#1"
mongodb:
  user: ss_admin
  password: 'm-secret'
  database: ScopeSentry
"""
        parsed = mod.parse_config_yaml_credentials(yaml_text)
        self.assertEqual(parsed["redis_password"], "r-secret#1")
        self.assertEqual(parsed["mongo_user"], "ss_admin")
        self.assertEqual(parsed["mongo_password"], "m-secret")
        self.assertEqual(parsed["mongo_db"], "ScopeSentry")

        conf = "# comment\nrequirepass my-redis-pw\n"
        self.assertEqual(mod.parse_redis_conf_password(conf), "my-redis-pw")

    def test_resolve_credentials_from_env_file_and_docker_inspect(self):
        with tempfile.NamedTemporaryFile("w", suffix=".env", delete=False) as fh:
            fh.write("SS_REDIS_PASS=from_env_file\n")
            env_path = fh.name
        try:
            def handler(cmd, stdin):
                if cmd[:2] == ["docker", "inspect"] and "scopesentry-mongodb" in cmd:
                    return 0, json.dumps(["MONGO_INITDB_ROOT_USERNAME=muser", "MONGO_INITDB_ROOT_PASSWORD=mpass"]), ""
                return 0, "", ""

            runner = mod.CommandRunner(exec_fn=FakeExec(handler))
            creds = mod.resolve_credentials(
                runner=runner,
                redis_container="scopesentry-redis",
                mongo_container="scopesentry-mongodb",
                server_container="scope-sentry",
                env_file=env_path,
                environ={},
            )
            self.assertEqual(creds.redis_password, "from_env_file")
            self.assertEqual(creds.mongo_user, "muser")
            self.assertEqual(creds.mongo_password, "mpass")
        finally:
            os.unlink(env_path)

    def test_error_output_never_leaks_secrets(self):
        secret = "super-secret-password-999"

        def handler(cmd, stdin):
            return 1, "", f"auth failed using {secret}"

        runner = mod.CommandRunner(exec_fn=FakeExec(handler))
        with self.assertRaises(RuntimeError) as ctx:
            runner.run(["docker", "exec", "-e", f"REDISCLI_AUTH={secret}", "c"], secrets=[secret])
        self.assertNotIn(secret, str(ctx.exception))
        self.assertIn("***", str(ctx.exception))


class TestCLI(unittest.TestCase):
    def test_main_json_dry_run_default(self):
        orig_runner = mod.CommandRunner
        orig_resolve = mod.resolve_credentials
        orig_redis = mod.RedisDockerClient
        orig_mongo = mod.MongoDockerClient
        try:
            mod.resolve_credentials = lambda **kwargs: mod.Credentials()
            mod.RedisDockerClient = lambda runner, container, creds: FakeRedisClient(
                {"TaskInfo:tmp:*": ["TaskInfo:tmp:t1"], "TaskInfo:time:*": [], "TaskInfo:progdone:*": [], "TaskInfo:start:*": []},
                {"TaskInfo:tmp:t1": -1},
                set(),
            )
            mod.MongoDockerClient = lambda runner, container, creds: FakeMongoClient({"t1": 4})

            out = io.StringIO()
            err = io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                rc = mod.main(["--json"])
            self.assertEqual(rc, 0)
            data = json.loads(out.getvalue())
            self.assertEqual(data["mode"], "DRY-RUN")
            self.assertEqual(data["deleted_terminal"], 1)
            self.assertEqual(data["total_deleted"], 1)
        finally:
            mod.CommandRunner = orig_runner
            mod.resolve_credentials = orig_resolve
            mod.RedisDockerClient = orig_redis
            mod.MongoDockerClient = orig_mongo


if __name__ == "__main__":
    unittest.main(verbosity=2)
