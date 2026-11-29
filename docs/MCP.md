# MCP 接口

ScopeSentry 暴露一个 MCP（Model Context Protocol）Server，走 **Streamable HTTP**，与 REST 同一进程同一端口：

- 端点：`POST /mcp`（`/mcp/*` 同样挂在该组下）
- 认证：`Authorization: Bearer <API Key>`，key 在「配置 → API Key」创建（明文只显示一次）
- 治理：`internal/api/middleware/apikey.go` 负责 key 状态/过期/scope/工具白名单/限速/审计，审计落 `mcp_call_logs`

## 权限面（scope）

| scope | 覆盖 |
| --- | --- |
| `asset:read` | 资产、POC、指纹、字典、看板、资产组/地契、ICP 任务、服务端操作日志等只读查询 |
| `asset:write` | 资产打标签、导出、敏感规则启停、字典维护，以及**资产组/地契的写操作**（建组、删组、建地契） |
| `icp:write` | ICP 主体任务写操作：创建任务（会对外部 ICP 源发起查询并后台跑）、停止任务（可暂停可恢复） |
| `task:read` / `task:write` | 任务查询 / 创建 |
| `project:read` / `project:write` | 项目查询 / 创建 |
| `template:read` / `template:write` | 扫描模板查询 / 创建 |
| `plugin:read` / `plugin:write` | 插件与模块查询 / 节点上安装·重检·卸载 |
| `node:read` / `node:write` | 节点查询 / 重启·删除节点 |
| `*` | 全部 |

> 共 13 个细分 scope + `*`，与 `internal/services/mcpguard/scope.go` 的常量、前端 `ApiKey.vue` 的 `SCOPE_OPTIONS` 三方一致（新增 scope 必须三处同改，否则 UI 里选不到）。

工具名 → scope 的映射在 `internal/services/mcpguard/scope.go`，新增工具必须同步登记（有漂移测试守着）。

## 工具清单（只读面，按版本累加；总数以文末 `ToolScopes` 口径为准，当前 58）

**项目**
`list_projects` `list_projects_data` `get_project` `create_project`

**任务 / 模板**
`list_tasks` `get_task` `create_scan_task` `list_scan_templates` `get_scan_template` `create_scan_template`

**插件 / 节点**
`list_plugin_modules` `list_plugins` `list_nodes`

**资产**
`list_assets`（type 支持 site/subdomain/url/ip/service/vulnerability/sensitive/dirscan/crawler/app/mp/page-monitoring 等）`count_assets` `get_asset_detail` `add_asset_tag`

**只读扩展（v2.0.76 新增）**
`list_pocs` `get_poc` —— POC 列表/详情，可搜索、按危险等级过滤
`list_fingerprints` —— Web 指纹规则
`list_dictionaries` `preview_dictionary` `search_dictionary_lines` —— 字典（port/subdomain/dir/brute）分页、预览、行内搜索
`get_dashboard_stats` `get_console_info` —— 看板七类总量与节点/任务计数、控制台版本与依赖状态

## 调用示例

```bash
curl -s http://127.0.0.1:8082/mcp \
  -H "Authorization: Bearer ssk_xxx" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

```bash
curl -s http://127.0.0.1:8082/mcp \
  -H "Authorization: Bearer ssk_xxx" -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call",
       "params":{"name":"list_pocs","arguments":{"search":"wordpress","pageSize":5}}}'
```

## 写/控工具（v2.0.78 新增，共 9 个）

**任务**
`get_task_progress`（task:read）任务目标级分页进度
`start_task` / `stop_task` / `delete_task`（task:write）启动 / 暂停 / 删除（可带 `deleteAssets`）

**扫描策略**
`list_scan_policies`（task:read）
`create_scan_policy`（task:write）`config` 传 JSON 对象，结构与 UI 导出一致
`delete_scan_policies`（task:write）

**敏感信息规则**
`list_sensitive_rules`（asset:read）
`set_sensitive_rule_state`（asset:write）批量启用 / 停用

> 写/控工具同样受 key 的 scope 与 `tools` 白名单约束；受限 key 调不到未授权工具（默认拒绝）。

## 工具总数

25（只读） + 9（写/控） = 34。

## 节点运维 + 字典维护（v2.0.80 新增，共 8 个）

**节点**（`node:read` / `node:write`）
`list_node_plugins` 节点上各插件的 install/check 状态
`get_node_logs` 节点日志
`restart_node` 重启节点
`delete_nodes` 批量删除节点记录

**字典**（`asset:write`）
`create_dictionary` 新建（重名报错），`content` 或 `lines` 二选一
`append_dictionary_lines` 追加行（唯一索引去重）
`delete_dictionary` 按 kind + name 删除整个字典
`delete_dictionary_entries` 删除指定行

> 字典 kind 取值：`subdomain` / `dir` / `brute` / `cdn` / `other`；`port` 属旧版字典接口，不走这套 parity API。默认 kind 为 `subdomain`。

## 工具总数

34 + 8 = 42。

## 数据导出（v2.0.82 新增，共 4 个）

`list_export_records`（asset:read）历史导出记录：文件名、类型、状态、大小
`get_export_fields`（asset:read）某类数据可导出的字段列表
`create_export_task`（asset:write）异步创建导出任务，返回 `fileName`
`delete_export_files`（asset:write）删除导出文件与记录
`preview_batch_export`（asset:read）导出预演：实际列名 + 全部可选字段 + 前 20 行 + 命中总数（2026-11-30 补）
`export_batch_csv`（asset:write）按 batch 类型真的导出 CSV，后台写文件并登记进导出记录（preview 的配套写操作）

> `fileType` 只支持 `xlsx` / `json`：导出文件名校验（`IsValidFileName`）不接受 `csv`，传 csv 会在删除阶段被拒。
> `quantity` 是导出条数上限（`SetLimit`），默认 1000，最大 200000；`fields` 必填，可先用 `get_export_fields` 查。
>
> `preview_batch_export` 补的是 REST `/export/preview` 那条只读链路。没有它，MCP 调用方只能盲导：
> 不知道列对不对、不知道命中多少行，也看不到 `availableFields`——那是导出字段清单的**第二份来源**
>（第一份是 `get_export_fields` 读的 `models.Field`）。两份清单都要有你需要的字段。
> `export_batch_csv` 是 `preview_batch_export` 的写侧：能预览的 15 个类型都能真导出，**包括 `create_export_task` 导不了的表**
> （`fileleak` / `npoc_service` 不在 `helper.SearchKey` 的 13 个检索索引里）。产出落导出目录并登记，
> `list_export_records` 看 state（1=完成）、REST `/api/export/download` 取文件、`delete_export_files` 删。
> 顺带修了两个卡点：文件名白名单原先只认 `json/xlsx`（CSV 发完即丢，既不能登记也不能下载），
> 现在加 `csv`（基线名仍是 `^[a-z0-9-]+$`）；`DownloadExport` 补 `text/csv; charset=utf-8`（中文表头不乱码）。
>
> 线上实测：`preview_batch_export(type=vulnerability)` → `fields` 17 列（含 `statusSource/confirmedBy/confirmedAt/verifyState`）；
> `type=no_such_export_type` → isError（不会静默回退成某个集合）。

## 工具总数

42 + 4 = 46。

## 插件安装 / 重检 / 卸载（v2.0.83 新增，共 3 个，`plugin:write`）

`reinstall_plugin` 在节点上重新安装插件
`recheck_plugin` 让节点重新检查插件可用性（不动文件，最安全的验证手段）
`uninstall_plugin` 从节点卸载插件

入参统一：`node` + `hash` + `module`（`recheck/uninstall` 三个都必填，`reinstall` 的 module 可空）。

## 工具总数

46 + 3 = 49。

## 在 UI 里创建带 scope 的 Key（v2.0.84）

「配置 → API Key」页面已切到 MCP 治理接口（`/api/mcp/keys`）：

- 列表新增 **Scope / 限速/分 / 过期** 三列，并支持启用/禁用；
- 新建弹窗可选 14 个 scope（13 个细分 + `*`：asset/task/project/template/plugin/node 各 read·write，外加 icp:write），并设置每分钟限速（0 = 跟随全局）；
- 明文 key 仍然只在创建后显示一次；列表只存 `keyPrefix` 与哈希。

> 旧的 `/api/apikey/create` 仍然存在但固定 `scope = *`，需要用 scope 控制权限时请走新接口/新 UI。

## 调用日志页面（v2.0.85）

「配置 → MCP 调用日志」（`#/configuration/mcp-audit`）：

- 列：时间 / 工具 / 状态(success·denied·error) / 耗时(ms) / Key 前缀 / 客户端 IP / 错误；
- 筛选：Key ID、工具名、状态、日期范围；
- 导出：`GET /api/mcp/logs/export`，CSV 流式输出（上限 10 万行）。

数据来自 `mcp_call_logs`，由 `apikey` 中间件异步批量写入，主请求不等 Mongo。

## 全局配置（v2.0.86）

「配置 → MCP 调用日志」顶部新增「全局配置」卡片，对应 `GET/POST /api/mcp/config`：

- **启用 MCP**：关掉后所有 `/mcp` 调用返回 `503 {"code":-32000,"message":"mcp is disabled"}`；
- **全局限速/分**：0 = 不限；
- **日志保留条数**：`mcp_call_logs` 保留上限（默认 10 万）；
- **工具白名单**：留空 = 全部；填了就只放行列表内的工具（可与 key 级 `tools` 白名单叠加）。

## 资产组 / 地契 / ICP / 审计（v2.0.87 新增，共 4 个，只读）

补齐 `docs/audit/MCP_GAPS.md` 的 P0/P1 只读缺口（M1 / M2 / M3 / M12）。四项**全部复用 `asset:read`**，不新增 scope 家族 —— 生产受限 key 的授予集是 `{asset:read, task:read, plugin:read, node:read}`，新增 `icp:read` / `audit:read` 会让这些 key 立刻调不到新工具，且要同步改前端 `ApiKey.vue` 的 `SCOPE_OPTIONS`。

| 工具 | scope | 后端等价 | 入参 |
| --- | --- | --- | --- |
| `list_asset_groups` | asset:read | POST /api/assets/asset_group/list | 无 |
| `list_asset_scopes` | asset:read | POST /api/assets/asset_scope/list | groupId / search / pageIndex / pageSize（≤500） |
| `list_icp_tasks` | asset:read | POST /api/icp/task/list | state / type / keyword / provider / pageIndex / pageSize（≤200） |
| `list_audit_logs` | asset:read | POST /api/audit/list | user / path / method / statusMin / pageIndex / pageSize（≤200） |

入参字段与后端 handler **同名同义**（直接读 handler 绑定结构与 service/repo 签名对齐，不是猜的）：

- `list_asset_scopes` → `internal/api/handlers/assets/assetgroup/handler.go` 的 ListScopes 匿名结构 + `assetgroup.ListScopes(groupID, search, pageIndex, pageSize)`
- `list_icp_tasks` → `internal/api/handlers/icp/handler.go` 的 `taskListRequest` → `models.IcpTaskListQuery` → `icpsvc.Service.ListTasks`
- `list_audit_logs` → `models.AuditLogQuery`（handler 直接绑它）→ `auditrepo.Repository.List`

**与 REST 的差异（只有一处，且是收紧）**：MCP 不经 gin `ShouldBindJSON`，handler 里的校验分支不会自动生效，所以由 `internal/services/mcpguard/params.go` 的 `Normalize*` 补回：
分页上限（ICP/审计 200、地契 500）、ICP `state` 只能 0-3、`type` 只能 company/domain、`provider` 只能 manual/none/http、审计 `method` 闭集、`statusMin` 只能 0 或 100-599、地契 `groupId` 必须 24 位 ObjectID 或 `unassigned`。
越界一律返回错误，而不是让后端过滤恒不命中、返回「成功 + 空列表」（这是 `MCP_GAPS.md` §5.1 记录的同类静默失败）。

