#!/usr/bin/env python3
"""consolidate_projects.py 单元测试（纯标准库，离线可跑）。"""

import json
import os
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

import consolidate_projects as cp  # noqa: E402
import mapping_feeder as mf  # noqa: E402


def _seq_id_gen():
    state = {"n": 0}

    def _gen():
        state["n"] += 1
        return f"{state['n']:024x}"

    return _gen


class TestHuntdeckParsing(unittest.TestCase):
    def test_standard_and_batch_suffix(self):
        self.assertEqual(
            cp.parse_huntdeck_task_name("huntdeck-bugcrowd-origin-energy-20261121-084515"),
            ("bugcrowd", "origin-energy"),
        )
        self.assertEqual(
            cp.parse_huntdeck_task_name("huntdeck-bugcrowd-origin-energy-20261121-084515-2"),
            ("bugcrowd", "origin-energy"),
        )
        self.assertEqual(
            cp.parse_huntdeck_task_name("huntdeck-intigriti-superdrug-20261126-214221"),
            ("intigriti", "superdrug"),
        )

    def test_digits_in_slug_and_date_only_and_bare(self):
        self.assertEqual(
            cp.parse_huntdeck_task_name("huntdeck-hackerone-acme-v2-20261126-214221"),
            ("hackerone", "acme-v2"),
        )
        self.assertEqual(
            cp.parse_huntdeck_task_name("huntdeck-intigriti-atolls-20261126"),
            ("intigriti", "atolls"),
        )
        self.assertEqual(
            cp.parse_huntdeck_task_name("huntdeck-yeswehack-vinted"),
            ("yeswehack", "vinted"),
        )

    def test_non_huntdeck_names_return_none(self):
        for name in ("map-auto-1732800000-0", "giant-1732800000-0", "etoro-scan-1", "huntdeck-only"):
            self.assertIsNone(cp.parse_huntdeck_task_name(name), name)


class TestRootDomainExtraction(unittest.TestCase):
    def test_psl_urls_wildcards_and_garbage(self):
        self.assertEqual(cp.extract_root_domain("api.v2.etoro.com"), "etoro.com")
        self.assertEqual(cp.extract_root_domain("sub.bbc.co.uk"), "bbc.co.uk")
        self.assertEqual(cp.extract_root_domain("https://portal.felixforus.ca:8443/login?a=1"), "felixforus.ca")
        self.assertEqual(cp.extract_root_domain("*.sub.vinted.com"), "vinted.com")
        self.assertEqual(cp.extract_root_domain("1.2.3.4"), "1.2.3.4")
        self.assertEqual(cp.extract_root_domain("10.0.0.0/8"), "")
        self.assertEqual(cp.extract_root_domain("ci-rt-20261130030603.invalid"), "")
        self.assertEqual(cp.extract_root_domain("co.uk"), "")
        self.assertEqual(cp.extract_root_domain("CMP:Acme Corp"), "")

    def test_multiline_target_dedup(self):
        raw = "# header\nhttps://a.etoro.com\n*.b.etoro.com, api.bbc.co.uk\nci-rt-1.invalid\n"
        self.assertEqual(cp.extract_root_domains_from_target(raw), ["etoro.com", "bbc.co.uk"])


