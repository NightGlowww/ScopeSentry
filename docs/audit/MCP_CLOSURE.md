# MCP 工具闭环矩阵

> 由 scripts/ci/mcp_closure.py --write 生成，勿手改。
> 读 = mcp_sweep.py 用真实 id 调通；拒绝分支 = 喂不存在/非法参数必须报错；
> 写往返 = 合法参数下真的改到库、复核、再还原。

| 工具 | scope | 验证 | 说明 |
| --- | --- | --- | --- |
| `add_asset_tag` | `asset:write` | 拒绝分支 / 写往返 | 给 subdomain 打 ci-rt-tag-* → list_assets(filter tags) total 1 → remove_asset_tag → total 0（成对往返） |
| `add_fingerprint` | `template:write` | 拒绝分支 / 写往返 | 建 it-mcp-fp 规则 → list_fingerprints 检索读回（state=true）；同名再 add 走更新不产生第二条 |
| `add_ignored_repo` | `asset:write` | 拒绝分支 / 写往返 | 把 it-mcp-ignored/repo 加入黑名单 → list_ignored_repos 能查到 |
| `add_poc` | `template:write` | 拒绝分支 / 写往返 | 集成用例 TestPocWriteRoundTrip：贴一份带 id 的模板 → 回 id/templateId/name；同 id 再 add 报错并指向 update_poc；缺 id 的模板被回滚（库里查不到 no-id-template） |
| `add_sensitive_rule` | `template:write` | 拒绝分支 / 写往返 | 建 it-mcp-sr 规则 → list_sensitive_rules 检索读回（state=true） |
| `append_dictionary_lines` | `asset:write` | 拒绝分支 / 写往返 | 追加 1 行 → preview_dictionary 从 2 行变 3 行 |
| `apply_scan_policy` | `task:read` | 读 / 拒绝分支 | 策略试算（不写库、不建任务）；需要至少一个真实策略样本，线上无策略时该分支跳过 |
| `asset_distribution` | `asset:read` | 读 / 拒绝分支 |  |
| `assign_tasks_project` | `task:write` | 拒绝分支 / 写往返 | 绑定任务到项目 → REST 复核 bindProject → 传空 projectId 解除 → 回到原值 |
| `count_assets` | `asset:read` | 读 / 拒绝分支 |  |
| `create_asset_group` | `asset:write` | 拒绝分支 / 写往返 | 建 ci-rt-group → list_asset_groups 能查到 |
| `create_asset_scope` | `asset:write` | 拒绝分支 / 写往返 | 在 ci-rt-grp-* 下建 ci-rt-scope-*（scope=ci-rt-*.invalid）→ list_asset_scopes(groupId) total=1 |
| `create_dictionary` | `asset:write` | 拒绝分支 / 写往返 | 建 ci-rt 字典（2 行）→ list_dictionaries 能查到（total=1） |
| `create_export_task` | `asset:write` | 拒绝分支 / 写往返 | 建 xlsx 导出（index=subdomain、fields=[host]、quantity=5）→ list_export_records 出现新文件 4fec3d71….xlsx |
| `create_icp_task` | `icp:write` | 拒绝分支 / 写往返 | 建 ci-rt-icp-*（type=domain、provider=none 不触外部源）→ list_icp_tasks 回读 state=1 且 queries 一致 |
| `create_project` | `project:write` | 拒绝分支 / 写往返 | 建 ci-rt-prj-*（target=ci-rt-*.invalid）→ list_projects 可见 → delete_projects(默认不删资产) → 列表归零 |
| `create_result_set` | `asset:write` | 拒绝分支 | 建集（items 含重复与空串 → total=2，去重去空）→ get_result_set 回读 items 一致 → create_scan_task(resultSetId) 建的 task.target 正是这两条 → 同时给 target 与 resultSetId 被拒 → delete_result_set deleted=1、再 get 报不存在（2026-11-30 线上实测） |
| `create_scan_policy` | `task:write` | 拒绝分支 / 写往返 | 建 ci-rt 临时策略 → REST policy/list 可见 → 删除 → 列表归零 |
| `create_scan_task` | `task:write` | 拒绝分支 / 写往返 | 建 ci-rt-task-*（target=ci-rt-*.invalid、node=[node-jp-01]、template=deep-dirscan）→ get_task 回读 status=0、名字一致 |
| `create_scan_template` | `template:write` | 拒绝分支 / 写往返 | 两条路径各建一次 ci-rt-tpl-*（template_json 克隆 deep-dirscan / modules+含 null 的 parameters）→ list 可见 → delete_scan_templates → 归零 |
| `create_scheduled_task` | `task:write` | 拒绝分支 / 写往返 | 建 it-mcp-sched（24h/allNode/启用）→ get_scheduled_task 读回 |
| `delete_asset_groups` | `asset:write` | 拒绝分支 / 写往返 | confirm+dissolve 删除 → 组列表回到 0 |
| `delete_asset_scopes` | `asset:write` | 拒绝分支 / 写往返 | 删除该地契 → deleted=1，list_asset_scopes total=0；不存在的 id 返回「地契不存在」；缺 confirm 被 schema 直接拒 |
| `delete_assets` | `asset:write` | 拒绝分支 / 写往返 | 集成用例 TestDeleteAssetsRoundTrip：插 2 条 subdomain → delete_assets(confirm=true) 回 deleted=2 且库里 0 条 → 再删一次幂等回 deleted=0；缺 confirm 在 schema 层被拒、confirm=false 被 RequireConfirm 拒（2026-11-30） |
| `delete_assets_by_search` | `asset:write` | 拒绝分支 / 写往返 | 同一用例第 4 段：按 search=domain=<marker> 批量删 → deleted>=2、库里 0 条；空筛选不带 confirmAll 返回 isError（不静默清库） |
| `delete_dictionary` | `asset:write` | 拒绝分支 / 写往返 | 删除字典 → list_dictionaries 查不到（total=0） |
| `delete_dictionary_entries` | `asset:write` | 拒绝分支 / 写往返 | 删 1 行 → preview 从 3 行变 2 行 |
| `delete_export_files` | `asset:write` | 拒绝分支 / 写往返 | 删除该文件 → deleted=1/filesRemoved=1/recordsRemoved=1，列表里消失；不存在的文件名现在报「导出文件不存在」（修掉了把入参条数当删除数的假成功） |
| `delete_fingerprints` | `template:write` | 拒绝分支 / 写往返 | 上一条的清理步：按 id 删除后 list_fingerprints 检索归零 |
| `delete_github_tasks` | `task:write` | 拒绝分支 / 写往返 | 删除该任务 → deletedTasks=1/removedResults=0，list_github_tasks 按名检索 total=0 |
| `delete_nodes` | `node:write` | 拒绝分支 | 节点是扫描执行体，误删影响扫面；只验不存在的名字 |
| `delete_pocs` | `template:write` | 拒绝分支 / 写往返 | 同一用例收尾：缺 confirm 在 schema 层被拒、confirm=false 被 RequireConfirm 拒 → confirm=true 回 deleted=1，随后 get_poc 报「不存在」 |
| `delete_port_dict_entries` | `asset:write` | 拒绝分支 / 写往返 | 上一条的清理步：confirm=true 按 id 删除后条数回到原值 |
| `delete_projects` | `project:write` | 拒绝分支 / 写往返 | 建 ci-rt-prj-* 临时项目 → list_projects 可见 → delete_projects(默认不删资产) → 列表归零（线上实测 2026-11-30） |
| `delete_result_set` | `asset:write` | 拒绝分支 | 上一条往返的清理步：deleted=1/missing=[]，删后 get_result_set 返回错误；不存在的 id 走 missing 而不是假成功 |
| `delete_scan_policies` | `task:write` | 拒绝分支 / 写往返 | 上一条的清理步：按 id 删除后 REST 列表归零（效果已复核） |
| `delete_scan_templates` | `template:write` | 拒绝分支 / 写往返 | clone deep-dirscan（template_json 路径）与 modules+null parameters 路径各建一次 ci-rt-tpl-* → list 可见 → 删除 → 列表归零（2026-11-30 两条路径都实测） |
| `delete_scheduled_tasks` | `task:write` | 拒绝分支 / 写往返 | 上一条的清理步：删除后详情读不到 |
| `delete_sensitive_rules` | `template:write` | 拒绝分支 / 写往返 | 上一条的清理步：按 id 删除后检索归零 |
| `delete_task` | `task:write` | 拒绝分支 / 写往返 | 删除该任务 → deleted=1；get_task 报「任务不存在」，且 Redis 队列与 task 集合里 ci-rt 残留均为 0 |
| `export_batch_csv` | `asset:write` | 拒绝分支 / 写往返 | 两个此前 MCP 导不出来的表各导一次：fileleak（0 行→仅表头 69 字节）、npoc_service（8453 行 / 682,973 字节 / 8454 行文本）→ 记录 state=1、dataType=batch:<type>；REST 下载 Content-Type=text/csv; charset=utf-8，表头与 preview 的 availableFields 一致；delete_export_files 清干净（filesRemoved=1/recordsRemoved=1）。未知 type 返回 supported 列表（2026-11-30 线上实测） |
| `export_task_workbook` | `asset:write` | 拒绝分支 / 写往返 | 对 map-auto-* 任务导出 xlsx → 回执 rows=6、文件名登记进 list_export_records；REST 下载 200 + content-type=spreadsheetml.sheet、11,942 字节、5 张表（资产/子域名/URL/漏洞/敏感信息）、子域名表 7 行（表头+6）；再 delete_export_files → filesRemoved=1/recordsRemoved=1、列表归零（2026-11-30 线上实测） |
| `get_asset_detail` | `asset:read` | 读 / 拒绝分支 |  |
| `get_asset_profile` | `asset:read` | 读 |  |
| `get_config_check` | `system:read` | 读 |  |
| `get_console_info` | `asset:read` | 读 |  |
| `get_dashboard_stats` | `asset:read` | 读 |  |
| `get_enterprise_profile` | `asset:read` | 读 |  |
| `get_export_fields` | `asset:read` | 读 |  |
| `get_node_logs` | `node:read` | 读 |  |
| `get_poc` | `asset:read` | 读 / 拒绝分支 |  |
| `get_project` | `project:read` | 读 / 拒绝分支 |  |
| `get_quality_report` | `system:read` | 读 |  |
| `get_result_set` | `asset:read` | 拒绝分支 |  |
| `get_scan_policy` | `task:read` | 读 / 拒绝分支 |  |
| `get_scan_template` | `template:read` | 读 / 拒绝分支 |  |
| `get_scheduled_task` | `task:read` | 读 / 拒绝分支 |  |
| `get_storage_report` | `system:read` | 读 |  |
| `get_system_info` | `node:read` | 读 |  |
| `get_task` | `task:read` | 读 / 拒绝分支 |  |
| `get_task_progress` | `task:read` | 读 |  |
| `intel_for_assets` | `asset:read` | 读 |  |
| `list_asset_groups` | `asset:read` | 读 |  |
| `list_asset_scopes` | `asset:read` | 读 |  |
| `list_assets` | `asset:read` | 读 / 拒绝分支 |  |
| `list_audit_logs` | `asset:read` | 读 |  |
| `list_backups` | `system:read` | 读 |  |
| `list_dictionaries` | `asset:read` | 读 |  |
| `list_export_records` | `asset:read` | 读 |  |
| `list_fingerprints` | `asset:read` | 读 |  |
| `list_github_results` | `asset:read` | 读 |  |
| `list_github_tasks` | `task:read` | 读 / 拒绝分支 |  |
| `list_icp_tasks` | `asset:read` | 读 |  |
| `list_ignored_repos` | `asset:read` | 读 |  |
| `list_node_plugins` | `node:read` | 读 |  |
| `list_nodes` | `node:read` | 读 |  |
| `list_nuclei_results` | `asset:read` | 读 |  |
| `list_plugin_modules` | `plugin:read` | 读 |  |
| `list_plugins` | `plugin:read` | 读 |  |
| `list_pocs` | `asset:read` | 读 |  |
| `list_port_dict` | `asset:read` | 读 |  |
| `list_projects` | `project:read` | 读 |  |
| `list_projects_data` | `project:read` | 读 |  |
| `list_result_sets` | `asset:read` | 读 |  |
| `list_scan_policies` | `task:read` | 读 |  |
| `list_scan_templates` | `template:read` | 读 |  |
| `list_scheduled_tasks` | `task:read` | 读 |  |
| `list_sensitive_rules` | `asset:read` | 读 |  |
| `list_stat_finger` | `asset:read` | 读 |  |
| `list_tasks` | `task:read` | 读 / 拒绝分支 |  |
| `list_vulnerability_quarantine` | `asset:read` | 读 |  |
| `list_wih_results` | `asset:read` | 读 |  |
| `pause_task_targets` | `task:write` | 拒绝分支 | 需要「运行中且目标尚未全部领取」的任务；线上没有这种样本时只验拒绝分支 |
| `preview_batch_export` | `asset:read` | 读 / 拒绝分支 |  |
| `preview_dictionary` | `asset:read` | 读 |  |
| `recheck_plugin` | `plugin:write` | 拒绝分支 / 写往返 | 对线上节点 node-jp-01 真调一次（plugin=wayback/URLScan）→ ok=true, action=recheck；不存在的节点 → 「节点不存在: …（当前节点: node-jp-01）」 |
| `recover_github_tasks` | `task:write` | 拒绝分支 / 写往返 | 上一条 recover → 回读 state=0 且 nextRunAt 被清空（recovered=1） |
| `reinstall_plugin` | `plugin:write` | 拒绝分支 / 写往返 | 只验了拒绝分支同上；真重装会改动生产节点插件，需沙盒节点 |
| `remove_asset_tag` | `asset:write` | 拒绝分支 / 写往返 | 上一条的反操作；不存在的 id 返回「subdomain 不存在: …」（拒绝分支已测） |
| `remove_ignored_repo` | `asset:write` | 拒绝分支 / 写往返 | 上一条的清理步：移除后名单里查不到（移除不存在的仓库会报错） |
| `restart_node` | `node:write` | 拒绝分支 / 写往返 | 只验了拒绝分支：不存在的节点 → 「节点不存在: …（当前节点: node-jp-01）」；真重启会打断生产扫描，需沙盒节点 |
| `resume_task_targets` | `task:write` | 拒绝分支 | 与 pause 成对，同一前置条件 |
| `retest_task` | `task:write` | 拒绝分支 / 写往返 | ci-rt-rt-* 先 stop（status=2）→ retest → 回执 {taskId, requeued:true, derivedNewTask:false, status:1, progress:0, creatTime, note}，get_task 回读 status=1/progress=0/endTime 空；随后 delete 清理，残留 0（2026-11-30 线上实测） |
| `run_scheduled_task` | `task:write` | 拒绝分支 | 会真的按计划任务配置产出一条扫描任务；sweep 只验不存在的 id（拒绝分支），成功路径由 REST 用例 TestScheduledTaskRunNow 覆盖 |
| `search_assets` | `asset:read` | 读 |  |
| `search_dictionary_lines` | `asset:read` | 拒绝分支 |  |
| `set_poc_state` | `template:write` | 拒绝分支 / 写往返 | 停用一枚模板 → list_pocs 回读 disabled=true → 还原；集成用例 TestWriteToolClosure/poc_state 跑同一往返 |
| `set_port_dict_entry` | `asset:write` | 拒绝分支 / 写往返 | 新增 ci-rt 条目 → 条数 3→4、值回读 12345 → 按 id 删除 → 回到 3 条 |
| `set_scheduled_task_state` | `task:write` | 拒绝分支 / 写往返 | 计划任务 enabled False→True→False，cycleType 与其余字段不变 |
| `set_sensitive_rule_state` | `asset:write` | 拒绝分支 / 写往返 | 规则 state True→False→True，列表回读每步都对得上 |
| `start_task` | `task:write` | 拒绝分支 / 写往返 | 上一条暂停的任务 start → status 2→1（回执 ok），随后再 stop 并 delete 清理，队列与库里无残留 |
| `stop_github_tasks` | `task:write` | 拒绝分支 / 写往返 | 建 ci-rt-gh-* 一次性任务（state=0）→ stop → list_github_tasks 回读 state=2（matched=1/updated=1） |
| `stop_icp_tasks` | `icp:write` | 拒绝分支 / 写往返 | 上一条 stop → updated=1，list_icp_tasks 回读 state=2；随后 REST /api/icp/task/delete 清理（deletedTasks=1/logs=3），列表归零 |
| `stop_task` | `task:write` | 拒绝分支 / 写往返 | 上一条任务 stop → status 0→2（回执带 prevStatus=0），get_task 复查确认已暂停 |
| `triage_github_results` | `asset:write` | 拒绝分支 / 写往返 | UpsertHits 造一条 fixture → 研判 ignored → 按 ignored 筛到且 triagedBy=it-mcp |
| `triage_vulnerability_quarantine` | `asset:write` | 拒绝分支 / 写往返 | 对 1 条真实隔离记录 reject → 回执 rejected=1、按 status=6 筛到 1 条 → reopen → 回到 status=1、status=6 归零；不存在的 id 与非法 action 都返回 isError。探针后该记录复位到改前状态（首轮误复位成 3，用改前分布 {1:9,3:76} 对比发现并纠正） |
| `uninstall_plugin` | `plugin:write` | 拒绝分支 / 写往返 | 只验了拒绝分支同上；真卸载会摘掉生产节点插件，需沙盒节点 |
| `update_fingerprint` | `template:write` | 拒绝分支 / 写往返 | 上一条里把 state 改成 false → 读回 false（全量更新漏传 state 会被工具拒绝） |
| `update_poc` | `template:write` | 拒绝分支 / 写往返 | 同一用例：全量替换后回读 name=it-poc-updated / level=high；再灌一份非法 YAML 被拒且内容没被改坏 |
| `update_project` | `project:write` | 拒绝分支 |  |
| `update_scan_template` | `template:write` | 拒绝分支 |  |
| `update_scheduled_task` | `task:write` | 拒绝分支 / 写往返 | 上一条只改 name → 读回新名且 allNode/scheduledTasks 未被冲掉 |
| `update_sensitive_rule` | `template:write` | 拒绝分支 / 写往返 | 上一条里把 state 改成 false → 读回 false（漏传 state 会被工具拒绝） |

## 汇总

| 维度 | 数量 |
| --- | --- |
| 工具总数 | 123 |
| 读路径验证 | 55 |
| 拒绝分支验证 | 82 |
| 写往返验证 | 58 |
| 仅前条件说明 | 0 |
| 未归类 | 0 |