典型链路：`list_asset_groups` 找集团 → `list_asset_scopes` 看覆盖的域名/IP → `list_assets` 查这些域名的资产；`list_icp_tasks` 看「企业名 → 域名」任务的进度；`list_audit_logs`（`path=/api/task/add&method=POST`）自证写操作是否落到服务端。

> 写侧第一批已补 5 个（见下节）；仍未暴露：资产组编辑/重排、地契编辑/删除/批量移动/绑定企业/清理同步错误、ICP 任务重启/恢复/删除、ICP 结果入库与地契同步（`/api/icp/{sync,backfill_details}`）、备份、通知配置。

## 写侧第一批：资产组 / 地契 / ICP 任务（v2.0.88 新增，共 5 个）

按 `docs/audit/MCP_GAPS.md` §3.1 的 M1/M2/M3 补写侧最小闭环，只做 5 个，其余写操作仍在 Web 端（见 `docs/audit/MCP_WRITE_TOOLS.md`）。

| 工具 | scope | 后端等价 | 入参 |
| --- | --- | --- | --- |
| `create_asset_group` | asset:write | POST /api/assets/asset_group/add | name（1-64，全局唯一）/ description / sortOrder |
| `delete_asset_groups` | asset:write | POST /api/assets/asset_group/delete（逐 id） | ids（1-20，**必填**）/ action（dissolve·transfer）/ targetGroupId / **confirm=true** |
| `create_asset_scope` | asset:write | POST /api/assets/asset_scope/add | name（1-128）/ scope（域名·IP 文本）/ scopeType（domain·ip·mixed·留空推断）/ groupId |
| `create_icp_task` | icp:write | POST /api/icp/task/create | type（company·domain，默认 domain）/ queries / target / name / provider（manual·none·http） |
| `stop_icp_tasks` | icp:write | POST /api/icp/task/stop | ids（1-50） |

**高风险防护（删除类）**：`delete_asset_groups` 是唯一不可逆工具（集团记录物理删除，无回滚接口），**必须显式传 `confirm: true`**，缺省或传 `false` 直接返回 `isError`（`confirm is required`），不会「默认执行」——MCP 调用方是 Agent，没有 Web 端那种二次确认弹窗。`stop_icp_tasks` 是把状态改成 2（已暂停）、可用 REST `resume` 续跑，因此不要求 confirm。

**两处比 REST 更严**（MCP 侧收紧，都在 `mcpguard.Normalize*` 里）：

- `action=dissolve` 时传 `targetGroupId` 直接报错（REST 静默忽略，容易让人以为地契被划转了）；
- `targetGroupId` 不允许是本批要删的集团之一（REST 只挡 self-transfer，挡不住「A 转给同批的 B、B 转给 A」然后一起删）。

**入参校验一律显式报错，不静默**：ids 去空白/转小写/去重后再判上限（20 / 50），非法 ObjectID 直接拒；名称按 rune 计长（中文按字符不按字节）；`create_icp_task` 的 `queries` 与 `target` 都为空时报错而不是建空任务；`create_asset_scope` 的 `groupId` 只接受 24 位 ObjectID 或留空（`unassigned` / `0` 是只读过滤标记，写不进去）。

**典型闭环**：`create_icp_task`（企业名 → 备案域名）→ `list_icp_tasks` 轮询 state/stats → `create_asset_group` 建集团 → `create_asset_scope` 把域名落成地契 → `list_assets` 查覆盖资产。

## 工具总数

53 + 5 = 58；系统状态工具 +1 = 59。

> 权威口径是 `internal/services/mcpguard/scope.go` 的 `ToolScopes` 条目数（当前 59），与 `internal/mcp` 实际注册的工具名一一对应（漂移测试 `TestEveryRegisteredToolHasScope` / `TestNoOrphanScopeEntries`，`-tags integration`）。上面按版本累加的数字只是历史，**对不上时以 `ToolScopes` 为准**。
## 权限语义（v2.0.127 起）

- **空 scope 的历史 key 只保留读权限**（`*:read`）。过去空 scope 等同 `*`，会让治理字段上线前创建的 key 静默获得新增写工具（例如 `delete_asset_groups`）。写权限必须在 key 上显式授予 `asset:write` / `icp:write`。
- 写工具不挂 `asset:read`：只读 key 无法通过新增工具升级为可写。
- `delete_asset_groups` 不可逆，必须显式传 `"confirm": true`，否则返回 `isError` 拒绝执行；单次最多 20 个 ID。

## 写工具示例

```jsonc
{"name":"create_asset_group","arguments":{"name":"prod-web","description":"生产 Web"}}
{"name":"delete_asset_groups","arguments":{"ids":["<OBJECT_ID>"],"confirm":true}}
{"name":"create_icp_task","arguments":{"name":"icp-batch-1","type":"domain","queries":["example.com"]}}
```

## 已知限制

- 单个工具 schema 非法不会拖垮端点：注册失败的工具被跳过并记 ERROR（v2.0.127 起），发布脚本另有静态门禁。
- `tools/list` 只列出当前 key scope 覆盖到的工具，受限 key 看不到写工具。

## 系统状态工具

| 工具 | scope | 说明 |
| --- | --- | --- |
| `get_system_info` | node:read | 版本/启动时间/运行时长/节点在线数/任务数/Mongo+Redis 连接状态，外加 `hostStats`（cpus、load1、磁盘可用字节与占比、可用内存占比）与 `hostWarnings`（disk_free_low / load_high / mem_low）。排障与主机水位检查用 |


## MCP 只读工具面全量冒烟（2026-11-30）

`mcp_output_contract.py` 只验证「关键工具的返回形状」，一个工具 schema 在、注册在、但一调就报错，
它是发现不了的——它根本不调用。于是补了 `scripts/ci/mcp_tool_smoke.py`：

```
1. tools/list 拿全部 123 个工具；
2. 只挑读类（list_/get_/search_/count_/preview_/describe_/query_/export_/whoami/health/status/profile），
   带 save_/add_/create_/delete_/update_/set_/run_/start_/stop_/execute_/patch_ 的一律跳过 → 44 个；
3. 先跑 list_tasks/list_nodes/list_dictionaries/list_pocs/list_projects/list_scan_templates/...
   抓一批**真实 id 与名字**，按工具名映射进必填参数（否则只会收到「不能为空」，看起来全绿其实没跑到业务）；
4. 逐个 tools/call，按 ok / needs_args / no_sample / tool_error / rpc_error 分类。
```

当前结果：

```
tools=101 只读目标=44 ok=44 needs_args=0 failed=0
MCP_SMOKE=PASS (44/44 readonly tools)
```

已接入门禁 `scripts/ci/verify_all.sh`（有 `SS_MCP_KEY` 才跑，没凭据记 SKIP 不算失败）：

```
OK   mcp_output   MCP_OUTPUT=PASS (54 checks)
OK   mcp_smoke    MCP_SMOKE=PASS (44/44 readonly tools)
VERIFY_ALL=PASS
```

调试过程中踩到的三个坑（都写进脚本注释了）：

1. 列表类工具返回的是 `{"list": [...]}`，不是 `{"data": ...}`，路径猜错就拿到 None，
   然后退化成「拿占位符当 id 去调」，报出来的错像是服务端 bug（`invalid id format`），其实是harness 的错；
2. 取首元素的辅助函数必须「遇到 list 先取 [0]，再按同一个 key 索引」，否则 `first(x,"list","id")` 会把整条对象返回；
3. 没有真实样本时要**跳过**（记 `no_sample`），不能拿占位符硬调——否则假阳性会淹没真问题。
## 写面闭环补两个删除工具（2026-11-30）

写面工具里有 `create_project` / `create_scan_template`，却没有对应的删除：Agent 建完之后只能去界面点，
MCP 自己给自己留了个没法收尾的动作。补上之后工具总数 101 → 103。

```
delete_projects         scope=project:write   默认 deleteAssets=false（只解除归属，不删资产）
delete_scan_templates   scope=template:write
```

新增时三个门禁同时变红，都是「新工具没登记」：

```
MCP_SCOPE_DRIFT  → scope.go 里加两行，103/103
MCP_CLOSURE      → 两个工具未归类；补 WRITE_ROUNDTRIP 说明（写清哪个走完整往返、哪个只验了拒绝分支）
MCP_PARAM_AUDIT  → 写工具必须被测试/sweep 点名；两个都加进 mcp_sweep.py 的 [NOPE] 拒绝分支
```

### 线上验收

```
delete_projects（完整往返）
  create_project(ci-rt-prj-*, target=ci-rt-*.invalid) → id 6b0c44a3…
  list_projects 可见 → delete_projects(默认不删资产) → deleted:1 → 列表归零        4/4 OK

delete_projects（拒绝分支，部署 5c277730 后复测）
  ids=[不存在的 ObjectID] → isError=True「项目不存在: 6b0c0000…」

delete_scan_templates
  ids=[不存在的 ObjectID] → isError=True「模板不存在: 6b0c0000…」           拒绝分支已验证
  正向 create→delete 没跑通：create_scan_template 需要完整模板载荷，
  拿现有模板去克隆时 parameters 的 additionalProperties 拒绝 null 值
  （`type: <invalid reflect.Value> has type "null"`）—— 这是 create 侧的可克隆性缺口，记在案。
```

顺手修掉的假成功：`delete_projects` 原先对「一条都不存在」也回 `ok:true, deleted:1`（只是把入参条数报了回去）。
现在先逐个 `GetProjectContent` 确认存在，一条都没有就报「项目不存在」——和 `delete_scan_policies` 的口径一致。

门禁：`VERIFY_ALL=PASS`（mcp_scope_drift 103/103、mcp_closure 0 未归类、mcp_param_audit 0 未点名、mcp_smoke 48/48）。
### 模板可克隆性：schema 把真实模板挡在门外（2026-11-30 续）

上一段记录「`create_scan_template` 正向路径没跑通」，这轮挖到根因并修掉：

```
生产 9 个模板、126 个 Parameters 模块项里有 7 个是 null（某模块没配参数就是这个形状）
原类型 map[string]map[string]string → 生成的 schema 是 additionalProperties: {type: object}
传 {"PassiveScan": null} 直接在校验层被打回：
  validating /properties/parameters/additionalProperties: type: <invalid reflect.Value> has type "null"
```

中途踩的第二个坑：把类型换成 `map[string]json.RawMessage`（想“宽松点”）反而更严——
mcp-go 把 RawMessage 当成 `[]byte`，生成的 schema 变成 `additionalProperties: {type: [null,array], items: integer}`，
传对象立刻报类型错。**RawMessage 在 jsonschema 生成里等于字节数组，不是“任意 JSON”。**

最终改法：`Parameters map[string]any` + 手写转换（map → map[string]string，null 跳过，字符串则按 JSON 解），
生成出来的 schema 是 `additionalProperties: true`。

验收（两条路径都走到删除）：

```
A. template_json 路径：拿现有 deep-dirscan 全量 JSON 改名 → create → id 6b0c459a… → list 可见 → delete → 归零
B. modules + 带 null 的 parameters 路径：11 个模块 + PassiveScan=null → create → id 6b0c460a… → list 可见 → delete → 归零
```

`delete_scan_templates` 至此不再是「只有拒绝分支」，两条创建路径都跑完了 create→list→delete→归零。
## 新门禁：MCP 入参 schema 严格度（MCP_SCHEMA_STRICT）

两次翻车都出在「Go 类型合法、生成的 jsonschema 却把真实输入挡在门外」这条线上，于是把它做成静态门禁：
`scripts/ci/mcp_schema_strictness.py` 扫 `internal/mcp/tools.go` 里 68 个 `*Input` 结构，
凡是会让 schema 比「任意 JSON」更严的字段类型就报出来，要求改类型或写明豁免理由。

被拦的类型与原因（脚本里的 RISKY 表）：