class TestConsolidationPlan(unittest.TestCase):
    def _sample_db(self):
        projects = [
            {
                "_id": "6afb1e2ee3460b716c5723fa",
                "name": "etoro-2026-11",
                "tag": "custom",
                "root_domains": ["etoro.com"],
                "AssetCount": 10,
            },
            {
                "_id": "6afad734e3460b716c5723f7",
                "name": "artex-own-infra",
                "tag": "own",
                "root_domains": ["artex.io"],
                "AssetCount": 5,
            },
            {
                "_id": "6b0c779b89938d3b2951ac82",
                "name": "ci-rt-proj-20261130030603",
                "tag": "ci",
                "root_domains": ["ci-rt-20261130030603.invalid"],
                "AssetCount": 0,
            },
        ]
        target_docs = [
            {"id": "6afb1e2ee3460b716c5723fa", "target": "etoro.com"},
            {"id": "6afad734e3460b716c5723f7", "target": "artex.io"},
            {"id": "000000000000000000000000", "target": "orphan.example"},
            {"id": "6b0c779b89938d3b2951ac82", "target": "ci-rt-20261130030603.invalid"},
        ]
        tasks = [
            # 已绑定合法项目：应保留不动
            {"_id": "t001", "name": "etoro-prebound", "bindProject": "6afb1e2ee3460b716c5723fa", "target": "etoro.com"},
            # 显式前缀
            {"_id": "t002", "name": "etoro-20261201", "bindProject": "", "target": "www.etoro.com"},
            {"_id": "t003", "name": "artex-scan-1", "bindProject": "", "target": "10.0.0.1"},
            # HuntDeck 程序 1：两条任务合并到同一项目
            {
                "_id": "t004",
                "name": "huntdeck-bugcrowd-origin-energy-20261121-084515",
                "bindProject": "",
                "target": "https://api.originenergy.com.au",
            },
            {
                "_id": "t005",
                "name": "huntdeck-bugcrowd-origin-energy-20261121-084515-2",
                "bindProject": "",
                "target": "portal.originenergy.com.au\norigindigital.com.au",
            },
            # HuntDeck 程序 2 与 3 刻意共享一个根域 shared-partner.com，用于测试歧义跳过
            {
                "_id": "t006",
                "name": "huntdeck-hackerone-alpha-20261122-010101",
                "bindProject": "",
                "target": "alpha.com\nshared-partner.com",
            },
            {
                "_id": "t007",
                "name": "huntdeck-intigriti-alpha-20261122-020202",
                "bindProject": "",
                "target": "alpha-eu.com\nshared-partner.com",
            },
            # map-auto 无歧义命中 originenergy.com.au
            {
                "_id": "t008",
                "name": "map-auto-1732800001-0",
                "bindProject": "",
                "target": "sub.originenergy.com.au",
            },
            # giant 无歧义命中 alpha.com
            {
                "_id": "t009",
                "name": "giant-1732800002-0",
                "bindProject": "",
                "target": "alpha.com\nwww.alpha.com",
            },
            # map-auto 命中共享根域 shared-partner.com -> 歧义，必须跳过
            {
                "_id": "t010",
                "name": "map-auto-1732800003-0",
                "bindProject": "",
                "target": "api.shared-partner.com",
            },
            # map-auto 跨两个不同项目根域 -> 歧义，必须跳过
            {
                "_id": "t011",
                "name": "map-auto-1732800004-0",
                "bindProject": "",
                "target": "etoro.com\nartex.io",
            },
            # 未命中且之前挂在 CI 脏项目上 -> 清理 bindProject=""
            {
                "_id": "t012",
                "name": "map-auto-1732800005-0",
                "bindProject": "6b0c779b89938d3b2951ac82",
                "target": "unknown-domain.org",
            },
        ]
        return projects, target_docs, tasks

    def test_garbage_filtering_and_preservation(self):
        projects, targets, tasks = self._sample_db()
        plan = cp.build_consolidation_plan(projects, targets, tasks, id_generator=_seq_id_gen())

        self.assertEqual(plan.garbage_project_ids, ["6b0c779b89938d3b2951ac82"])
        self.assertEqual(plan.garbage_project_names, ["ci-rt-proj-20261130030603"])
        self.assertEqual(
            set(plan.garbage_target_ids),
            {"000000000000000000000000", "6b0c779b89938d3b2951ac82"},
        )
        preserved_ids = {p["id"] for p in plan.preserved_projects}
        self.assertEqual(preserved_ids, {"6afb1e2ee3460b716c5723fa", "6afad734e3460b716c5723f7"})

    def test_huntdeck_creation_disambiguation_and_task_binding(self):
        projects, targets, tasks = self._sample_db()
        plan = cp.build_consolidation_plan(projects, targets, tasks, id_generator=_seq_id_gen())

        # 新建 3 个 HuntDeck 项目：origin-energy / hackerone alpha / intigriti alpha（同名不同平台不撞名）
        self.assertEqual(len(plan.created_projects), 3)
        names = {p["name"] for p in plan.created_projects}
        self.assertEqual(len(names), 3)
        self.assertIn("origin-energy", names)
        self.assertIn("alpha", names)
        self.assertIn("intigriti-alpha", names)

        by_name = {p["name"]: p for p in plan.created_projects}
        self.assertEqual(by_name["origin-energy"]["tag"], "bugcrowd")
        self.assertEqual(
            by_name["origin-energy"]["root_domains"],
            ["origindigital.com.au", "originenergy.com.au"],
        )

        # 验证任务绑定映射
        bind_map = {b["id"]: b["bindProject"] for b in plan.task_bindings}
        self.assertNotIn("t001", bind_map)  # already_bound
        self.assertEqual(bind_map["t002"], "6afb1e2ee3460b716c5723fa")
        self.assertEqual(bind_map["t003"], "6afad734e3460b716c5723f7")
        self.assertEqual(bind_map["t004"], by_name["origin-energy"]["id"])
        self.assertEqual(bind_map["t005"], by_name["origin-energy"]["id"])
        self.assertEqual(bind_map["t008"], by_name["origin-energy"]["id"])
        self.assertEqual(bind_map["t009"], by_name["alpha"]["id"])
        # 歧义任务不绑定
        self.assertNotIn("t010", bind_map)
        self.assertNotIn("t011", bind_map)
        # 指向脏项目的未匹配任务被清空
        self.assertEqual(bind_map["t012"], "")

        self.assertEqual(plan.task_stats["already_bound"], 1)
        self.assertEqual(plan.task_stats["bound_explicit"], 2)
        self.assertEqual(plan.task_stats["bound_huntdeck"], 4)
        self.assertEqual(plan.task_stats["bound_map"], 1)
        self.assertEqual(plan.task_stats["bound_giant"], 1)
        self.assertEqual(plan.task_stats["ambiguous_skipped"], 2)
        self.assertEqual(plan.task_stats["unmatched"], 1)
        self.assertEqual(plan.task_stats["cleared_garbage"], 1)

        # shared-partner.com 在 ambiguous_roots 中，不在 unambiguous_root_to_project 中
        self.assertIn("shared-partner.com", plan.ambiguous_roots)
        self.assertNotIn("shared-partner.com", plan.unambiguous_root_to_project)
        self.assertEqual(plan.unambiguous_root_to_project["etoro.com"], "6afb1e2ee3460b716c5723fa")

    def test_idempotency(self):
        projects, targets, tasks = self._sample_db()
        plan1 = cp.build_consolidation_plan(projects, targets, tasks, id_generator=_seq_id_gen())

        # 构造 Run 1 落库后的新快照
        projects_after = [dict(p, _id=p["id"]) for p in plan1.all_projects_after]
        targets_by_id = {
            d["id"]: dict(d)
            for d in targets
            if d["id"] not in set(plan1.garbage_target_ids)
        }
        for up in plan1.targets_to_upsert:
            targets_by_id[up["id"]] = dict(up)
        bind_map = {b["id"]: b["bindProject"] for b in plan1.task_bindings}
        tasks_after = []
        for t in tasks:
            tc = dict(t)
            if tc["_id"] in bind_map:
                tc["bindProject"] = bind_map[tc["_id"]]
            tasks_after.append(tc)

        plan2 = cp.build_consolidation_plan(
            projects_after,
            list(targets_by_id.values()),
            tasks_after,
            id_generator=_seq_id_gen(),
        )
        self.assertEqual(plan2.garbage_project_ids, [])
        self.assertEqual(plan2.garbage_target_ids, [])
        self.assertEqual(plan2.created_projects, [])
        self.assertEqual(plan2.updated_projects, [])
        self.assertEqual(plan2.targets_to_upsert, [])
        self.assertEqual(plan2.task_bindings, [])
        # Run 2 中：原已绑定 1 + 首次新绑定 8 = 9 条 already_bound；歧义 2 + 未命中 1 保持不变
        self.assertEqual(plan2.task_stats["already_bound"], 9)
        self.assertEqual(plan2.task_stats["ambiguous_skipped"], 2)
        self.assertEqual(plan2.task_stats["unmatched"], 1)


