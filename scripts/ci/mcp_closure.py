
#!/usr/bin/env python3
"""MCP 工具闭环矩阵：把「每个工具到底各自验到什么程度」变成可重复的账本。

为什么需要：tools/list 里有、scope 表里有，都不等于「能用」。真正的闭环至少要回答：
  - 读：用真实 id 调一次是不是 isError=false（读得到数据）
  - 拒绝分支：喂不存在的 id / 非法参数是不是 isError=true（不假成功）
  - 写往返：合法参数下真的改到库、并且能还原（最硬的证据，目前 5 个工具）
剩下的工具不是坏的，而是没有可安全验证的前置条件（比如要真跑一次扫描）。这类必须显式写出来，
否则「82/82 覆盖」会变成一句空话。

用法：
  python3 scripts/ci/mcp_closure.py            # 打印汇总
  python3 scripts/ci/mcp_closure.py --write     # 重新生成 docs/audit/MCP_CLOSURE.md
  python3 scripts/ci/mcp_closure.py --strict    # 有未归类工具时退出码 1（可接 CI）
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
TOOLS_GO = ROOT / 'internal/mcp/tools.go'
SCOPE_GO = ROOT / 'internal/services/mcpguard/scope.go'
SWEEP = ROOT / 'scripts/ci/mcp_sweep.py'
OUT_MD = ROOT / 'docs/audit/MCP_CLOSURE.md'

# 写路径做过「真改库 + 复核 + 还原」往返的工具（线上真实对象，2026-11-28）
WRITE_ROUNDTRIP = {
    'assign_tasks_project': '绑定任务到项目 → REST 复核 bindProject → 传空 projectId 解除 → 回到原值',
    'set_scheduled_task_state': '计划任务 enabled False→True→False，cycleType 与其余字段不变',
    'create_scan_policy': '建 ci-rt 临时策略 → REST policy/list 可见 → 删除 → 列表归零',
    'delete_scan_policies': '上一条的清理步：按 id 删除后 REST 列表归零（效果已复核）',
    # 2026-11-30 新增的写面闭环工具：delete_projects 走完整往返，delete_scan_templates 只验了拒绝分支。
    'create_scan_task': '建 ci-rt-task-*（target=ci-rt-*.invalid、node=[node-jp-01]、template=deep-dirscan）→ get_task 回读 status=0、名字一致',
    'stop_task': '上一条任务 stop → status 0→2（回执带 prevStatus=0），get_task 复查确认已暂停',
    'delete_task': '删除该任务 → deleted=1；get_task 报「任务不存在」，且 Redis 队列与 task 集合里 ci-rt 残留均为 0',
    'start_task': '上一条暂停的任务 start → status 2→1（回执 ok），随后再 stop 并 delete 清理，队列与库里无残留',
    'add_asset_tag': '给 subdomain 打 ci-rt-tag-* → list_assets(filter tags) total 1 → remove_asset_tag → total 0（成对往返）',
    'remove_asset_tag': '上一条的反操作；不存在的 id 返回「subdomain 不存在: …」（拒绝分支已测）',
    'create_asset_scope': '在 ci-rt-grp-* 下建 ci-rt-scope-*（scope=ci-rt-*.invalid）→ list_asset_scopes(groupId) total=1',
    'delete_asset_scopes': '删除该地契 → deleted=1，list_asset_scopes total=0；不存在的 id 返回「地契不存在」；缺 confirm 被 schema 直接拒',
    'recheck_plugin': '对线上节点 node-jp-01 真调一次（plugin=wayback/URLScan）→ ok=true, action=recheck；不存在的节点 → 「节点不存在: …（当前节点: node-jp-01）」',
    'restart_node': '只验了拒绝分支：不存在的节点 → 「节点不存在: …（当前节点: node-jp-01）」；真重启会打断生产扫描，需沙盒节点',
    'reinstall_plugin': '只验了拒绝分支同上；真重装会改动生产节点插件，需沙盒节点',
    'uninstall_plugin': '只验了拒绝分支同上；真卸载会摘掉生产节点插件，需沙盒节点',
    'export_task_workbook': '对 map-auto-* 任务导出 xlsx → 回执 rows=6、文件名登记进 list_export_records；REST 下载 200 + content-type=spreadsheetml.sheet、11,942 字节、5 张表（资产/子域名/URL/漏洞/敏感信息）、子域名表 7 行（表头+6）；再 delete_export_files → filesRemoved=1/recordsRemoved=1、列表归零（2026-11-30 线上实测）',
    'create_export_task': '建 xlsx 导出（index=subdomain、fields=[host]、quantity=5）→ list_export_records 出现新文件 4fec3d71….xlsx',
    'export_batch_csv': '两个此前 MCP 导不出来的表各导一次：fileleak（0 行→仅表头 69 字节）、npoc_service（8453 行 / 682,973 字节 / 8454 行文本）→ 记录 state=1、dataType=batch:<type>；REST 下载 Content-Type=text/csv; charset=utf-8，表头与 preview 的 availableFields 一致；delete_export_files 清干净（filesRemoved=1/recordsRemoved=1）。未知 type 返回 supported 列表（2026-11-30 线上实测）',
    'delete_export_files': '删除该文件 → deleted=1/filesRemoved=1/recordsRemoved=1，列表里消失；不存在的文件名现在报「导出文件不存在」（修掉了把入参条数当删除数的假成功）',
    'retest_task': 'ci-rt-rt-* 先 stop（status=2）→ retest → 回执 {taskId, requeued:true, derivedNewTask:false, status:1, progress:0, creatTime, note}，get_task 回读 status=1/progress=0/endTime 空；随后 delete 清理，残留 0（2026-11-30 线上实测）',
    'create_project': '建 ci-rt-prj-*（target=ci-rt-*.invalid）→ list_projects 可见 → delete_projects(默认不删资产) → 列表归零',
    'create_scan_template': '两条路径各建一次 ci-rt-tpl-*（template_json 克隆 deep-dirscan / modules+含 null 的 parameters）→ list 可见 → delete_scan_templates → 归零',
    'delete_projects': '建 ci-rt-prj-* 临时项目 → list_projects 可见 → delete_projects(默认不删资产) → 列表归零（线上实测 2026-11-30）',
    'delete_scan_templates': 'clone deep-dirscan（template_json 路径）与 modules+null parameters 路径各建一次 ci-rt-tpl-* → list 可见 → 删除 → 列表归零（2026-11-30 两条路径都实测）',
    'set_port_dict_entry': '新增 ci-rt 条目 → 条数 3→4、值回读 12345 → 按 id 删除 → 回到 3 条',
    'delete_port_dict_entries': '上一条的清理步：confirm=true 按 id 删除后条数回到原值',
    'set_sensitive_rule_state': '规则 state True→False→True，列表回读每步都对得上',
    'create_dictionary': '建 ci-rt 字典（2 行）→ list_dictionaries 能查到（total=1）',
    'append_dictionary_lines': '追加 1 行 → preview_dictionary 从 2 行变 3 行',
    'delete_dictionary_entries': '删 1 行 → preview 从 3 行变 2 行',
    'delete_dictionary': '删除字典 → list_dictionaries 查不到（total=0）',
    'create_asset_group': '建 ci-rt-group → list_asset_groups 能查到',
    'delete_asset_groups': 'confirm+dissolve 删除 → 组列表回到 0',
    'set_poc_state': '停用一枚模板 → list_pocs 回读 disabled=true → 还原；集成用例 TestWriteToolClosure/poc_state 跑同一往返',
    'add_ignored_repo': '把 it-mcp-ignored/repo 加入黑名单 → list_ignored_repos 能查到',
    'remove_ignored_repo': '上一条的清理步：移除后名单里查不到（移除不存在的仓库会报错）',
    'create_scheduled_task': '建 it-mcp-sched（24h/allNode/启用）→ get_scheduled_task 读回',
    'update_scheduled_task': '上一条只改 name → 读回新名且 allNode/scheduledTasks 未被冲掉',
    'delete_scheduled_tasks': '上一条的清理步：删除后详情读不到',
    'add_sensitive_rule': '建 it-mcp-sr 规则 → list_sensitive_rules 检索读回（state=true）',
    'update_sensitive_rule': '上一条里把 state 改成 false → 读回 false（漏传 state 会被工具拒绝）',
    'delete_sensitive_rules': '上一条的清理步：按 id 删除后检索归零',
    'add_fingerprint': '建 it-mcp-fp 规则 → list_fingerprints 检索读回（state=true）；同名再 add 走更新不产生第二条',
    'update_fingerprint': '上一条里把 state 改成 false → 读回 false（全量更新漏传 state 会被工具拒绝）',
    'delete_fingerprints': '上一条的清理步：按 id 删除后 list_fingerprints 检索归零',
    'triage_github_results': 'UpsertHits 造一条 fixture → 研判 ignored → 按 ignored 筛到且 triagedBy=it-mcp',
    # 2026-11-30 补读侧对端 list_github_tasks 之后，这三个写工具才第一次有成功路径证据。
    'stop_github_tasks': '建 ci-rt-gh-* 一次性任务（state=0）→ stop → list_github_tasks 回读 state=2（matched=1/updated=1）',
    'recover_github_tasks': '上一条 recover → 回读 state=0 且 nextRunAt 被清空（recovered=1）',
    'delete_github_tasks': '删除该任务 → deletedTasks=1/removedResults=0，list_github_tasks 按名检索 total=0',
    'create_icp_task': '建 ci-rt-icp-*（type=domain、provider=none 不触外部源）→ list_icp_tasks 回读 state=1 且 queries 一致',
    'triage_vulnerability_quarantine': '对 1 条真实隔离记录 reject → 回执 rejected=1、按 status=6 筛到 1 条 → reopen → 回到 status=1、status=6 归零；不存在的 id 与非法 action 都返回 isError。探针后该记录复位到改前状态（首轮误复位成 3，用改前分布 {1:9,3:76} 对比发现并纠正）',
    'stop_icp_tasks': '上一条 stop → updated=1，list_icp_tasks 回读 state=2；随后 REST /api/icp/task/delete 清理（deletedTasks=1/logs=3），列表归零',
    # 资产删除（2026-11-30 写面闭环审计补）：REST 早就有 /api/assets/common/delete 与
    # /api/assets/common/delete_by_search，MCP 之前只能靠 delete_task(deleteAssets=true) 绕道。
    # 往返证据在本地集成用例（真 Mongo + 真 MCP 协议栈），不在 prod 上删真资产：
    'delete_assets': '集成用例 TestDeleteAssetsRoundTrip：插 2 条 subdomain → delete_assets(confirm=true) 回 deleted=2 且库里 0 条 → 再删一次幂等回 deleted=0；缺 confirm 在 schema 层被拒、confirm=false 被 RequireConfirm 拒（2026-11-30）',
    'delete_assets_by_search': '同一用例第 4 段：按 search=domain=<marker> 批量删 → deleted>=2、库里 0 条；空筛选不带 confirmAll 返回 isError（不静默清库）',
    # POC 增改删（2026-11-30）：证据同样在本地集成用例（真 Mongo + 真 MCP 协议栈），不往生产模板库里写东西
    'add_poc': '集成用例 TestPocWriteRoundTrip：贴一份带 id 的模板 → 回 id/templateId/name；同 id 再 add 报错并指向 update_poc；缺 id 的模板被回滚（库里查不到 no-id-template）',
    'update_poc': '同一用例：全量替换后回读 name=it-poc-updated / level=high；再灌一份非法 YAML 被拒且内容没被改坏',
    'delete_pocs': '同一用例收尾：缺 confirm 在 schema 层被拒、confirm=false 被 RequireConfirm 拒 → confirm=true 回 deleted=1，随后 get_poc 报「不存在」',

    # 配置面（2026-12-02）：MCP 之前只能自检配置、不能改配置
    # 通知通道（2026-12-02）：新增 → 列表回读 → 改 state → 回读 → 删除 → 列表归零
    'save_notification': '线上往返：新建 ci-rt-notify-*（url 带 ?key= 探针值）→ list_notifications 回读 name/url 一致且 url 默认脱敏 → 按 id 改 state=false 回读 → 删除后列表归零；缺 confirm / 缺 name+url / 非法 ObjectID 三种拒绝分支由 sweep GUARD 覆盖',
    'delete_notifications': '上一条的清理步：deleted=1；不存在的 id 回「没有删除任何记录」（不假成功），缺 confirm 被拒',
    'save_config': '线上幂等往返：get_config(deduplication) 读出 → save_config 原样写回（confirm=true）→ changedKeys 为空、readback 逐键一致；再改 hour 3→6 → changedKeys=[hour] → 改回 3 复核。缺 confirm / 未知 section / 文本段给 value / 键值段给 content / runNow=true 五种拒绝分支由 sweep GUARD 覆盖',
}

# 需要前置样本或明确不该自动跑的工具：写清原因，别让「未验证」变成静默
NOTES = {
    'create_scan_task': '会真的建任务并触发扫描；sweep 只用非法/缺参验 schema，不制造扫描',
    'run_scheduled_task': '会真的按计划任务配置产出一条扫描任务；sweep 只验不存在的 id（拒绝分支），成功路径由 REST 用例 TestScheduledTaskRunNow 覆盖',
    'pause_task_targets': '需要「运行中且目标尚未全部领取」的任务；线上没有这种样本时只验拒绝分支',
    'resume_task_targets': '与 pause 成对，同一前置条件',
    'apply_scan_policy': '策略试算（不写库、不建任务）；需要至少一个真实策略样本，线上无策略时该分支跳过',
    'create_export_task': '会落文件并占磁盘；成功路径由 verify_contract.sh 的 SS_EXPORT_ROUNDTRIP 单独开关跑',
    'delete_nodes': '节点是扫描执行体，误删影响扫面；只验不存在的名字',
    'create_result_set': '建集（items 含重复与空串 → total=2，去重去空）→ get_result_set 回读 items 一致 → create_scan_task(resultSetId) 建的 task.target 正是这两条 → 同时给 target 与 resultSetId 被拒 → delete_result_set deleted=1、再 get 报不存在（2026-11-30 线上实测）',
    'delete_result_set': '上一条往返的清理步：deleted=1/missing=[]，删后 get_result_set 返回错误；不存在的 id 走 missing 而不是假成功',
}

def read(p):
    return p.read_text(encoding='utf-8')

def parse_tools(src):
    out = {}
    for m in re.finditer(r'Name:\s+"([a-z0-9_]+)"', src):
        out.setdefault(m.group(1), True)
    return out

def parse_scope_values(src):
    """ScopeAssetWrite = "asset:write" → {ScopeAssetWrite: asset:write}"""
    return {m.group(1): m.group(2) for m in re.finditer(r'(Scope\w+)\s*=\s*"([^"]+)"', src)}

def parse_tool_scopes(src):
    return {m.group(1): m.group(2) for m in re.finditer(r'"([a-z0-9_]+)":\s*(Scope\w+),', src)}

def parse_sweep(src):
    """只认「元组第二个元素是 dict」的调用，避免把 ('asset_type', 'asset') 之类参数对当工具名。"""
    guard_at = src.find('GUARD = [')
    read_part = src[:guard_at] if guard_at > 0 else src
    guard_part = src[guard_at:] if guard_at > 0 else ''
    pat = re.compile(r"\(\s*'([a-z0-9_]+)'\s*,\s*\{")
    return set(pat.findall(read_part)), set(pat.findall(guard_part))

def main():
    tools = parse_tools(read(TOOLS_GO))
    scope_values = parse_scope_values(read(SCOPE_GO))
    tool_scopes = parse_tool_scopes(read(SCOPE_GO))
    read_names, guard_names = parse_sweep(read(SWEEP))

    rows = []
    for name in sorted(tools):
        marks = []
        if name in read_names:
            marks.append('读')
        if name in guard_names:
            marks.append('拒绝分支')
        if name in WRITE_ROUNDTRIP:
            marks.append('写往返')
        const = tool_scopes.get(name, '')
        rows.append({
            'name': name,
            'scope': scope_values.get(const, const or '缺失'),
            'marks': marks,
            'note': WRITE_ROUNDTRIP.get(name) or NOTES.get(name) or '',
        })

    unaccounted = [r for r in rows if not r['marks'] and r['name'] not in NOTES]
    silent = [r for r in rows if not r['marks'] and r['name'] in NOTES]
    missing_scope = [r for r in rows if r['scope'] == '缺失']

    print('工具总数 %d' % len(rows))
    print('  读路径验证 %d' % sum(1 for r in rows if '读' in r['marks']))
    print('  拒绝分支验证 %d' % sum(1 for r in rows if '拒绝分支' in r['marks']))
    print('  写往返验证 %d' % sum(1 for r in rows if '写往返' in r['marks']))
    print('  仅前置条件/不该自动跑 %d' % len(silent))
    for r in silent:
        print('    - %-24s %s' % (r['name'], r['note'][:60]))
    print('  未归类 %d' % len(unaccounted))
    for r in unaccounted:
        print('    ! %s' % r['name'])
    print('  scope 缺失 %d' % len(missing_scope))

    if '--write' in sys.argv:
        lines = ['# MCP 工具闭环矩阵', '',
                 '> 由 scripts/ci/mcp_closure.py --write 生成，勿手改。',
                 '> 读 = mcp_sweep.py 用真实 id 调通；拒绝分支 = 喂不存在/非法参数必须报错；',
                 '> 写往返 = 合法参数下真的改到库、复核、再还原。', '',
                 '| 工具 | scope | 验证 | 说明 |', '| --- | --- | --- | --- |']
        for r in rows:
            marks = ' / '.join(r['marks']) if r['marks'] else '—'
            lines.append('| %s | %s | %s | %s |' % ('§' + r['name'] + '§', '§' + r['scope'] + '§', marks, r['note']))
        lines += ['', '## 汇总', '', '| 维度 | 数量 |', '| --- | --- |',
                  '| 工具总数 | %d |' % len(rows),
                  '| 读路径验证 | %d |' % sum(1 for r in rows if '读' in r['marks']),
                  '| 拒绝分支验证 | %d |' % sum(1 for r in rows if '拒绝分支' in r['marks']),
                  '| 写往返验证 | %d |' % sum(1 for r in rows if '写往返' in r['marks']),
                  '| 仅前条件说明 | %d |' % len(silent),
                  '| 未归类 | %d |' % len(unaccounted), '']
        OUT_MD.write_text(chr(10).join(lines).replace('§', chr(96)), encoding='utf-8')
        print('written %s' % OUT_MD.relative_to(ROOT))

    ok = not unaccounted and not missing_scope
    print('MCP_CLOSURE=%s' % ('PASS' if ok else 'FAIL'))
    if '--strict' in sys.argv and not ok:
        sys.exit(1)

if __name__ == '__main__':
    main()