```
json.RawMessage        → 当成 []byte：schema 变 bytes 数组，对象/字符串都会被拒
[]byte                 → 同上，base64 字符串会被拒
map[string]map[...]    → 嵌套 map：additionalProperties 只接受对象，null 被拒
map[string]Struct/*T   → schema 只接受该形状，null 被拒
```

明确**不拦**的：`map[string]any`（生成 additionalProperties:true）、`map[string]string/int/bool`（只约束值类型，不挡对象）。

首轮扫描出的 6 处里，4 处是 `map[string][]string` 的过滤条件（键→值列表）——那是业务语义的一部分，
null 用「省略该键」表达即可，写进 ALLOW 并注明理由；真正需要改的 `parameters` 已在上一轮改成 `map[string]any`。

```
MCP_SCHEMA_STRICT=PASS（68 个 Input 结构，0 处过严类型）
VERIFY_ALL=PASS
```

这条门禁的价值不在今天（当前 0 处），而在于下次有人为了让代码「写起来顺手」把入参改回 `json.RawMessage` 或嵌套 map 时，
CI 会直接拦住，并且报出的是「schema 会拒掉什么」，而不是等到线上调用方传真实数据才发现。
## MCP 返回体积预算：128 KB（2026-11-30）

实测（pageSize=200，改动前）：

```
list_assets(IPAsset)  689 KB
list_assets(asset)    319 KB
list_tasks            208 KB
list_assets(UrlScan)   88 KB
```

Agent 一次调用就能把上下文吃满，而它真正要的通常只是 host/port/title 这类短字段。

服务端加 `jsonToolResultSlim`（`internal/mcp/server.go`），只给列表类工具用（list_assets / list_tasks / list_nuclei_results / list_sensitive_rules）：

```
1. 未超 128 KB → 原样返回（绝大多数调用，形状不变）
2. 超预算     → 先把 >512 字符的字符串截断，保留前缀 + 「…(已截断，原文 N 字符)」
3. 仍超预算   → 把最长的列表按一半反复砍，直到进预算
4. 顶层标注   → truncated / truncatedReason / truncatedHint（提示用 get_asset_detail 或缩小 pageSize）
```

每一步都是「重新 marshal 完整结构」，不会返回半截 JSON。踩过一个坑：第一版给列表元素置 nil 来「裁短」，
`len` 根本没变、预算降不下来——必须通过父容器重新赋值（`n[key] = arr[:len/2]`）。

效果：

```
list_assets(IPAsset)  689 KB → 87 KB（list_len=202，truncated=true，reason 可见）
list_assets(asset)    319 KB → 112 KB
最大返回 112767 bytes，预算 204800 bytes
MCP_RESPONSE_BUDGET=PASS (6 个读工具)
```

门禁 `scripts/ci/mcp_response_budget.py` 已接进 verify_all（有 `SS_MCP_KEY` 才跑），`VERIFY_ALL=PASS`。
## IPAsset 分页口径：pageSize 数的是 IP，不是行（2026-11-30）

上一段发现 `list_assets(asset_type="IPAsset", pageSize=200)` 返回 202 行，深挖后结论是一串事实：

```
1. IPAsset 是「按 IP 分页、按 IP×端口×服务 展开」的视图：pageSize=5 → 38 行，pageSize=20 → 195 行；
   total(2739) 数的是 IP，行数永远大于 pageSize。工具已经在 note 里写了这一点。
2. ipRowSpan 不是稳定不变量：同一批 IP 在 ps=20 的页里 span 与行数完全吻合（20/20 组），
   换一页就出现 span=1814 而实际 226 行、span=198 而实际 174 行的组 —— 它是渲染用的行跨度，
   不能拿来当「这个 IP 的端口总数」去校验。
```

基于 2 我先后写了两版「整组裁剪」，都被自己实测否掉了：

```
版本 A：按连续同 ip 分段裁  → 同一 IP 的行不保证连续，段 ≠ IP，裁完 distinct_ips=108 而 groups=22；
版本 B：按 ip 统计后整组保留 → 依赖 ipRowSpan 判完整性，遇到 span=1814 的页只留下 1 个 IP（8 行），
        还把 truncated 报成 true，等于用错误的不变量做了个更糟的结果。
```

最终做法（简单、可解释、不会自相矛盾）：**入口收敛，不裁输出**。

```
pageSize > 20 的 IPAsset 请求 → 收敛成 20 个 IP，回执带 pageSizeCapped=20，
note 追加「pageSize 已按 IP 数收敛到 20，需要更多请用 filter 精确筛选」。
```

验收（三种 pageSize 现在返回同一份完整体）：

```
ps=20 / 50 / 200  →  20 个 IP、106 行、约 50 KB、truncated=absent、dropped=absent
每个 IP 的 port 行数与 ipRowSpan 完全一致（bad=0），不再是半截组
ps=200 回执：pageSize=20 pageSizeCapped=20，note 说明收敛原因
```

教训写在代码注释里：**当校验所依赖的不变量本身不稳定时，先收敛输入，不要基于它裁剪输出**。
## 单个 IP 端口行上限 200：一个畸形 IP 就能撑爆一页（2026-11-30）

上一段留下的疑问（ipRowSpan 在不同页里从 8 跳到 1814）查清了，结论不是「不变量不稳定」，而是**数据本身就是那样**：

```
Mongo 里 194.156.202.140 有 876 个端口，展开成 1814 条「端口×服务」行，ipRowSpan=1814 是对的。
之前看到的「1814 vs 226」是我自己的裁剪代码把 payload 砍了，span 反而没错。
```

所以真正的问题不是 span，而是**一个 IP 就能产出 1814 行 / 几百 KB**：
一页 20 个 IP 只要撞上一个这样的，表格要渲染上千行、接口返回半 MB。

改法（`internal/services/assets/ip/ip.go`）：

```
maxRowsPerIP = 200
1. 按「整端口」挑：某个端口放不下就整组跳过，绝不切半个端口组（否则 portRowSpan 与实际行数对不上，
   前端合并单元格会错位）；
2. IPRowSpan 改为「这一页实际吐出的行数」——它本来就是给前端 rowspan 用的，必须和行数一致；
3. 被截断时在首行标 portsTruncated=true、portsTotal=<原始行数>，两个数各自有意义；
4. 完整端口列表走单 IP 详情（get_asset_profile / 详情接口）。
```

验收（那台畸形 IP 现在必然被截）：

```
list_assets(search="ip=194.156.202.140") →
  rows=200  bytes=56607（此前是 1814 行 / 数百 KB）
  ipRowSpan=200（== 实际行数）  portsTruncated=true  portsTotal=1814
  port_groups=101  rows_sum=200 == rows  → 端口组没有被切开
```

单测 `internal/services/assets/ip/flatten_cap_test.go` 覆盖两条不变量：
`IPRowSpan` 必须等于实际行数；超大 IP 必须被截到 200 以内且端口组完整。
## 行跨度不变量门禁 + IP 列表截断提示（2026-11-30）

### 门禁：ipRowSpan / portRowSpan 必须等于实际行数

前端的 `el-table` 合并单元格直接吃 `row.ipRowSpan` / `row.portRowSpan`，这两个数一和实际行数脱节，
表格就错位——而且错得很隐蔽：数据都在，只是格子跨错行。历史上踩过两次（一次是自己裁剪砍了 payload，
一次是单 IP 端口过多触发上限）。`scripts/ci/mcp_rowspan_invariant.py` 把两条不变量钉住：

```
1. 每个 IP 的 ipRowSpan == 该 IP 在本页的行数
2. 每个 (ip, port) 连续段的 portRowSpan == 该段行数
3. portsTruncated=true 的 IP 必须带 portsTotal，且 portsTotal > 实际行数
```

抽样 3 页结果：`359 行 · 110 个端口组 · 截断 IP 0 个，跨度全部一致` → `MCP_ROWSPAN=PASS`。

MCP 相关门禁现在有 7 道：closure / schema_strict / output / smoke / budget / rowspan / param_audit，
`VERIFY_ALL=PASS`。

### UI：截断要让人看得见

服务端已经把单 IP 端口行截到 200，但列表页如果什么都不说，用户会以为这个 IP 就只有这些端口。
IP 列表的 IP 单元格现在带一个 warning 标签（仅 `portsTruncated=true` 时出现），tooltip 说明原始行数并指向单 IP 详情：

```
zh-CN  端口已按单 IP 上限截断 / 该 IP 共 {total} 行端口×服务，列表只显示前 200 行；完整端口请看单 IP 详情
en     Ports truncated / This IP has {total} port×service rows; the list shows the first 200...
ko-KR  포트 목록 잘림 / 이 IP는 포트×서비스 {total}행이며, 목록은 앞 200행만 표시합니다...
```

验收：`pnpm ts:check` 通过、`pnpm build:pro` 成功、产物同步进 `cmd/main/static`，
部署后线上 `GET /assets/zh-CN-BINP0S0G.js` 返回 200 且能 grep 到该文案；`I18N_KEYS=PASS`（三语键齐）。
### 复核：同一套 span 逻辑只有一份实现（2026-11-30）

上一段担心其它表格也有自己的 rowspan 计算、会在另一张表上重演同一个坑。全仓核对结果：

```
frontend: 只有 components/Table/src/Table.vue 暴露 spanMethod 属性，使用方只有 Asset/components/IP.vue；
          其它资产视图（RootDomain/UrlScan/Subdomain/...）没有 rowSpan 逻辑，不做合并。
backend:  只有 models.IPAssetFlat 带 IPRowSpan/PortRowSpan，其它模型没有行跨度字段。
```

结论：span 逻辑单点，加在这一个门禁上就够，不需要为别的表格再写一套。

### UI 数据通路也带着截断标记

UI 的 IP 列表走 `POST /api/assets/ip`（不是 MCP 的 list_assets）。实测该接口对那个畸形 IP：

```
rows=200  total=1  ip=194.156.202.140
ipRowSpan=200  portsTruncated=true  portsTotal=1814
```

即截断和标记在 UI 的真实数据通路上同样成立；配合已发布的 bundle（`/assets/zh-CN-BINP0S0G.js` 内含该文案）
与三语键校验，标签的显示条件与文案都到位。
## IP 展开视图单页上限 50（2026-11-30）

单 IP 已经限了 200 行，但**页大小**还开着：前端 page-sizes 给到 `[10, 20, 50, 100, 200, 500, 1000]`，
1000 个 IP × 最多 200 行 = 最多 20 万行，浏览器表格会直接拖死。这道闸要在服务端和前端同时收。

```
服务端 ip.go：maxIPAssetPageIPs = 50（注意与 read_model.go 的 maxIPPageSize=200 是两个不同上限，
              一个是「展开视图的 IP 数」，一个是「读模型的分页大小」，不要混）
前端 IP.vue：page-sizes 收敛为 [10, 20, 50]，注释写明与服务端同源
```

验收（`POST /api/assets/ip` 实测，search 为空取全量）：

```
requested ps=10    rows=91   distinct_ips=10   total=4082
requested ps=50    rows=371  distinct_ips=50   total=4082
requested ps=1000  rows=371  distinct_ips=50   total=4082   ← 被收敛
```

### 顺带记一个门禁坑

本轮 `mcp_budget` / `mcp_rowspan` 先报了 FAIL，真实原因是**临时 MCP key 已被删除**（401），
但脚本把每个工具都记成「调用失败: HTTP Error 401」，看起来像工具坏了。

```
现状：门禁不区分「凭据失效」与「工具故障」
待办：两个门禁在正式跑之前先 tools/list 探一次 key，401/403 时打印 MCP_KEY_INVALID 并直接退出
```

换成新 key 后 7 道 MCP 门禁全绿、`VERIFY_ALL=PASS`。
## 门禁的凭据先验：401 不再伪装成「工具坏了」（2026-11-30）

上一轮 `mcp_budget` / `mcp_rowspan` 报 FAIL，真实原因只是临时 MCP key 被删了；但脚本把每个工具都记成
「调用失败: HTTP Error 401」，`mcp_output_contract` 更糟——54 条检查逐条记成 `NONJSON`，
看起来像服务端整体坏了。门禁的失败信息指向错误方向，比没有门禁更浪费人。