class TestHuntdeckSqliteAndFlags(unittest.TestCase):
    def test_sqlite_enrichment_and_zero_asset_flag(self):
        with tempfile.NamedTemporaryFile(suffix=".db", delete=False) as fh:
            db_path = fh.name
        try:
            conn = sqlite3.connect(db_path)
            conn.execute(
                "CREATE TABLE programs (id INTEGER PRIMARY KEY, platform TEXT, slug TEXT, name TEXT, scope TEXT)"
            )
            conn.execute(
                "CREATE TABLE scopes (program_id INTEGER, target TEXT, in_scope INTEGER)"
            )
            conn.execute(
                "INSERT INTO programs VALUES (1, 'bugcrowd', 'acme', 'Acme Corp (BC)', '[\"*.acme.com\"]')"
            )
            conn.execute(
                "INSERT INTO programs VALUES (2, 'hackerone', 'unused-prog', 'Unused Program', 'unused.io')"
            )
            conn.execute("INSERT INTO scopes VALUES (1, 'acme-cdn.net', 1)")
            conn.execute("INSERT INTO scopes VALUES (1, 'outofscope.org', 0)")
            conn.commit()
            conn.close()

            loaded = cp.load_huntdeck_programs_from_sqlite(db_path)
            self.assertIn(("bugcrowd", "acme"), loaded)
            self.assertEqual(loaded[("bugcrowd", "acme")]["name"], "Acme Corp (BC)")
            self.assertEqual(
                loaded[("bugcrowd", "acme")]["root_domains"],
                ["acme.com", "acme-cdn.net"],
            )

            tasks = [
                {"_id": "t1", "name": "huntdeck-bugcrowd-acme-20261121-010101", "bindProject": "", "target": "api.acme.com"}
            ]
            plan_default = cp.build_consolidation_plan(
                [], [], tasks, huntdeck_programs=loaded, include_zero_asset_programs=False, id_generator=_seq_id_gen()
            )
            self.assertEqual(len(plan_default.created_projects), 1)
            self.assertEqual(plan_default.created_projects[0]["name"], "Acme Corp (BC)")

            plan_inc = cp.build_consolidation_plan(
                [], [], tasks, huntdeck_programs=loaded, include_zero_asset_programs=True, id_generator=_seq_id_gen()
            )
            self.assertEqual(len(plan_inc.created_projects), 2)
        finally:
            os.unlink(db_path)

    def test_step_f_js_generation_and_backup_and_cli_defaults(self):
        projects, targets, tasks = TestConsolidationPlan()._sample_db()
        plan = cp.build_consolidation_plan(projects, targets, tasks, id_generator=_seq_id_gen())
        self.assertEqual(cp.ASSET_COUNT_COLLECTIONS, ("asset",))
        js = cp._build_step_f_js(plan, apply=False)
        for coll in ("asset", "subdomain", "UrlScan", "vulnerability", "PageMonitoring"):
            self.assertIn(f'"{coll}"', js)
        self.assertIn('"assetCountCollections": ["asset"]', js)
        self.assertIn('"shared-partner.com"', js)
        self.assertIn("AssetCount", js)

        with tempfile.TemporaryDirectory() as tmpdir:
            written = cp.write_backups(tmpdir, projects, targets, tasks)
            self.assertEqual(len(written), 3)
            for p in written:
                self.assertTrue(os.path.isfile(p))
                with open(p, "r", encoding="utf-8") as fh:
                    json.load(fh)

        ap = cp.build_arg_parser()
        args = ap.parse_args([])
        self.assertTrue(args.dry_run)
        self.assertFalse(args.apply)
        self.assertFalse(args.include_zero_asset_programs)

    def test_step_f_js_valid_syntax_and_asset_matching(self):
        if not shutil.which("node"):
            self.skipTest("node not installed")
        projects, targets, tasks = TestConsolidationPlan()._sample_db()
        plan = cp.build_consolidation_plan(projects, targets, tasks, id_generator=_seq_id_gen())
        js_dry = cp._build_step_f_js(plan, apply=False)
        js_apply = cp._build_step_f_js(plan, apply=True)

        etoro_pid = "6afb1e2ee3460b716c5723fa"
        artex_pid = "6afad734e3460b716c5723f7"
        garbage_pid = "6b0c779b89938d3b2951ac82"
        origin_pid = next(p["id"] for p in plan.created_projects if p["name"] == "origin-energy")

        harness = f"""
const vm = require("vm");
function makeHarness(applyScript) {{
  const store = {{
    project: [
      {{ _id: "{etoro_pid}", AssetCount: 0 }},
      {{ _id: "{artex_pid}", AssetCount: 0 }},
      {{ _id: "{origin_pid}", AssetCount: 0 }},
    ],
    asset: [
      {{ _id: "a1", rootDomain: "etoro.com", project: "" }},
      {{ _id: "a2", rootDomain: "sub.originenergy.com.au", project: null }},
      {{ _id: "a3", rootDomain: "shared-partner.com", project: "" }},
      {{ _id: "a4", rootDomain: "unknown.io", project: "{garbage_pid}" }},
      {{ _id: "a5", rootDomain: "etoro.com", project: "{artex_pid}" }},
    ],
    subdomain: [
      {{ _id: "s1", host: "api.etoro.com", project: "" }},
    ],
    UrlScan: [
      {{ _id: "u1", output: "https://portal.originenergy.com.au/login", project: "" }},
    ],
    vulnerability: [],
    PageMonitoring: [
      {{ _id: "pm1", url: "https://www.etoro.com/home", project: "" }},
    ],
  }};

  const normVal = (x) => (x && typeof x === "object" && x._oid) ? x._oid : x;

  function matchVal(val, cond) {{
    const nv = normVal(val);
    const nc = normVal(cond);
    if (nc && typeof nc === "object" && !Array.isArray(nc)) {{
      if (Object.prototype.hasOwnProperty.call(nc, "$exists")) return nc.$exists ? nv !== undefined : nv === undefined;
      if (Object.prototype.hasOwnProperty.call(nc, "$in")) return nc.$in.map(normVal).includes(nv);
      if (Object.prototype.hasOwnProperty.call(nc, "$nin")) return !nc.$nin.map(normVal).includes(nv);
    }}
    return nv === nc;
  }}

  function matchFilter(doc, filter) {{
    if (!filter || Object.keys(filter).length === 0) return true;
    for (const [k, v] of Object.entries(filter)) {{
      if (k === "$and") {{
        if (!v.every(sub => matchFilter(doc, sub))) return false;
      }} else if (k === "$or") {{
        if (!v.some(sub => matchFilter(doc, sub))) return false;
      }} else {{
        if (!matchVal(doc[k], v)) return false;
      }}
    }}
    return true;
  }}

  function makeColl(name) {{
    return {{
      countDocuments(filter) {{
        return store[name].filter(d => matchFilter(d, filter)).length;
      }},
      find(filter) {{
        const rows = store[name].filter(d => matchFilter(d, filter)).map(d => Object.assign({{}}, d));
        let idx = 0;
        return {{
          batchSize() {{ return this; }},
          hasNext() {{ return idx < rows.length; }},
          next() {{ return rows[idx++]; }},
        }};
      }},
      updateMany(filter, update) {{
        let modifiedCount = 0;
        const setObj = (update && update.$set) || {{}};
        for (const d of store[name]) {{
          if (matchFilter(d, filter)) {{
            for (const [k, v] of Object.entries(setObj)) {{
              if (d[k] !== v) {{
                d[k] = v;
                modifiedCount += 1;
              }}
            }}
          }}
        }}
        return {{ modifiedCount }};
      }},
      updateOne(filter, update) {{
        let modifiedCount = 0;
        const setObj = (update && update.$set) || {{}};
        for (const d of store[name]) {{
          if (matchFilter(d, filter)) {{
            for (const [k, v] of Object.entries(setObj)) {{
              d[k] = v;
              modifiedCount = 1;
            }}
            break;
          }}
        }}
        return {{ modifiedCount }};
      }},
      aggregate(pipeline) {{
        let rows = store[name].slice();
        for (const stage of pipeline) {{
          if (stage.$match) rows = rows.filter(d => matchFilter(d, stage.$match));
          if (stage.$group) {{
            const counts = new Map();
            for (const d of rows) {{
              const k = d.project;
              counts.set(k, (counts.get(k) || 0) + 1);
            }}
            rows = Array.from(counts.entries()).map(([_id, n]) => ({{ _id, n }}));
          }}
        }}
        return {{ toArray() {{ return rows; }} }};
      }},
    }};
  }}

  const printed = [];
  const db = {{
    getCollectionNames() {{ return Object.keys(store); }},
    getCollection(name) {{ return makeColl(name); }},
    project: makeColl("project"),
  }};
  const ctx = {{
    db,
    ObjectId: function(s) {{ return {{ _oid: String(s), toString() {{ return this._oid; }} }}; }},
    print: (s) => printed.push(String(s)),
  }};
  vm.runInNewContext(applyScript, ctx);
  const line = printed.find(l => l.startsWith("__CONSOLIDATE_JSON__="));
  return {{ result: JSON.parse(line.slice("__CONSOLIDATE_JSON__=".length)), store }};
}}

const dryOut = makeHarness({json.dumps(js_dry)});
const applyOut = makeHarness({json.dumps(js_apply)});
console.log(JSON.stringify({{ dry: dryOut.result, apply: applyOut.result, store: applyOut.store }}));
"""
        with tempfile.NamedTemporaryFile("w", suffix=".js", delete=False, encoding="utf-8") as fh:
            fh.write(js_apply)
            js_path = fh.name
        try:
            chk = subprocess.run(["node", "--check", js_path], capture_output=True, text=True)
            self.assertEqual(chk.returncode, 0, chk.stderr)
        finally:
            os.unlink(js_path)

        p = subprocess.run(["node", "-"], input=harness, capture_output=True, text=True)
        self.assertEqual(p.returncode, 0, p.stderr)
        out = json.loads(p.stdout)

        dry_asset = out["dry"]["collections"]["asset"]
        apply_asset = out["apply"]["collections"]["asset"]
        self.assertEqual(dry_asset["updated"], 2)
        self.assertEqual(apply_asset["updated"], 2)
        self.assertEqual(apply_asset["ambiguous_skipped"], 1)
        self.assertEqual(apply_asset["cleared_garbage"], 1)
        self.assertEqual(apply_asset["after_stamped"], 3)

        by_id = {d["_id"]: d for d in out["store"]["asset"]}
        self.assertEqual(by_id["a1"]["project"], etoro_pid)
        self.assertEqual(by_id["a2"]["project"], origin_pid)
        self.assertEqual(by_id["a3"]["project"], "")
        self.assertEqual(by_id["a4"]["project"], "")
        self.assertEqual(by_id["a5"]["project"], artex_pid)
        self.assertEqual(out["store"]["subdomain"][0]["project"], etoro_pid)
        self.assertEqual(out["store"]["UrlScan"][0]["project"], origin_pid)
        self.assertEqual(out["store"]["PageMonitoring"][0]["project"], etoro_pid)

        proj_counts = {d["_id"]: d["AssetCount"] for d in out["store"]["project"]}
        self.assertEqual(proj_counts[etoro_pid], 1)
        self.assertEqual(proj_counts[origin_pid], 1)
        self.assertEqual(proj_counts[artex_pid], 1)

    def test_end_to_end_dry_run_and_apply_with_mocked_runner(self):
        projects, targets, tasks = TestConsolidationPlan()._sample_db()
        step_f_mock = {
            "collections": {
                "asset": {"exists": True, "total": 100, "before_stamped": 5, "updated": 80, "cleared_garbage": 0, "ambiguous_skipped": 10, "unmatched": 5, "after_stamped": 85},
                "subdomain": {"exists": True, "total": 50, "before_stamped": 2, "updated": 40, "cleared_garbage": 0, "ambiguous_skipped": 5, "unmatched": 3, "after_stamped": 42},
                "UrlScan": {"exists": True, "total": 20, "before_stamped": 0, "updated": 15, "cleared_garbage": 0, "ambiguous_skipped": 2, "unmatched": 3, "after_stamped": 15},
                "vulnerability": {"exists": True, "total": 4, "before_stamped": 1, "updated": 2, "cleared_garbage": 0, "ambiguous_skipped": 0, "unmatched": 1, "after_stamped": 3},
                "PageMonitoring": {"exists": True, "total": 3, "before_stamped": 0, "updated": 2, "cleared_garbage": 0, "ambiguous_skipped": 0, "unmatched": 1, "after_stamped": 2},
            },
            "projectCounts": {},
            "assetCountUpdated": 5,
        }

        class FakeRunner:
            def __init__(self, *args, **kwargs):
                self.calls = []

            def run_json(self, js_body, timeout=300):
                self.calls.append(js_body)
                if "db.project.find({})" in js_body:
                    return {"projects": projects, "targets": targets, "tasks": tasks}
                if "deletedProjects" in js_body:
                    return {"deletedProjects": 1, "deletedTargets": 2, "createdProjects": 3, "updatedProjects": 0, "upsertedTargets": 3, "updatedTasks": 9}
                return step_f_mock

        fake = FakeRunner()
        with tempfile.TemporaryDirectory() as bdir:
            with mock.patch.object(cp, "MongoshRunner", return_value=fake):
                # dry-run 不写备份也不写库
                rc = cp.main(["--dry-run", "--backup-dir", bdir])
                self.assertEqual(rc, 0)
                self.assertEqual(os.listdir(bdir), [])
                self.assertEqual(len(fake.calls), 2)

                # apply 先写 3 份备份再调写库与 Step F
                fake.calls.clear()
                rc2 = cp.main(["--apply", "--backup-dir", bdir])
                self.assertEqual(rc2, 0)
                self.assertEqual(
                    sorted(os.listdir(bdir)),
                    ["ProjectTargetData.json", "project.json", "task_bind_backup.json"],
                )
                self.assertEqual(len(fake.calls), 3)

    def test_dotenv_credential_resolution_without_hardcoded_secrets(self):
        with tempfile.NamedTemporaryFile("w", suffix=".env", delete=False, encoding="utf-8") as fh:
            fh.write("# comment\nSS_MONGO_PASS=sample_mongo_val\nSS_REDIS_PASS='sample_redis_val'\nSS_ADMIN_PASS=\"sample_admin_val\"\n")
            env_path = fh.name
        try:
            with mock.patch.dict(os.environ, {"SS_ENV_FILE": env_path}, clear=False):
                os.environ.pop("SS_MONGO_PASS", None)
                os.environ.pop("SS_REDIS_PASS", None)
                os.environ.pop("SS_ADMIN_PASS", None)
                self.assertEqual(cp._get_config_value(["SS_MONGO_PASS"]), "sample_mongo_val")
                self.assertEqual(mf._get_secret(["SS_REDIS_PASS"]), "sample_redis_val")
                self.assertEqual(mf._get_secret(["SS_ADMIN_PASS"]), "sample_admin_val")
        finally:
            os.unlink(env_path)

    def test_mongosh_runner_uses_stdin_file_and_line_find(self):
        seen_cmds = []

        def fake_run(cmd, **kwargs):
            seen_cmds.append(cmd)
            return subprocess.CompletedProcess(
                cmd,
                0,
                stdout='ScopeSentry> __CONSOLIDATE_JSON__={"ok": true}\n',
                stderr="",
            )

        with mock.patch.object(cp.subprocess, "run", side_effect=fake_run):
            # 1) mongo_uri branch
            r1 = cp.MongoshRunner(mongo_uri="mongodb://127.0.0.1:27017/ScopeSentry")
            self.assertEqual(r1.run_json("print(1)"), {"ok": True})
            self.assertIn("--file", seen_cmds[-1])
            self.assertIn("/dev/stdin", seen_cmds[-1])

            # 2) local docker exec branch
            r2 = cp.MongoshRunner(db_name="ScopeSentry", container="scopesentry-mongodb")
            self.assertEqual(r2.run_json("print(1)"), {"ok": True})
            self.assertIn("--file", seen_cmds[-1])
            self.assertIn("/dev/stdin", seen_cmds[-1])

            # 3) ssh docker exec branch
            r3 = cp.MongoshRunner(db_name="ScopeSentry", container="scopesentry-mongodb", ssh_host="prod-tx-sh-app-01")
            self.assertEqual(r3.run_json("print(1)"), {"ok": True})
            self.assertIn("--file /dev/stdin", seen_cmds[-1][-1])

    def test_huntdeck_scope_targets_schema_truncated_prefix_and_extra_report(self):
        with tempfile.NamedTemporaryFile(suffix=".db", delete=False) as fh:
            db_path = fh.name
        try:
            conn = sqlite3.connect(db_path)
            conn.execute(
                "CREATE TABLE programs (id INTEGER PRIMARY KEY, platform TEXT, handle TEXT, name TEXT)"
            )
            conn.execute(
                "CREATE TABLE scope_entries (id INTEGER PRIMARY KEY, in_scope INTEGER, removed_at TEXT)"
            )
            conn.execute(
                "CREATE TABLE scope_targets (id INTEGER PRIMARY KEY, program_id INTEGER, scope_entry_id INTEGER, apex TEXT, host TEXT, value TEXT)"
            )
            conn.executemany(
                "INSERT INTO programs VALUES (?, ?, ?, ?)",
                [
                    (1, "bugcrowd", "european-space-agency--esa--vdp-program", "ESA VDP"),
                    (2, "yeswehack", "fdj-united--online-betting-and-gaming", "FDJ United"),
                    (3, "hackerone", "extra-program-no-hd-tasks", "Extra Unlinked Prog"),
                    (4, "bugcrowd", "ambiguous-prefix-long-name-one-1", "Ambig One"),
                    (5, "bugcrowd", "ambiguous-prefix-long-name-two-2", "Ambig Two"),
                ],
            )
            conn.executemany(
                "INSERT INTO scope_entries VALUES (?, ?, ?)",
                [
                    (10, 1, None),   # active in-scope
                    (11, 0, None),   # out of scope
                    (12, 1, "2026-12-01T00:00:00Z"),  # soft-deleted
                    (13, 1, None),   # active in-scope for extra program
                    (14, 1, None),   # active in-scope for FDJ
                ],
            )
            conn.executemany(
                "INSERT INTO scope_targets VALUES (?, ?, ?, ?, ?, ?)",
                [
                    (100, 1, 10, "esa.int", "www.esa.int", "*.esa.int"),
                    (101, 1, 11, "out-of-scope.esa.org", "", ""),
                    (102, 1, 12, "removed.esa.net", "", ""),
                    (103, 2, 14, "fdj.fr", "", ""),
                    (104, 3, 13, "extraprog.io", "api.extraprog.io", ""),
                ],
            )
            conn.commit()
            conn.close()

            loaded = cp.load_huntdeck_programs_from_sqlite(db_path)
            self.assertEqual(
                loaded[("bugcrowd", "european-space-agency--esa--vdp-program")]["root_domains"],
                ["esa.int"],
            )
            self.assertEqual(
                loaded[("hackerone", "extra-program-no-hd-tasks")]["root_domains"],
                ["extraprog.io"],
            )

            # 验证容器无 python3 时回退 docker cp /data/huntdeck.db（忽略 -wal/-shm 报错）
            def fake_container_run(cmd, **kwargs):
                if "python3" in cmd:
                    return subprocess.CompletedProcess(
                        cmd, 126, stdout="", stderr="executable file `python3` not found in $PATH"
                    )
                if "cp" in cmd:
                    src = cmd[cmd.index("cp") + 1]
                    dst = cmd[cmd.index("cp") + 2]
                    if src.endswith("/data/huntdeck.db"):
                        shutil.copyfile(db_path, dst)
                        return subprocess.CompletedProcess(cmd, 0, stdout="", stderr="")
                    return subprocess.CompletedProcess(cmd, 1, stdout="", stderr="No such container:path")
                raise AssertionError(f"unexpected cmd: {cmd}")

            with mock.patch.object(cp.subprocess, "run", side_effect=fake_container_run):
                from_container = cp.load_huntdeck_programs_from_container("huntdeck-huntdeck-1")
            self.assertEqual(from_container, loaded)

            # 32 字符截断 slug 前缀匹配 + 歧义前缀不乱猜 + 未匹配 map-auto/giant 命中额外 DB program 统计
            tasks = [
                {
                    "_id": "hd1",
                    "name": "huntdeck-bugcrowd-european-space-agency--esa--vdp-20261121-084515",
                    "bindProject": "",
                    "target": "portal.esa.int",
                },
                {
                    "_id": "hd2",
                    "name": "huntdeck-yeswehack-fdj-united--online-betting-and-g-20261121-084515",
                    "bindProject": "",
                    "target": "",
                },
                {
                    "_id": "hd_ambig",
                    "name": "huntdeck-bugcrowd-ambiguous-prefix-long-name-20261121-084515",
                    "bindProject": "",
                    "target": "ambig.example",
                },
                {
                    "_id": "m1",
                    "name": "map-auto-1732800010-0",
                    "bindProject": "",
                    "target": "sub.extraprog.io",
                },
                {
                    "_id": "g1",
                    "name": "giant-1732800011-0",
                    "bindProject": "",
                    "target": "extraprog.io",
                },
            ]
            plan = cp.build_consolidation_plan(
                [], [], tasks, huntdeck_programs=loaded, include_zero_asset_programs=False, id_generator=_seq_id_gen()
            )
            created_names = {p["name"] for p in plan.created_projects}
            self.assertIn("ESA VDP", created_names)
            self.assertIn("FDJ United", created_names)
            # 歧义前缀保留其原始截断名而不误合 DB program，且不会为 extra-program-no-hd-tasks 建空壳
            self.assertNotIn("Extra Unlinked Prog", created_names)
            self.assertIn("ambiguous-prefix-long-name", created_names)

            fdj = next(p for p in plan.created_projects if p["name"] == "FDJ United")
            self.assertEqual(fdj["root_domains"], ["fdj.fr"])

            # extra stats 统计到 2 条未匹配任务命中 1 个额外 HuntDeck program
            self.assertEqual(plan.huntdeck_extra_stats["total_programs"], 5)
            self.assertEqual(plan.huntdeck_extra_stats["matched_unmatched_tasks"], 2)
            self.assertEqual(plan.huntdeck_extra_stats["matched_map_tasks"], 1)
            self.assertEqual(plan.huntdeck_extra_stats["matched_giant_tasks"], 1)
            self.assertEqual(plan.huntdeck_extra_stats["distinct_extra_programs"], 1)

            report = cp.format_report(plan, {"collections": {}}, apply=False)
            self.assertIn("HuntDeck DB extra match", report)
            self.assertIn("distinct_extra_programs=1", report)

            # 幂等性：截断 slug 创建的 canonical_name 在第二轮不会重复创建
            projects_after = [dict(p, _id=p["id"]) for p in plan.all_projects_after]
            bind_map = {b["id"]: b["bindProject"] for b in plan.task_bindings}
            tasks_after = [dict(t, bindProject=bind_map.get(t["_id"], t["bindProject"])) for t in tasks]
            plan2 = cp.build_consolidation_plan(
                projects_after, [], tasks_after, huntdeck_programs=loaded, include_zero_asset_programs=False, id_generator=_seq_id_gen()
            )
            self.assertEqual(plan2.created_projects, [])
            self.assertEqual(plan2.updated_projects, [])
            self.assertEqual(plan2.task_bindings, [])
        finally:
            os.unlink(db_path)

    def test_include_matched_huntdeck_programs_and_dedup_guard(self):
        ap = cp.build_arg_parser()
        default_args = ap.parse_args([])
        self.assertFalse(default_args.include_matched_huntdeck_programs)
        enabled_args = ap.parse_args(["--include-matched-huntdeck-programs"])
        self.assertTrue(enabled_args.include_matched_huntdeck_programs)

        existing_projects = [
            {
                "_id": "6afb1e2ee3460b716c5723fa",
                "name": "etoro-2026-11",
                "tag": "custom",
                "root_domains": ["etoro.com"],
                "AssetCount": 10,
            }
        ]
        huntdeck_programs = {
            # 1) 命中历史任务的 HuntDeck DB program（应被提升建项目并绑定 map-auto/giant）
            ("hackerone", "acme"): {
                "platform": "hackerone",
                "slug": "acme",
                "name": "Acme Corp",
                "tag": "hackerone",
                "root_domains": ["acme.com", "acme.io"],
            },
            # 2) 与已有项目 etoro-2026-11 共享 etoro.com -> 去重护栏必须跳过，保证 etoro.com 不变歧义
            ("bugcrowd", "etoro"): {
                "platform": "bugcrowd",
                "slug": "etoro",
                "name": "eToro",
                "tag": "bugcrowd",
                "root_domains": ["etoro.com", "etoro-labs.com"],
            },
            # 3) 与已有项目同名（大小写不同） -> 去重护栏必须跳过
            ("intigriti", "etoro-dupe"): {
                "platform": "intigriti",
                "slug": "etoro-dupe",
                "name": "ETORO-2026-11",
                "tag": "intigriti",
                "root_domains": ["etoro-eu.com"],
            },
            # 4) 零任务 program -> 不应被创建
            ("yeswehack", "zero-tasks-prog"): {
                "platform": "yeswehack",
                "slug": "zero-tasks-prog",
                "name": "Zero Tasks Prog",
                "tag": "yeswehack",
                "root_domains": ["zerotasks.org"],
            },
        }
        tasks = [
            {"_id": "m_acme", "name": "map-auto-1732800001-0", "bindProject": "", "target": "sub.acme.com"},
            {"_id": "g_acme", "name": "giant-1732800002-0", "bindProject": "", "target": "acme.io"},
            {"_id": "m_etoro_new", "name": "map-auto-1732800003-0", "bindProject": "", "target": "etoro-labs.com"},
            {"_id": "m_etoro_name", "name": "map-auto-1732800004-0", "bindProject": "", "target": "etoro-eu.com"},
            {"_id": "m_etoro_orig", "name": "map-auto-1732800005-0", "bindProject": "", "target": "www.etoro.com"},
        ]

        plan = cp.build_consolidation_plan(
            existing_projects,
            [],
            tasks,
            huntdeck_programs=huntdeck_programs,
            include_zero_asset_programs=False,
            include_matched_huntdeck_programs=True,
            id_generator=_seq_id_gen(),
        )

        # 只创建 Acme Corp（跳过 eToro / ETORO-2026-11 / Zero Tasks Prog）
        self.assertEqual([p["name"] for p in plan.created_projects], ["Acme Corp"])
        acme_pid = plan.created_projects[0]["id"]
        self.assertEqual(plan.created_projects[0]["tag"], "hackerone")
        self.assertEqual(plan.created_projects[0]["root_domains"], ["acme.com", "acme.io"])
        self.assertEqual(
            plan.targets_to_upsert,
            [{"id": acme_pid, "target": "acme.com\nacme.io"}],
        )

        # etoro.com 保持无歧义归属 etoro-2026-11
        self.assertEqual(plan.unambiguous_root_to_project["etoro.com"], "6afb1e2ee3460b716c5723fa")
        self.assertNotIn("etoro.com", plan.ambiguous_roots)

        bind_map = {b["id"]: b["bindProject"] for b in plan.task_bindings}
        self.assertEqual(bind_map["m_acme"], acme_pid)
        self.assertEqual(bind_map["g_acme"], acme_pid)
        self.assertEqual(bind_map["m_etoro_orig"], "6afb1e2ee3460b716c5723fa")
        self.assertNotIn("m_etoro_new", bind_map)
        self.assertNotIn("m_etoro_name", bind_map)

        self.assertEqual(plan.task_stats["bound_map"], 2)
        self.assertEqual(plan.task_stats["bound_giant"], 1)
        self.assertEqual(plan.task_stats["unmatched"], 2)
        self.assertEqual(plan.huntdeck_extra_stats["promoted_projects"], 1)
        self.assertEqual(plan.huntdeck_extra_stats["skipped_dedup"], 2)

        # 幂等重跑：Acme Corp 已存在且任务已绑定，第二轮不再创建/修改
        projects_after = [dict(p, _id=p["id"]) for p in plan.all_projects_after]
        tasks_after = [dict(t, bindProject=bind_map.get(t["_id"], t["bindProject"])) for t in tasks]
        plan2 = cp.build_consolidation_plan(
            projects_after,
            plan.targets_to_upsert,
            tasks_after,
            huntdeck_programs=huntdeck_programs,
            include_zero_asset_programs=False,
            include_matched_huntdeck_programs=True,
            id_generator=_seq_id_gen(),
        )
        self.assertEqual(plan2.created_projects, [])
        self.assertEqual(plan2.task_bindings, [])


if __name__ == "__main__":
    unittest.main(verbosity=2)
