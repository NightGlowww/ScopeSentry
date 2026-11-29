# 生产门禁实跑记录（闭环证据）

> **历史快照（工具面 101 个时期的一次线上门禁运行记录）**：计数已过时，方法仍可复用。

> 用途：回答「功能链路到底闭没闭环」。这里只记录**对生产实例实跑**的结果与可复现命令，
> 不写成建议、不代替代码里的断言。凡是在本地靠 mock 跑的门禁不算数，必须打真库真 API。

采集时间：2026-11-29 05:46–05:52（Asia/Shanghai），目标 `http://100.115.186.92:8082`，
版本 2.0.410，commit `f2f66502`。

## 结果一览

| 门禁 | 结果 | 规模 |
| --- | --- | --- |
| `verify_all.sh`（本地静态门禁） | PASS | 14 项（含 typecheck / i18n_keys / cell_css / dead_code / failcode / mcp_param） |
| `integration.sh`（真 Mongo+Redis） | PASS | 534 例 |
| `mcp_sweep.py`（MCP 工具矩阵） | PASS | 50 个读工具 + 67 个写工具守卫断言 |
| `mcp_output_contract.py`（MCP 输出契约） | PASS | 32 条断言（分页夹紧、字段一致性、越界行为） |
| `filter_matrix.py`（过滤项矩阵） | PASS | 15 条（每个索引的代表性过滤键真的能筛出东西） |
| `write_ghost_probe.py`（写接口幽灵 id） | PASS | 14 条（对不存在的 id 必须 4xx，不能假成功） |
| `column_field_check.py`（列表列 ↔ 接口字段） | PASS | 4 条待人工确认（已逐条核对，见下） |

## MCP 工具面（101 个工具）

`mcp_sweep.py` 自带覆盖率差集：它会把 `tools/list` 与脚本里的 READ/GUARD 名单做差，
**有工具没被点名就 FAIL**。本次 50 读 + 67 守卫，没有缺席工具：

- 读类：用真实 id 断言 `isError=false`，并抽查口径一致性
  （`asset` total 45365 与 `count_assets` 一致；`subdomain` 214934 一致）；
- 写类：只喂不存在的 id / 非法参数，断言 `isError=true`——这是防「假成功」的核心；
- 分页：`pageSize=100000` 必须被夹到 ≤200/≤500 行，不能把库拖出来。

## 4 条「待人工确认」的实际结论

脚本只报「有 formatter 但接口没这个字段」，逐条核对后都不是 bug：

| 列 | 结论 |
| --- | --- |
| `NpocService.vue` `insertTime` | 接口回的是 snake_case `insert_time`，formatter 里已显式兜底两种命名 |
| `SchedulerTab.vue` `intervalMinutes` | 值在 `task.config.intervalMinutes`，formatter 读的是嵌套字段 |
| `ScheduledTask.vue` `state` | 列表接口回 bson 名 `scheduledTasks`，formatter 两种都读 |
| `Task.vue` `policyWarnings` | 字段是 `omitempty`，只有套用过扫描策略且产生告警的任务才有；当前生产 0 条任务套过策略，所以整列显示 `-` 是正确表现 |

## 可复现命令

```bash
export SS_BASE=http://<host>:8082
export SS_TOKEN=<登录拿到的 access_token>
export SS_MCP_KEY=<持 * scope 的 MCP key>
python3 scripts/ci/mcp_sweep.py
python3 scripts/ci/mcp_output_contract.py
python3 scripts/ci/filter_matrix.py
python3 scripts/ci/write_ghost_probe.py
python3 scripts/ci/column_field_check.py
```

MCP key 用完即删：本次临时 key `it-sweep-1795902410` 已删除，生产 key 集合仍为
`huntdeck-handoff` / `magpie-dsh` / `artex` 三个。

## 这一轮没有覆盖到的

- 前端路由级回归只有静态审计（`ui_api_closure` / `cell_css` / 逐页 DOM 量测），
  没有浏览器端 E2E；拦截点靠 `ui_layout_audit.js` 手动跑；
- `maxTaskNum > 1` 的并发行为没有样本，见 `QUEUE_THROUGHPUT_EVIDENCE.md` §4。