四个 MCP 门禁现在都先探一次 `tools/list`：

```
mcp_tool_smoke.py        → MCP_KEY_INVALID: MCP key 无效或已删除（HTTP 401） / MCP_SMOKE=FAIL
mcp_response_budget.py   → 同上 / MCP_RESPONSE_BUDGET=FAIL
mcp_rowspan_invariant.py → 同上 / MCP_ROWSPAN=FAIL
mcp_output_contract.py   → 同上 / MCP_OUTPUT=FAIL (key 无效)
```

验证（两个方向都测）：

```
SS_MCP_KEY=bogus   → 四条都只输出一行 MCP_KEY_INVALID + 对应 FAIL，不再逐条刷错误
SS_MCP_KEY=<有效>  → 7 道门禁全绿，VERIFY_ALL=PASS（含 mcp_output 54 checks / mcp_smoke 48/48）
```

顺手记一个实现细节：`mcp_output_contract.py` 原本没有 `urllib`（它靠 subprocess 调 curl），
加探针时需要补 `import urllib.error/request`——否则探针自己先 NameError，反而更难查。
## 把「看得到」变成「测得着」：截断提示的判定抽成纯函数 + 前端单测进门禁（2026-11-30）

上一轮想给「端口已按单 IP 上限截断」标签做像素级验证，卡在浏览器自动化上：

```
1. 合成 input 事件驱动 el-autocomplete 无效（列表不动）；
2. 改用 CDP 可信事件（page_click + type_text）能输入，但搜索不触发；
3. 换成滚动到分页器再翻页时，标签页直接 CDP_TIMEOUT 被 quarantine（100+ 行的表格太重）。
```

与其在自动化上继续磨，不如把「该不该显示」这个判断从 template 里抽出来变成可测的纯函数：

```
frontend/src/utils/ipRowHint.ts
  shouldShowPortsTruncated(row)  只有 portsTruncated === true 才提示（false/null/undefined 一律不提示）
  portsTruncatedTotal(row)       数字直接用、浮点取整、字符串数字解析、缺失/非法回 0（不让 NaN 进文案）
frontend/src/utils/ipRowHint.spec.ts   4 个用例覆盖上述边界
```

### 顺带修掉一条一直是红的前端单测

跑全量 vitest 时发现 `failReason.spec.ts` 里「登记的 code 与后端写入方一致」这条一直失败：
`watchdog/pipeline.go:266` 会写 `stalledNoProgress`，前端 FAIL_CODES 和三语文案都有它，
**只有这条测试里的期望列表漏了**——也就是说这个码是有人加写入方、加了文案，却忘了同步测试。
补进列表后 150 个用例全绿。

### 前端单测终于进门禁

150 个用例此前只在手工 `npx vitest run` 时跑过（上面那条红的就是证据：没进门禁的测试等于没有）。
新增 `scripts/ci/unit_tests.sh`（输出 `UNIT_TESTS=PASS/FAIL`）并接进 `verify_all.sh`：

```
OK   unit_tests         UNIT_TESTS=PASS
OK   i18n_keys          I18N_KEYS=PASS
...（7 道 MCP 门禁全绿）
VERIFY_ALL=PASS
```

### 遗留

像素级验证没做成，但性质变了：现在缺的只是「Vue 把 true 渲染成标签」这一步，判断逻辑与边界都有单测兜底。
真要补，得挑一张轻一点的页面或换 Playwright（CDP 在 100+ 行表格上超时是环境问题，不是代码问题）。
## 写面闭环再补 6 个：任务生命周期跑通（2026-11-30）

`WRITE_ROUNDTRIP` 从 28 条涨到 34 条，新覆盖的 6 个都是「建 → 改态 → 删 → 复查」的真往返：

```
create_scan_task   建 ci-rt-task-*（target=ci-rt-*.invalid、node=[node-jp-01]、template=deep-dirscan）→ get_task 回读 status=0
stop_task          stop → status 0→2（回执带 prevStatus=0）
start_task         start → status 2→1（回执 ok），随后再 stop 清理
delete_task        delete → deleted=1；get_task 报「任务不存在」
create_project     建 ci-rt-prj-* → list_projects 可见 → delete_projects(不删资产) → 列表归零
create_scan_template  两条路径各建一次（template_json 克隆 / modules+含 null 的 parameters）→ 删除归零
```

清理证据（不留垃圾）：

```
Redis LRANGE NodeTask:node-jp-01 | grep -c ci-rt   → 0
Mongo task 集合 name=/^ci-rt-/ 计数                → 0
```

### 又一处 schema 比用法更严

`create_scan_task` 的 `node` 参数 schema 是 `["null","array"]`，传单个字符串直接被打回：

```
validating /properties/node: type: node-jp-01 has type "string", want one of "null, array"
```

这和之前 `parameters` 那次是同类问题：**调用方最自然的写法（单个节点名）被 schema 拒掉**。
建议二选一：schema 描述里写明「节点名数组」，或让入参接受 `string | []string` 并在内部归一。
短期先按数组调用（`[node-jp-01]`），已记在案。
## 补 remove_asset_tag：有「加」没「删」的写面（2026-11-30）

写面审计发现一个典型的单向工具：`add_asset_tag` 存在，却没有对应的移除——
后端 `services/assets/common.DeleteTag` 早就写好了，MCP 一直没暴露。
Agent 打错标签只能去界面点，等于给自己留了个无法撤销的动作。

```
新增 remove_asset_tag（入参与 add_asset_tag 相同：asset_type / id / tag）
  · 走 commonService.DeleteTag，资产不存在时返回「<index> 不存在: <id>」而不是 mongo 裸错误
  · scope=asset:write，已登记；sweep 里加了 [NOPE] 拒绝分支
```

线上往返（部署 7a838208 后实测）：

```
list_assets(subdomain,1) 取一条 id=6b0c4eee…（host=tmp.integrations.vintedgo.com）
add_asset_tag(tag=ci-rt-tag-1130001324)  → ok
list_assets(filter={"tags":["ci-rt-tag-…"]}).total = 1
remove_asset_tag(同一个 tag)             → ok, removed=true
list_assets(filter={"tags":[...]}).total = 0      ← 真的移除了
remove_asset_tag(id=不存在的 ObjectID)    → 「subdomain 不存在: 6b0c0000…」
```

写往返 34 → 36（add/remove 成对计入）。

### 剩下 12 个未覆盖写工具，按「为什么不能现在做」分类

```
需要沙盒节点（会打断生产扫描）：restart_node、reinstall_plugin、recheck_plugin、uninstall_plugin
需要真实采集任务作种子：    delete_github_tasks、stop_github_tasks、recover_github_tasks、stop_icp_tasks
可往返但需配套工具/前置数据：create_asset_scope（配合 delete_asset_scopes）、delete_export_files（先生成导出）、
                          retest_task（会派生新任务，需连带清理）
```

下一步不是继续在生产上试探，而是：沙盒类走一次性扫描节点（VMPal 起一台 clone 就够），
采集类先造一条 `.invalid` 目标的假任务当种子——两类都能在不碰生产的前提下把往返补齐。
## 补 delete_asset_scopes：又一处「只能建、不能删」（2026-11-30）

和 `add_asset_tag` 同型的单向工具：`create_asset_scope` 建得出地契，MCP 却只能删「集团」不能删「地契」，
后端 `assetgroup.DeleteScopes` 早就写好。补上后写往返 36 → 38。

```
delete_asset_scopes(ids, confirm)
  · confirm 先判（缺 confirm 是唯一「什么都没发生」的确定性信号）
  · ids 走 mcpguard.NormalizeBatchIDs（上限 50）
  · 一条都没删掉 → 「地契不存在: <ids>」，不回假成功
```

线上往返：

```
create_asset_group(ci-rt-grp-*)              → id 6b0c4faf…
create_asset_scope(ci-rt-scope-*, ci-rt-*.invalid, groupId) → id 6b0c4faf…ba
list_asset_scopes(groupId).total = 1
delete_asset_scopes([sid], confirm=true)     → deleted=1
list_asset_scopes(groupId).total = 0          ← 真的删了
delete_asset_scopes([不存在的 id], confirm=true) → 「地契不存在: 6b0c0000…」
delete_asset_scopes([sid])                   → schema 直接拒：「required: missing properties: ["confirm"]」
```

清理顺手暴露了一个口径细节：`delete_asset_groups` 的 `action` 只有 `dissolve` / `transfer`，
我一开始传 `delete_scopes` 被拒（「action 只能是 dissolve / transfer」）。语义是：
**dissolve = 连地契一起解决掉；transfer = 把地契迁到别的集团**。用 dissolve 收尾后 ci-rt 集团归零。
## 补 delete_assets / delete_assets_by_search：MCP 读得到资产却删不掉一条（2026-11-30）

写面闭环审计里最不对称的一处：REST 的 `/api/assets/common/delete` 与
`/api/assets/common/delete_by_search` 一直在用，MCP 却只能靠 `delete_task(deleteAssets=true)`
删「某个任务产出的那批」。历史遗留噪声——旧任务、测试域名、被并入子域后残留的 asset——
agent 一条都删不掉，只能等人去界面点。

两个工具都登记在 `asset:write`（只读 key 不会因为补了工具就获得删除能力）：

```
delete_assets(index, ids, confirm)
  · index 走 normalizeAssetIndex：与 list_assets 的 asset_type 同一套别名（13 个集合）
  · ids 走 mcpguard.NormalizeBatchIDs（上限 200）
  · 服务层新增 DeleteDataCount：REST 的 DeleteData 变成它的薄包装，
    MCP 才能回「requested=3 / deleted=0」，而不是只回一句成功
  · 一条都没删掉 → deleted=0 + note（幂等），不回假成功

delete_assets_by_search(index, search, filter, confirmAll)
  · 条件与 list_assets / count_assets 共用同一套解析（helper.GetSearchQuery）
  · 空条件 = 清空整个集合 → 必须 confirmAll=true，否则 isError
  · 单次上限 50000 条（DeleteBySearchMaxPerRun），超出的下次继续
```

证据（本地集成用例 `TestDeleteAssetsRoundTrip`，真 Mongo + 真 MCP 协议栈）：

```
缺 confirm（整个键不传）  → schema 层就拒：required: missing properties: ["confirm"]
confirm=false             → RequireConfirm 拒
插 2 条 subdomain → delete_assets(confirm=true) → deleted=2，库里 0 条
再删同一条                 → deleted=0（幂等，带 note）
delete_assets_by_search(search=domain=<marker>) → deleted>=2，库里 0 条
空条件不带 confirmAll      → isError（不静默清库）
```

线上只跑拒绝分支（不拿生产资产做实验）：`delete_assets(index=no_such_index)`、`confirm=false`、
`delete_assets_by_search` 空条件、以及下面那条「条件解析不出来」，都进了 sweep 的 GUARD。
### 顺手修掉一条真实的清库路径

线上探针时发现：`delete_assets_by_search(index=subdomain, search="zzz=1")` 的报错是
「search 与 filter 都为空」——说明**这个表达式根本没解析出条件**，helper 对不存在的字段名
安静地返回空 map。而原来的判断是「空过滤 + 没有 confirmAll 才拦」，于是：

```
search="zzz=1" + confirmAll=true  →  filter 为空 → deleteMany({}) → 整个集合清空
```

一次拼写错误、一个不在白名单的 filter key，就能把 17 万条资产删干净。改法（服务层，REST 与 MCP 同时受益）：

```
if len(filter) == 0 {
    if search 非空 || filter 非空 → ErrSearchIgnored（拒绝，绝不退化成「全部」）
    if !confirmAll                → ErrNeedConfirmAll
}
```

钉住它的用例（`TestDeleteBySearchGuards`，真库里先插一条再断言它还在）：

