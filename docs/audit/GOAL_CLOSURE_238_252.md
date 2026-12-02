# 本轮目标收口（第 238–252 轮）

按四条目标逐条对证据。写的是**做了什么、证据在哪、还有什么没做**。

## 目标 1：继续深度提升工程能力

| 工作 | 证据 |
|---|---|
| 房源归并抽成 PSL 单一实现 | `internal/utils/rootdomain`，MCP/REST/feeder 三处共用；含私有后缀与 IP 拒绝的用例 |
| 候选排序改为按实测产出 | `scripts/ops/mapping_yield.py`；策略后 1~5 档任务从 204 → 0，零产出 59% → 6% |
| 巡检状态机修正 | `runningStillActive` + `nodetasks.Hosts`；`stale->failed` 在 22:23 后归零 |
| 删除任务清理节点声明 | `SREM node:*:runningTasks`；mongo 与 redis 从 5 vs 1 变为 4 vs 4 |

## 目标 2：UI&UX 深度提升

| 工作 | 证据 |
|---|---|
| 仪表盘「测绘进度」卡片 | 线上实测：36% 进度、已测绘 1137 / 未测绘 2041、17.5 个/小时、预计 4.9 天 |
| NPoC 服务页导出 CSV | 页面按钮渲染实测；接口 8.66 MB / 108,862 行 |
| 模板 POC 与漏洞阶段不匹配的提示 | 编辑弹窗 warning |
| FOFA 三种失败原因可区分 | 自检项 `fofa_provider` |
| 重复筛选行检测 | UI_AUDIT 46 条记录 0 违规 |

## 目标 3：对齐 ARL-Next

上游最后一次提交是 2026-11-28（nginx 安全 PR，对我们不适用：静态资源由 Go 直出）。
1.5.2 的能力已在更早的轮次对齐完毕（端口字典、多工作表导出、终态统计、发现时间筛选等）。

**未做**：`e9ebc651` 把 Nmap 端口服务与 Python 插件服务融合成统一单端点视图 —— 两个数据模型的重构。

## 目标 4：功能链路闭环（尤其 MCP）

| 门禁 | 结果 |
|---|---|
| VERIFY_ALL / VERIFY_PROD | PASS / PASS（临时 key 已回收）|
| INTEGRATION | PASS，597 个用例 |
| MCP_SMOKE | 59/59 只读工具可调 |
| MCP_OUTPUT / CLOSURE / PAIRING / SCHEMA_STRICT | 全 PASS（129 工具，未归类 0）|
| WRITE_GHOST | 14 个写探针，不假成功 |
| UI_API_CLOSURE / UI_AUDIT / EXPORT_SPEC | PASS |

链路六段（供给→队列→节点→对账→落库→展示）各自的判定依据写在 `CLOSURE_2026-12-02.md`。

## 仍然开着的（不粉饰）

1. 6 个模板设了 `vullist` 但没勾 nuclei —— 扫描行为取舍，需拍板；
2. `artex` MCP key 没写 scope（等同全权）；
3. 最新备份是 11-28 —— 由运维侧定时任务决定；
4. 上游 `e9ebc651` 统一服务视图未做；
5. 节点侧 `stop` 语义缺失：服务端判失败后节点仍会把它跑完；
6. 节点循环仍会缓慢退化，当前靠 180 分钟循环看门狗兜底（重启一次约 15 分钟冷启动）。

## 数字口径提醒

**22:45 之前的吞吐数字量的是故障，不是产能**（20h 完成 4、21h 完成 1、22h 完成 15）。
要看产能，取「连续两小时 `RUN` 与 `runningTasks` 一致」的窗口。