```
search=zzz=1 + confirmAll=true     → 拒绝，deleted=0，插入的文档仍在
filter={no_such_key:[x]} + confirmAll=true → 拒绝，deleted=0
```


## 补 add_poc / update_poc / delete_pocs：模板库在 MCP 侧只能读（2026-11-30）

和资产删除同一个形状的不对称：REST 的 `/api/poc/add|update|delete` 一直在用，
MCP 只有 `list_pocs` / `get_poc` / `set_poc_state`。也就是说自动扫出候选漏洞后，
想补一条 nuclei 模板规则，agent 只能等人去界面粘——而这恰好是「扫到什么就补什么」的闭环断点。

三个工具都登记 `template:write`（与 `set_poc_state` 一致：模板就是扫描载荷）：

```
add_poc(template)
  · 服务端 AddPoc 只做 YAML 解析；同 id 已存在时原样回 "poc already exists"，
    MCP 翻成「改用 update_poc」，而不是让调用方对着 500 猜
  · 读回校验：nuclei 模板缺 id 就是一条永远扫不起来的死记录。
    检测到 templateId 为空 → 立刻 DeletePoc 回滚 + 报错（REST 不做这个兜底，界面粘错就粘错了；
    agent 批量灌模板时脏数据比一条报错贵得多）
update_poc(id, template)
  · id 支持库内 ObjectID 或 nuclei 模板 id（GetPocDetail 两条路都认）
  · ErrInvalidTemplate → 明确「未做任何改动」；改完回读 name/level 作为生效证据
delete_pocs(ids, confirm)
  · confirm 先判；NormalizeBatchIDs(200)；deleted=0 直接报「模板不存在」，不回假成功
```

证据（`TestPocWriteRoundTrip`，真 Mongo + 真 MCP 协议栈）：

```
add_poc(带 id 的模板)        → id/templateId/name 都对
同 id 再 add                 → isError，提示改用 update_poc
add_poc(没有 id 的模板)      → isError，且库里查不到那条 no-id-template（已回滚）
update_poc(全量替换)         → 回读 name=it-poc-updated / level=high
update_poc(非法 YAML)        → isError，且内容没被改坏
delete_pocs 缺 confirm       → schema 层拒：required: missing properties: ["confirm"]
delete_pocs(confirm=false)   → RequireConfirm 拒
delete_pocs(confirm=true)    → deleted=1，随后 get_poc 报「不存在」
```

线上只跑拒绝分支（`add_poc` 喂 `not-a-template`、`update_poc` 喂不存在的 id、`delete_pocs` 喂不存在的 id），
三条都在 sweep 的 GUARD 里——不往生产模板库写测试数据。

## 新门禁：写面成对性（MCP_TOOL_PAIRING）

连续两轮的单向工具（`add_asset_tag`、`create_asset_scope`）都是靠人工审计才发现的，
这类缺口不会自己暴露：工具列表看起来完整，Agent 用完却收不了尾。做成静态门禁：

```
scripts/ci/mcp_tool_pairing.py
  1. 扫 tools.go 里所有 create_ / add_ / start_ / append_ / import_ / upload_ / enable_ / run_ / recover_ 工具；
  2. PAIRS 里登记的，反操作必须真的存在；
  3. 既不在 PAIRS 也不在 IRREVERSIBLE 的，直接失败（新工具必须表态）；
  4. IRREVERSIBLE 必须写清「为什么没有反操作、该用什么清理」。
```

当前登记（123 个工具里的 20 个建/加/启/删类）：

```
16 对：create_asset_group↔delete_asset_groups、create_asset_scope↔delete_asset_scopes、
      create_dictionary↔delete_dictionary、create_export_task↔delete_export_files、
      create_icp_task↔stop_icp_tasks、create_project↔delete_projects、
      create_scan_policy↔delete_scan_policies、create_scan_task↔delete_task、
      create_scan_template↔delete_scan_templates、create_scheduled_task↔delete_scheduled_tasks、
      add_asset_tag↔remove_asset_tag、add_fingerprint↔delete_fingerprints、
      add_ignored_repo↔remove_ignored_repo、add_sensitive_rule↔delete_sensitive_rules、
      append_dictionary_lines↔delete_dictionary_entries、start_task↔stop_task
2 显式不可逆：run_scheduled_task（本身就是执行动作）、recover_github_tasks（反操作是 stop_github_tasks，单独登记更清楚）
```

### 自测：它真的会拦人

门禁支持 `SS_TOOLS_GO` 指向一份临时 tools.go，用来验证「新出现的单向工具会被拦住」：

```
往副本里注入 create_orphan_thing → 工具 106 个、建/加/启 19 个
  ! create_orphan_thing 没有登记反操作（加进 PAIRS，或在 IRREVERSIBLE 写明为什么不可逆）
MCP_TOOL_PAIRING=FAIL (1 处)
```

`verify_all` 现在有 8 道 MCP 门禁：closure / pairing / schema_strict / output / smoke / budget / rowspan / param_audit，`VERIFY_ALL=PASS`。
## 列表加载失败不再显示成「空表格」（2026-11-30）

UX 审计抓到一个全局性问题：`useTable` 的 getList 里，失败分支只写了一句 `console.log('fetchDataApi error')`。
结果任何列表请求失败，界面表现都和「确实没有数据」一模一样——用户只会以为没数据，不会想到重试。

改法（一处修，11 个视图受益）：

```
useTable.ts   · 新增 fetchError ref：getList 开始清空、catch 里写入（console.error 保留给开发排查）
              · tableState 里暴露 fetchError，返回值加 retry()（失败态可以原地重试，不用刷新整页）
useEmptyHint  · 第二个参数接受「是否加载失败」的取值函数，失败时优先返回 common.loadFailed
              · 用取值函数而不是直接传 Ref，避免 <script setup> 里声明顺序造成的 TDZ
11 个资产视图（APP/Crawler/MP/SubdomainTakeover/RootDomain/vul/DirScan/IP/URL/PageMonitoring/SensitiveInformation）
              · 解构出 fetchError 并传给 useEmptyHint
i18n          · common.loadFailed = 加载失败，请点击重试 / Failed to load, please retry / 불러오지 못했습니다. 다시 시도하세요
```

验收：

```
单测  src/hooks/web/useEmptyHint.spec.ts  3 个用例（失败优先 / 筛选优先级 / 未传取值函数不误报）
全量  Test Files 23 passed · Tests 153 passed
类型  pnpm ts:check 通过
部署  commit=82791a4b，SMOKE_RESULT=PASS；服务端 index 引用 assets/index-fo9K6C2Q.js（与本地构建一致），
      zh-CN-BnKVeDRW.js 内含新文案
门禁  UNIT_TESTS / I18N_KEYS / UI_API_CLOSURE 全绿，VERIFY_ALL=PASS
```

还剩一处同类问题没修：Task.vue 等页面没用 useEmptyHint，仍走 Table 默认的「暂无数据」。
那批页面要在各自页面里绑 `:empty-text`，属于逐个接线的收尾工作。
## 列表错误态铺开 + 一个被门禁逼出来的真 bug（2026-11-30）

### 错误态：8 个高频页接线，覆盖率门禁只许降

```
新接线（各自绑 :empty-text="listEmptyText"，fetchError 优先于「暂无数据」）：
  Task / Node / ScanPolicy / ApiKey / McpAudit / IcpTask / Cert / StatFinger
覆盖：用 useTable 的视图 53 个 → 已接 30 个，缺口 23 个（基线 23）
门禁：scripts/ci/ui_list_error_state.py —— 缺口数 > 基线就失败；缩小了会提示把基线调小
```

### 门禁逼出来的真问题：IPAsset 的 span 对不上

`mcp_rowspan` 先报了两条：

```
ip 2600:140b:6c00:7e::17c7:3857        ipRowSpan=29  实际 12 行
ip=2600:140b:… port=443                portRowSpan=27 实际 12 行
```

排查顺序与结论（每一步都否掉了一个先前假设）：

```
1. 以为聚合分页按行切 → 加了 clampSplitGroups（收敛 span + 标注 splitAcrossPages）并部署；仍失败。
2. 追 MCP 调用链发现 list_assets(IPAsset) 走 ipService.GetIPAssets —— clamp 已经在里面，为何不生效？
3. 结论：payload 是在**返回之后**被 jsonToolResultSlim 按 128 KB 预算砍的，砍在某个 IP 中间 → span 与行数脱节。
```

修法两条一起上：

```
a) clampSplitGroups 保留：分页/聚合确实可能切开某个 IP，span 必须收敛到本页实际行数并打 splitAcrossPages；
b) MCP 侧 IPAsset 单页从 20 个 IP 收敛到 10 个：20 个 IP 带长 banner 时能到 100 KB+，正好触发瘦身；
   10 个 IP 单页很少超预算，代价只是多翻一页。
```

验收：

```
MCP_ROWSPAN=PASS   （542 行 · 252 个端口组 · 截断 IP 1 个，跨度全部一致）
UI_LIST_ERROR_STATE=PASS（缺口 23 = 基线 23）
UNIT_TESTS=PASS · VERIFY_ALL=PASS
单测：clamp_split_test.go 两条（切开时收敛并标注 / 整组完整时不动）
```

教训：同一个现象（span 不一致）有两个来源——分页切和瘦身切。只修一处永远绿不了，
而门禁的价值正在于它不接受「修了一半」。
## 瘦身回执要说清「砍的是哪个列表、砍掉多少行」（2026-11-30）

128 KB 预算上线后，回执只有一句 `truncated: true`。对调用方来说这不够用：
它知道「被截断了」，但不知道该缩小 pageSize 还是加 filter，也不知道少了哪些数据。

补三个字段（`internal/mcp/server.go`）：

```
truncatedList   被裁的列表路径（如 list / items）
requestedRows   裁之前有多少行
returnedRows    裁之后剩多少行
```

实测（pageSize=200，两个最重的列表工具）：

```
list_tasks   108515 bytes  truncated=True  list=list  requested=200  returned=100
list_assets  118352 bytes  truncated=True  list=list  requested=200  returned=100
```

`mcp_response_budget.py` 增加契约：只要 `truncated=true`，就必须带这三个字段，且必须满足
`requestedRows > returnedRows > 0`；缺字段或数字不自洽直接 FAIL。

顺带确认了上一轮的判断：`list_tasks` 与 `list_assets(asset)` 的行**没有跨行分组语义**
（每行是一个独立任务/资产），按行砍不会像 IPAsset 那样把 span 砍坏——所以这里只需要回执说清楚，
不需要整组保护。真正需要整组保护的是带 rowspan 的 IPAsset，已单独处理。

门禁：`MCP_RESPONSE_BUDGET=PASS`、`MCP_ROWSPAN=PASS`、`UI_LIST_ERROR_STATE=PASS`、`VERIFY_ALL=PASS`。
## 分页口径统一：pageSize / pageSizeCapped / 越界页（2026-11-30）

审计发现 `list_tasks` 与 `list_pocs` 只回 `{list,total}`，调用方传 `pageSize=1000`：

```
list_tasks  改前：rows=100  pageSize=None  capped=None   ← 100 是服务端收敛的结果，回执没说
list_pocs   改前：rows=200  pageSize=None  capped=None   ← 200 是硬编码上限，回执没说
```

三条口径现在必须一致（新增 `withPagingMeta` 统一出口）：

```
1. 回执带 pageIndex / pageSize（**真实生效**的值）
2. 请求值超过上限时带 pageSizeCapped，且必须等于实际 pageSize
3. pageIndex 越界 → 空列表 + 原 total，不报错、不重复第一页
```

顺手统一了一处实现分叉：`list_pocs` 原来自己写死了 `if input.PageSize > 200 { ... }`，
而其它工具走 `capPageSize()`——同一个上限三处写法，改成统一调用 `capPageSize`。

改后实测：

```
list_tasks          pageSize=200  capped=200  rows=100  total=315
list_assets/asset   pageSize=200  capped=200  rows=100  total=54462
list_assets/IPAsset pageSize=10   capped=10   rows=179  total=4928
list_pocs           pageSize=200  capped=200  rows=200  total=14482
越界 pageIndex=99999 → rows=0，total 保留，无报错
```

新门禁 `scripts/ci/mcp_paging_contract.py` 覆盖上述三类断言 + 越界页行为，已接进 `verify_all`。
尚未接分页口径的两个工具（`list_sensitive_rules` / `list_nuclei_results`）在门禁里显式列为 PENDING，
不判失败但会一直打印出来，避免「没接」这件事被忘掉。

门禁：`MCP_PAGING=PASS`（MCP 门禁现共 9 道）、`VERIFY_ALL=PASS`。
## 节点/插件类写工具：能安全验的都验了（2026-11-30）

这四个工具都是「对某台节点下命令」，直接在生产上跑会打断扫描，所以先按安全性分类再动：

```
recheck_plugin   只让节点重新核一次插件状态，不影响扫描 → 线上真调
restart_node     会打断扫描 → 只验拒绝分支
reinstall_plugin 会改动节点插件 → 只验拒绝分支
uninstall_plugin 会摘掉节点插件 → 只验拒绝分支
```

线上实测：

```
recheck_plugin(node=node-jp-01, plugin=wayback/URLScan)
  → {"ok": true, "action": "recheck", "node": "node-jp-01", "hash": "ef244b34…"}

四个都试过不存在的节点名 → 一律给出可据以纠正的错误：
  「重启节点失败: 节点不存在: ci-rt-node-xyz（当前节点: node-jp-01）」
  注意它连「当前有哪台节点」都告诉你，比单说 not found 有用得多。
```

登记后写面证据：**写往返 42 条 · 拒绝分支 68 条 · 未归类 0**。

### 还剩 8 个未覆盖（其中 2 个其实是读工具）

```
classify 误判：asset_distribution / intel_for_assets —— 名字不含 list_/get_ 所以被当成写工具，实际只读
需要种子数据：delete_export_files（先造一次导出）、delete_github_tasks / stop_github_tasks /
            recover_github_tasks（需要 github 采集任务）、stop_icp_tasks（需要 ICP 任务）、
            retest_task（会派生新任务，需连带清理）
```

这一类都能在**不碰生产扫描**的前提下补齐：导出先造一个小文件再删；github/ICP 任务用 `.invalid` 目标造种子。
## 导出与重跑：两个假成功被顺手修掉（2026-11-30）

### `delete_export_files` 把入参条数当删除数

实测删一个**不存在**的文件：

```
改前：{"ok": true, "deleted": 1, "filesRemoved": 0, "recordsRemoved": 0, "missingFiles": [...]}
改后：{"_tool_error": "导出文件不存在: ci-rt-does-not-exist.xlsx"}
```

`deleted` 原来回显 `len(names)`，运维脚本据此判断「已清理」会完全误判。现在只报真的删掉的数量
（文件或记录任一命中即算），一个都没删掉就报「导出文件不存在」。正常删除不受影响：

```
create_export_task(index=subdomain, fields=[host], quantity=5) → 4fec3d71….xlsx
delete_export_files([该文件]) → deleted=1 / filesRemoved=1 / recordsRemoved=1，列表里消失
```

顺带发现 `create_export_task` 的 `fileType` 只收 `xlsx`/`json`，传 `csv` 会被明确拒绝——这是**正确**的校验，
不是 bug（早先文档里写过 CSV 导出，实际入口是多工作表 xlsx）。

### `retest_task` 的语义与直觉不同

```
retest → {"retestedFrom": "<原任务 id>"}，任务状态回到 1
Mongo 里并没有派生新任务（复核 name=/ci-rt/ 计数 0），服务端是 CreateTaskScan(..., false) 重新投递同一个任务
```

所以它的名字容易让人以为「复制一份再跑」。回执只有 `retestedFrom` 也不够——至少该说明「原任务已重新投递」。
已记录在案，未改文案（等下一轮统一口径时处理）。

登记后：**写往返 45 · 拒绝分支 68 · 未归类 0**，`MCP_CLOSURE=PASS`、`VERIFY_ALL=PASS`。

剩余未覆盖（github/icp 类）目前**没有种子数据**：`list_github_tasks` 无记录、`list_icp_tasks` total=0，
需要在下次真跑采集任务后再补；不造假的 github 任务，避免污染采集结果表。
## 补 list_github_tasks：三个写工具没有读侧对端（2026-11-30）

发现的场景很具体：我在给 `stop_github_tasks` / `recover_github_tasks` / `delete_github_tasks` 补写往返时，第一步「先找到一条任务」就卡住了——
MCP 里根本没有列 GitHub 任务的工具。它们此前只有拒绝分支（喂不存在的 id），成功路径在整个 MCP 面上不可验证。

这不是「少一个玩具」，而是写工具没有读侧对端：停完任务之后，唯一能拿到的证据是写接口自己的回执。
回执说 `updated:1` 就真停了吗？没法复核。**读不到的状态变更不算闭环。**

补的 `list_github_tasks`（`task:read`，对应 `POST /api/github/task/list`）：

- 入参 `state`（0 待开始 / 1 运行中 / 2 已暂停 / 3 已完成）、`type`、`keyword`、`scheduled`、分页；
- `state` 走闭集校验：越界值直接报错。它是库里的筛选条件，**拼错的值只会静默返回空列表**，看起来像「没有任务」——
  这类静默失败比报错难查得多，所以宁可拒；
- 分页复用 `capPageSize`：pageIndex/pageSize 与整套 MCP 分页口径一致（默认 20、上限 200、越界回落到第 1 页并带 `pageSizeCapped`）；
- 实现放在 `internal/mcp/tools_github.go`，与 `triage_github_results` / stop / recover / delete 同文件——同一条链路的读写要能一眼看全。

配套：`mcp_sweep.py` 读路径加了 `list_github_tasks`，拒绝分支加了 `{state: 9}`；工具总数 105→106，读 49→50，拒绝分支 68→69。

审计账本里现在没有「只有写没有读」的 GitHub 任务面了，但这轮真正的教训更普适：
**写工具的闭环验收，第一步永远是「读侧能不能证明它改了」**。读不到，就只能信回执，而回执说谎我们是踩过的（`delete_export_files` 把入参条数当删除数）。
**补完读侧之后，成功路径第一次有了证据（2026-11-30 线上实测）**：

| 工具 | 观察到的状态迁移 |
| --- | --- |
| `stop_github_tasks` | 建 `ci-rt-gh-*`（state=0）→ stop → `list_github_tasks` 回读 `state=2`，回执 `matched=1/updated=1` |
| `recover_github_tasks` | recover → 回读 `state=0` 且 `nextRunAt` 被清空（`recovered=1`） |
| `delete_github_tasks` | 删除 → `deletedTasks=1/removedResults=0`，按名检索 `total=0` |
| `create_icp_task` | `type=domain`、`provider=none`（不触外部源）→ 回读 `state=1`、queries 一致 |
| `stop_icp_tasks` | stop → `updated=1`，回读 `state=2`；随后 REST 删除清理（`deletedTasks=1`、`deletedLogs=3`） |

写往返账本 45 → 50，未归类仍为 0。`create_icp_task` 原来挂在「只验非法入参」注释里——
`provider=none` 这条本地回读路径本来就存在，只是没人试过；**「需要外部依赖」有时候是自己没读完参数**。
## 分页口径收尾：最后两个 PENDING 清零（2026-11-30）

`list_sensitive_rules` 与 `list_nuclei_results` 一直是分页契约里挂着的两条。它们的共同症状是「回执不说真话」：

- `list_sensitive_rules` 自己手写 clamp（`ps>200 → 200`），回执只有 `{list,total}`；
- `list_nuclei_results` 服务层只回 `{list,total}`，工具层把 cap 做了但没往回转。

调用方传 `pageSize=1000` 拿到 200 条，无法判断是「数据就这么点」还是「被服务端砍了」——**静默收敛比报错更难查**。
两条现在都走 `capPageSize` + `withPagingMeta`：回执带真实生效的 `pageIndex/pageSize`，被收敛时带 `pageSizeCapped` 与 `note`。
门禁 `PENDING` 清空，6 条带分页的列表工具全部纳入契约。

**prod 运行时门禁实测（临时 key，用完即删）**：

| 门禁 | 结果 |
| --- | --- |
| smoke | `tools=106 只读目标=49 ok=49 failed=0`（2 个需要实参，符合预期） |
| response_budget | 最大返回 109805 bytes（`list_assets(asset)`），预算 204800 |
| paging | `已接口径 6 个工具；待接：`（空） |
| rowspan | 127 行 · 46 个端口组 · 截断 IP 0 个，跨度全部一致 |
| output_contract | 54 项全过（含 `wallClock.wallMinutes`、`scan+idle=wall`） |

之前这些门禁只在本地跑（`verify_all.sh` 里没 env 就 SKIP），等于「逻辑对」但「线上那台真的对」没证据。
这轮补上了线上证据，顺带确认一件事：**门禁带 SKIP 分支时，必须至少有一次带 env 的实战记录**，否则它只是安慰剂。
## 漏洞隔离区：从「只有一个总数」到可读可处置（2026-11-30）

自动核验把证据不成立的候选挪进 `vulnerabilityQuarantine` 之后，这条链路就断了：**只有写入方，没有读者**。
界面能在 quality-report 看到一个总数（线上 85 条），MCP 侧一个工具都没有——人和 Agent 都只能看数字，
既不能判断「是真误报还是证据没取到」，也不能处置。

补上的三件东西：

| 面 | 入口 |
| --- | --- |
| REST | `POST /api/assets/vulnerability/quarantine/list`、`POST /api/assets/vulnerability/quarantine/triage` |
| MCP | `list_vulnerability_quarantine`（asset:read）、`triage_vulnerability_quarantine`（asset:write） |
| UI | 「漏洞隔离区」页（`/asset-information/vulnerability-quarantine`），默认只看待复核 |

处置语义（都可逆，全部写 operator 与时间）：`confirm` 放回看板（status=5、statusSource=human、按 hash 去重）、
`reject` 标记已处理（status=6，保留 reason）、`reopen` 回到待复核（status=1）。

**上线后抓到的两个 bug，都是「看起来成功了其实没动」**：

1. 列表返回库里原样的 `_id`（ObjectID），前端读的是 `row.id`（undefined）→ 请求体 `ids=[null]` →
   服务端跳过空 id、三项计数全 0 → 界面提示「已经是该状态」，列表一条没少。
   修法：`ListQuarantine` 统一补 `id`（`ObjectID.Hex()`），REST / MCP / 前端同名字段；
   并且「一条都没匹配」时直接报错，不再回一堆 0 让调用方误解。
2. 浏览器还在跑旧 bundle（index.html 被缓存），所以修好之后第一轮验证仍然「没变化」。
   用 `?cb=<ts>` 绕过缓存重载、并核对 `script[src]` 的 hash 与本地构建一致，才拿到真实结论——
   **部署成功不等于用户拿到新代码**。

线上实测：隔离区 85 条（`evidence-unverified-20261124` 76 / `no http block matcher satisfied` 6 / `template excluded` 2 / `jev: false_positive` 1；
状态分布 待复核 9 + 已忽略 76）。界面上点「忽略」→ 行数 9→8、total 8、提示 Updated；按 status=6 筛到 1 条；后台 `reopen` 复位后回到 9/0。
## 自检对 Agent 开放：`get_config_check`（2026-11-30）

排障时 Agent 最常被问两句话：「为什么没有新漏洞」「为什么没有任务在跑」。这两句的答案几乎都在配置面上，
而 `config-check` 之前只有 REST，没有 MCP 工具 —— Agent 只能靠人贴截图，或者猜。

新增 `get_config_check`（`system:read`），与 Web 端「配置自检」卡片**共用同一个实现**（`system.BuildItems`）。
这不是省事，是防止口径分叉：同一套判断写两遍，迟早出现「界面绿、Agent 红」的矛盾，而两边都自以为对。

工具总数 106→109（含上一轮的隔离区两个），读路径 50→52，写往返 51，未归类 0。

### 顺带两个自检项

**`vuln_scan`**：模板设了 `vullist` 但 `VulnerabilityScan` 里没勾 nuclei 插件 —— 注入分支整段跳过，
任务照跑、永远没有漏洞结果。线上读数：`templates_with_vullist=6 nuclei_selected=0`。

**`mcp_keys`**：访问面上「隐式全权」的 key。历史 key 的 `scope` 是空数组，按 `ScopeAllowed` 语义等同 `*`，
看名字像单一用途的自动化 key，实际能删项目、能停任务。线上读数 `enabled=3 implicit_full=1`（`artex`），
另外两条（`huntdeck-handoff` / `magpie-dsh`）是显式写了 scope 的。

顺带清掉一条历史测试 key（`closure-r159`，`scope=["*"]`、`tools` 只有 1 项，是早期闭环测试留下的），
现在线上只剩 operator 指定的三条：`artex` / `huntdeck-handoff` / `magpie-dsh`。
## 漏洞溯源字段：写库了，但没人看得见（2026-11-30）

隔离区 `confirm` 之后，`status=5` 在界面上能看到 —— 然后呢？`confirmedBy` / `confirmedAt` / `statusSource` / `released*` 全部丢失。
原因和上一轮的任务列表同型，但漏点在**模型层**：这些键一直只写库，`models.Vulnerability` 从来没声明过；
Go 只序列化声明过的字段，接口于是静默少一块。**任何时候都看不出「这条是谁确认的、人工还是自动、从哪儿放回来的」。**

修法两层：

1. `models.Vulnerability` 补 9 个溯源字段（statusSource / confirmedBy / confirmedAt / releasedFrom/By/At / verifyState / verifiedAt / jev）；
2. 漏洞列表新增「确认来路」列：`statusSource=human` 或 `confirmedBy` 以 `human:` 开头 → 「人工确认」，其余 → 「自动确认」，悬停显示 confirmedBy + confirmedAt。

线上实测（合成记录，验证后已删）：

```
status=5 statusSource=human confirmedBy=human:ci-prov confirmedAt=2026-11-30 02:07:23
releasedFrom=vulnerabilityQuarantine releasedBy=ci-prov
```

界面：漏洞表的「Confirmed by」列显示 `Human`。

### 门禁 `vuln_fields`（接入 verify_all）

第一版想「全量键对比」，结果被动作白名单（`"confirm"`/`"reject"`）与 `jev` 子文档打出 **21 处假阳性**，
再用花括号配对 + 顶层键 + 跳过「作为键值出现的 bson.M」收敛到 7 处，仍然是噪声。

最后放弃全量对比，改成守一条**语义契约**：谁确认的、什么时候、自动还是人工、从哪儿放回来 —— 这 9 个字段
必须同时满足「确实还在被写」与「模型确实声明了」。两个方向都查，门禁才既不会误报也不会保护死字段。

它当场抓到两处：`verifiedAt` 的写入方漏登记（真正写在 `vulnverify/autoclean/sweeper.go`），补齐后 PASS。
## 自检补齐到 10 项：新增「字典引用」（2026-11-30，第 200 轮）

扫描参数里的 `{dict.cat.name}` / `{port.name}` 是在下发前由 `ParameterParser` 替换的。
找不到时它**原样留在参数里**发给节点，只写一条服务端日志 —— 扫描器收到的是字面量占位符，
端口扫描/子域爆破静默退化，界面上完全看不出来。

线上实测：17 处方引用全部命中（`{dict.subdomain.default}` / `{dict.dir.default}` / `{port.top1000}`，
字典 28 个、端口字典 3 个），但此前**没有任何东西保证**以后改模板时不会引用一个不存在的字典。

新增自检项 `dict_refs`：扫所有模板 `Parameters` 里的占位符，与 `dictionary(category.name)`、`PortDict(name)` 对账。

```
dict_refs | OK | refs=17 dictionaries=28 port_dicts=3
```

自检现在 10 项：`templates` / `vuln_scan` / `mcp_keys` / `backups` / `scheduled_jobs` / `dict_refs` /
`subfinder_providers` / `github_monitor` / `nodes` / `llm`。每一项都是「配置存在但消费者可能没接上」的形状，
全部同时出现在 Web 端「配置自检」卡片与 MCP `get_config_check`（同一份 `BuildItems`）。
## 产出报告的字段契约（2026-11-30）

质量报告现在有三处消费：系统状态页（测绘效率 / 数据唯一性）、MCP `get_quality_report`、运维脚本。
以前改字段没有任何保护——**删掉一个键，界面只是少一行、MCP 只是少一个字段，谁都不报错**。

新增门禁 `quality_contract`：静态检查 `quality.go` 里的 `gin.H` 键是否覆盖「下游确实在读」的清单
（顶层 8 个 + `throughput` / `uniqueness` 两组嵌套）。只放确实被读的键；新增字段不用改它，删或改名才会红。

验证过会红：删掉 `"stragglers24h"` → `throughput 缺少：stragglers24h` / `QUALITY_CONTRACT=FAIL`；恢复后 PASS。

本地门禁现在 **25 道**。这一轮之后，「加字段忘接线」这类问题在四个层面都有拦截：
任务列表 projection（`task_projection`）、漏洞模型字段（`vuln_fields`）、工具数文档（`docs_count`）、
报告字段契约（`quality_contract`）。
## `export_task_workbook` 的成功路径实测（2026-11-30）

这个工具之前只验过拒绝分支（「会生成 Excel 文件」被写进了 NOTES）。这轮把它整条链路跑通：

```
export_task_workbook(taskId=map-auto-*, format=xlsx)
  → { ok:true, rows:6, fileName: efbf4b60-….xlsx }，同时登记进 list_export_records（data_type=task:<id>, quantity=6）
REST GET /api/export/download?filename=…
  → 200，Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet，11,942 字节
  → 有效 xlsx：5 张表（资产 / 子域名 / URL / 漏洞 / 敏感信息），子域名表 7 行（表头 + 6 条数据）
delete_export_files([fileName])
  → filesRemoved=1 / recordsRemoved=1，导出列表归零
```

两个细节值得记：

1. 下载参数名是 **`filename`**（不是 `fileName`）。写成驼峰会得到 400 `api.invalid_filename`，看起来像文件不存在；
2. 导出空集合也会建表（只有表头行），所以「5 张表齐全」不等于「每个集合都有数据」—— 判断产出要看行数。

写往返账本 51 → 52，NOTES 里少一条「只验非法入参」。
## 权限边界实测：受限 key 看得到几个工具、拦不拦得住写操作（2026-11-30）

其它门禁都用全权 key 跑，验的是「能不能用」，不是「该不该允许」。权限边界破了不会报错——
一个 `asset:read` 的 key 照样能删任务，而且谁都看不出来。这轮专门验了一次：

```
受限 key（scope=asset:read）
  tools/list            → 30 个（全权 110）——列表就按 scope 过滤了
  list_assets           → OK
  list_projects         → DENY insufficient scope: need project:read
  delete_task           → DENY insufficient scope: need task:write
  create_scan_task      → DENY insufficient scope: need task:write
```

新增门禁 `mcp_scope_enforce`（`scripts/ci/mcp_scope_enforcement.py`）：
需要一个只含 `asset:read` 的 key，通过 `SS_MCP_KEY_LIMITED` 传入；未设置时脚本输出 `=SKIP`。

顺带把 `verify_all.sh` 的 `gate()` 教会了 SKIP：以前只要不是 `=PASS` 就判 FAIL，
所以这类「需要外部凭据」的门禁只能靠外层写 `SKIP` 前缀。现在脚本自己声明 `=SKIP` 就够了，
汇总里仍然显示「没跑」，不会假装绿。

一个实现细节：scope 不足时服务端**有时回 HTTP 403、有时回 JSON-RPC -32003**，
门禁两种都要接住——只处理后者会把「正确地拒绝了」当成脚本崩溃（本轮实测先踩了一次）。
### 三条边界一次性验完（2026-11-30 补）

同一个门禁现在还覆盖限速与过期（给了 `SS_TOKEN` 才会跑，会用 REST 临时建 key、跑完即删）：

```
受限 key（asset:read）    tools/list 30/110；list_assets OK；delete_task / create_scan_task → insufficient scope
限速（rateLimitPerMin=2）  4 次连调 → [200, 200, 429, 429]
过期 key（expiresAt 设过去）→ HTTP 403 "API key has expired"
```

跑完自动清理，线上仍然只有 operator 指定的三条 key（`artex` / `huntdeck-handoff` / `magpie-dsh`）。

一个自查纠错：我先前用 `grep -r RateLimit internal/mcp internal/api/handlers` 得出「限速没接线」的结论——**是错的**。
它接在 `internal/api/middleware/apikey.go` 里（`CheckRateLimit(keyID, limit)`），我 grep 的目录没覆盖到。
**「搜不到」不等于「没实现」**，这次靠实跑 `[200,200,429,429]` 才发现自己的结论错了。
## `update_project`：补上「只能建不能改」，以及它自己踩的一个坑（2026-11-30）

MCP 此前只有 `create_project` / `delete_projects`：改名、加标签、换模板都得走 Web 端，
或者「删了再建」——后者会把项目 ID 换掉，任务归属与绑定关系全部要重接。

新增 `update_project`（`project:write`），关键设计是**局部更新**：
REST 的 `/api/project/update` 是整条替换，只传 name 会把 tag/target/ignore 清空，
所以工具先读当前项目、再合并调用方明确给出的字段（指针类型区分「没传」与「传空串」），最后回读返回。

**上线后第一次自测就抓到我自己的 bug**：只改 tag，项目的 `target` 就没了。
根因是「项目目标不在 project 文档里」——它在独立的 targets 集合（`GetProjectContent` 也是单独取的），
所以 `models.Project.Target` 永远是空串；而 REST 的 `UpdateProject` 会 `UpsertProjectTarget(id, "")`，
空串等于清空。修法：用 `projectService.GetTarget(id)` 取当前目标当底值。

修复后线上验证（合成项目，验证完已删除）：

```
create → 从 list_projects 的标签树里拿到 id
update tag      → tag=after-tag，name 不变，target 仍在（ci-rt-….invalid）
rename + tag="" → 名字变、tag 真被清空、target 仍保留
不存在的 id      → ERR（拒绝分支）
```

工具总数 110 → **111**（读 53 / 拒绝 71 / 写往返 52 / 未归类 0）。
这条也说明了「写工具必须回读验证」：只回 `ok` 的话，这次的目标清空根本发现不了。
## `update_scan_template` 与一处「三套口径」（2026-11-30）

补 `update_scan_template` 时踩到比新工具更值钱的东西：**克隆生产 `default` 模板被 400 拒**，理由是缺 `DirScan`。
追下去发现三处各自维护「哪些模块算核心」：

| 位置 | 口径 |
| --- | --- |
| 模板保存（`services/task/template`） | 8 个：SubdomainScan / PortScan / PortFingerprint / AssetMapping / AssetHandle / URLScan / WebCrawler / URLSecurity / DirScan |
| 配置自检（`handlers/system`） | 3 个：SubdomainScan / PortScan / URLScan |
| 节点 compose `SS_SKIP_MODULES` | 直接跳过 DirScan / WafScan / VulnerabilityScan / WebCrawler |

三处不一致的直接后果：**生产在跑的 `default` 模板自己不满足保存校验**，改一次就会被拒；
而它缺的那几个模块，节点在测绘档里本来也不执行——强制要求等于逼用户填一个不会跑的模块。

收敛做法：

- 新增 `internal/constants/template_modules.go` 作为唯一真相源：
  `TemplateCoreModules`（子域/端口/URL——少了就真的没有资产面）、`TemplateAdvisoryModules`（其余，含 DirScan/VulnerabilityScan）；
- 模板保存与配置自检都引用常量；advisory 留空仍写 warning，但两个模块的后果分别说清楚：
  `VulnerabilityScan` 空 = 不跑 nuclei；`DirScan` 空 = 目录/备份/webshell 面为空；
- 新增门禁 `module_policy`：两处必须引用常量，不得再出现本地字面量列表。

`update_scan_template`（工具 111 → **112**）的语义是局部更新：`name` / `vullist` 传了才覆盖；
`modules` 只覆盖列出的模块，未列出的原样保留；`parameters` 按模块合并。实现用「现有模板 marshal 成 map 再覆盖」，
避免逐字段抄写时漏一个等于悄悄清空。线上实测（克隆 default → 改 name/vullist → 回读 → 删除）：

```
create OK  → before: vullist=[All Poc] sub=2 url=2
update OK  → after : name=…-v2 vullist=[All Poc] sub=2 url=2（未列出的模块保持）
不存在的 id → ERR；delete → deleted=1
```

工具 112 → **113**：补 `preview_batch_export`。起因是排查「导出界面选不到 `confirmedBy`」时发现
两条字段清单（`models.Field` 与 `export/schema.go`）会各自漂移，而 MCP 侧只有前者可见、后者完全看不见。
同一轮的根因是 `models.Field["vulnerability"]` 没跟 `models.Vulnerability` 一起加溯源字段，
所以 `get_export_fields` 一直返回旧 13 列。两处都补上，并让 `vuln_fields` 门禁同时守两条清单（负向测试过）。

## 顺带补的一个大洞：Go 单测从来没进门禁

`verify_all.sh` 的 `go` 项一直只跑 `build + vet`，**`TestXxx` 从未被执行**。
这次改模块口径时 `template_validate_test.go` 还按旧口径断言（缺 DirScan 应报错），红着也没人知道——
本地门禁现在 **30 道**。

## 导出有**三套名字**，别混（2026-11-30 线上逐个探过）

同一件事「导出」在三个地方用三套标识符，混用会得到 not found / unknown export type：

| 入口 | 取值集合 | 例子（有效） | 例子（无效） |
| --- | --- | --- | --- |
| `get_export_fields(index)` | **集合名**（`models.Field` 的键，16 个） | `asset` `subdomain` `UrlScan` `httpAsset` `RootDomain` `app` `mp` `crawler` `otherAsset` `DirScanResult` `SensitiveResult` `SubdomainTakerResult` `vulnerability` `IPAsset` `asset_fileleak` `asset_npoc_service` | `url` `ip` `poc` `sensitive` `cip` |
| `create_export_task(index)` | **检索索引**（`helper.SearchKey`，13 个） | `asset` `subdomain` `UrlScan` `PageMonitoring` `RootDomain` `app` `mp` `crawler` `DirScanResult` `SensitiveResult` `SubdomainTakerResult` `vulnerability` `IPAsset` | `httpAsset` `otherAsset` `url` `ip` |
| `preview_batch_export(type)` | **batch 导出类型**（`exportSpecs`，15 个） | `site` `domain` `ip` `url` `ip_port` `cip` `wih` `asset_ip` `asset_domain` `asset_site` `asset_wih` `vulnerability` `sensitive` `fileleak` `npoc_service` | `asset` `subdomain` `httpAsset` |

三套集合的关系不是包含：`url` 只在 batch 口径里合法；`subdomain` 在集合名与检索索引里合法、在 batch 口径里非法（那边叫 `domain`）；
`IPAsset` 是集合名，但**不在**检索索引里，所以能 `get_export_fields(IPAsset)`、不能 `create_export_task(index=IPAsset)`。

工具描述现在写的是各自真实清单（`preview_batch_export` 的 type 列表由 `export.ExportTypes()` 拼出来，不会写死）；
`get_export_fields` 报错时直接列出可用集合名（`models.ExportFieldKeys()`），不用猜。

### 新门禁 `export_spec`

「能导出的集合，必须能查到字段清单」：`exportSpecs` 里出现的每个 `Collection` 都要在 `models.Field` 里有同名条目。
第一版就抓到两个真缺口 —— `IPAsset`（`type=asset_ip` 的源集合）和 `asset_fileleak` / `asset_npoc_service`
（节点侧写入、服务端只读导出的两张表）：导出有它们，`get_export_fields` 却是 `not found`，用户只能全用默认列。
补进 `models.Field` 后 PASS。负向测试：把 `IPAsset` 改名成 `IPAssetX`，门禁立刻 `EXPORT_SPEC_FIELDS=FAIL (集合缺口=1)`。

顺带一条：`export_spec` 还检查每个字段列表非空且无重复 —— 重复列会让 xlsx 出现两列同名，
下游按列名取值时拿到哪一列是由 excelize 决定的，属于「看起来对、其实不确定」。

### 自我纠正：检索索引不是 8 个，是 13 个

上一版我把 `helper.SearchKey` 数成 8 个（只扫了前 60 行就下结论），据此写成「三套名字」的表格，
于是 `create_export_task` 的描述少列了 `PageMonitoring` / `RootDomain` / `app` / `mp` / `crawler` / `IPAsset`。
这一版按行扫描到顶格 `}` 为止重新取：**13 个**，描述与表格都改了。
教训跟前面几次一样：口径靠一次 grep 是数不准的，得解析结构。

### `export_spec` 的反方向：索引也要能查字段

`PageMonitoring` 就是这么漏的 —— REST 导出对它还有一条特殊口径（`searchQuery["hash"] = $size 2`，
只导有变更的页面），说明它是一等公民；但 `models.Field` 里没有条目，
`create_export_task(index=PageMonitoring)` 能导、`get_export_fields(PageMonitoring)` 却是 not found。
现在是断言：`SearchKey` 的 13 个索引必须都在 `models.Field` 里。负向测试（`PageMonitoring`→`PageMonitoringX`）立刻 FAIL。

还剩下的口径差（门禁会打印、不算错）：`asset_fileleak` / `asset_npoc_service` 有字段清单、能 preview，
但 `SearchKey` 里没有索引，所以 **`create_export_task` 导不了这两张表**。
这不是死路：`export_batch_csv` 走的正是 batch 口径（`exportSpecs`），这两张表实测能导 ——
`fileleak` 0 行 → 仅表头 69 字节；`npoc_service` 8453 行 / 682,973 字节，下载 `Content-Type: text/csv; charset=utf-8`。
要彻底并轨，得给它们补 `SearchKey` 字段映射（会动搜索面），目前按 batch 口径走。

## IPAsset 行跨度：不能交给「按行砍」的预算裁剪

`list_assets(asset_type=IPAsset)` 是「IP 分组 + 端口子组」的展开视图，前端 `IP.vue` 直接拿
`ipRowSpan` / `portRowSpan` 做 el-table 合并单元格。而 `jsonToolResultSlim` 超 128 KB 时
会把最大的列表反复砍半 —— 砍在某个 IP 中间，跨度还是原值，表格整片错位。

线上门禁 `mcp_rowspan` 抓到过两次：

```
ip 194.156.202.140  ipRowSpan=200  实际 49 行
port=1023           portRowSpan=3  实际 2 行
ip 34.110.180.34    ipRowSpan=200  实际 23 行   ← 第二次，是量错了单位
```

现在的顺序（`internal/mcp/rows_budget.go` + `listAssets`）：

1. 缩进序列化后 ≤ 128 KB → 原样返回，不动一个字段；
2. 超了 → 先做与 slim 相同的长串瘦身（512 字符），再量；
3. 还超 → 按 IP **整组**裁（末尾一组放不下就按行截断），随后无条件按「实际留下的行」重算
   `ipRowSpan` / `portRowSpan`，回执里给 `rowsTrimmed` / `droppedIPs` / `note`。

踩过的两个坑都记在这里，避免再犯：

- 第一版只在「估算大小超预算」时裁，没有先瘦长串 → 小页的 banner 被平白截掉；
- 第二版量大小用紧凑 `json.Marshal`（185 行 ≈ 60 KB），而 slim 量的是 `MarshalIndent`（同一页 140 KB）
  → 我的判断说「放得下」，slim 照样砍断。**同一份数据，两处必须用同一种口径量。**

修复后线上实测 page1：228 行 / 10 个 IP，跨度全部自洽，回执里没有 `truncated` —— 瘦完长串就进预算，一条没裁。

## 结果集（result_set）：把选中项留得住

对标 ARL-Next `assetSite` / `site` 的 `save_result_set`。我们原来只有
`create_scan_task(targetTp=select, targetIds)` —— 覆盖的是「选完立刻扫」，选完就散了；
想把一批站点留到明天再扫、或者发给别人扫，只能自己抄一遍 URL。

```
create_result_set(items, type?, note?)   去空去重，上限 5000，返回 resultSetId
get_result_set(id)                       取回完整 items
list_result_sets(limit?)                 只回元信息（items 上千条会把响应撑爆）
delete_result_set(id|ids, confirm=true)  create 的反操作
```

闭环的关键一步在 `create_scan_task`：新增 `resultSetId`，传了就把结果集的 items 拼成 `target`
（`targetSource` 强制 `general`）。**与直接传 `target` 互斥** —— 同时给会说不清以谁为准，直接拒：

```
resultSetId 与 target 不能同时给：想用结果集就别再传 target
```

线上往返实测（2026-11-30）：

```
create_result_set(items=[a, b, a, ""])  → total=2（去空去重）
get_result_set(id)                       → ["ci-rt-a.invalid", "ci-rt-b.invalid"]
create_scan_task(resultSetId=…)          → task.target = "ci-rt-a.invalid\nci-rt-b.invalid"
create_scan_task(resultSetId + target)    → 明确报错（如上）
delete_result_set(confirm=true)          → deleted=1, missing=[]；再 get 报不存在，任务残留 0
```

界面入口（第 217 轮补上）：资产列表的「操作」菜单里多了「保存为结果集」（勾选行 → 传 ids + index，
后端用与建任务同一套 `GetTaskTargetByIDs` 解析成 URL/域名；只有 asset / RootDomain / subdomain /
UrlScan 支持按 id 解析，其余类型明确提示不支持）；管理页在 `#/asset-information/result-set`，
能看列表、开详情抽屉（全文 + 复制全部）、删除。

反向入口（第 221 轮）：结果集页每行有「建任务」，直接开建任务弹窗并预置「从结果集 + 该条 id」。
预置是通过 `AddTask` 的两个可选 props（`presetTargetSource` / `presetResultSetId`）做的，
赋值写在 `targetSource` 的 watch 之后（那个 watch 会清掉非 resultSet 来源的 `resultSetId`），
并强制拉一次列表 —— 否则框里只有一个裸 id 没有 label。

REST 面（同一仓库）：`POST /api/result-set`、`GET /api/result-set/list`、`GET /api/result-set/:id`、
`POST /api/result-set/delete`（需 confirm=true）。

`POST /api/task/add` 也认 `resultSetId`（与 MCP 的 `create_scan_task(resultSetId)` 同一条路）：
handler 把 items 拼成 `target`、`targetSource` 置 `general`，与 `target` 互斥。

`models.Task.ResultSetID` 是**落库**的（`bson:"resultSetId,omitempty"`）。一次性任务建完就有了
解析好的 `target`，这个字段只是留痕；**计划任务**靠它每轮重新读结果集
（`services/task/common/common.go`：`ResultSetID` 优先于 `Target`，读失败直接报错而不是扫空）。
`/api/task/scheduled/add` 只校验结果集存在、不解析；所以计划任务的 `target` 本来就是空的，
`RunScheduledTaskNow` 的守卫是「`Target` 与 `ResultSetID` 都空」才拦。

线上实测（2026-11-30）：`POST /api/task/add {resultSetId}` → 建出的任务 `taskNum=2`，
`get_task.target` = `"ci-rs-a.invalid\nci-rs-b.invalid"`；同时传 `target` 返回 400。
注意**任务列表不返回 target**（详情才 join 出来）—— 验证要看 `get_task`，别用列表项判空。
