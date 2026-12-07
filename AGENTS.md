# ScopeSentry 工作区开发规范

本规范适用于 `_tools/ScopeSentry/`（`NightGlowww/ScopeSentry`）及配套扫描节点仓 `_tools/ScopeSentry-Scan/`（`NightGlowww/ScopeSentry-Scan`），继承上级 [`security_workspace/AGENTS.md`](../AGENTS.md)（含修改第三方库 API 前先查 `context7` 的开发纪律）。

---

## 1. 工作区边界与权威入口

- **双仓分工**：
  - 服务端 / Web UI / MCP / 调度与对账：`NightGlowww/ScopeSentry`（`origin`），上游 `Autumn-27/ScopeSentry`（`upstream`）。
  - 扫描节点执行器：`../ScopeSentry-Scan/`（`fork`: `NightGlowww/ScopeSentry-Scan`，`origin`: `Autumn-27/ScopeSentry-Scan`）；服务端内仅在 `scripts/ops/node-patches/` 留存热补丁或验证脚本。
- **核心手册索引**（改动对应域前先读）：
  - 工程化约定、测试分层与静态门禁：[docs/engineering.md](docs/engineering.md)
  - CI/CD 构建、zstd 传输与自动回滚：[docs/CI-CD.md](docs/CI-CD.md)
  - 语义化版本与发布流程：[docs/VERSIONING.md](docs/VERSIONING.md)
  - 129 个 MCP 工具手册与使用契约：[docs/MCP.md](docs/MCP.md)（面向外部接入见 [SKILL.md](SKILL.md)）
  - 5 分钟只读巡检清单：[docs/ops/PATROL_CHECKLIST.md](docs/ops/PATROL_CHECKLIST.md)
  - 生产运维与故障手册：[RUNBOOK.md](RUNBOOK.md)
  - ARL-Next 1.5.2 对齐路线：[docs/ARL_NEXT_PARITY.md](docs/ARL_NEXT_PARITY.md)
- **凭据与数据库隔离**：
  - 严禁打印、回显、记录进文档或提交 `.env`、`PLUGINKEY`、明文 `ssk_*` API Key、Cookie、Webhook URL、Mongo/Redis 密码或 SSH 私钥内容。
  - `make test-integration`（`internal/bootstrap`）在包 `init` 阶段即连接真实环境变量指向的 Mongo/Redis；**严禁在指向生产库时跑集成测试**。纯单测一律放在不 import `internal/bootstrap` 的叶子包，并防御 `mongodb.DB == nil` / `redis.Client == nil`。

---

## 2. Linear 同步工作流（自动闭环）

所有 ScopeSentry 的新功能开发、缺陷修复、状态机/策略/调度调优、根因复盘与线上发版，**自动**同步至 Linear 项目 **ScopeSentry**：

- **项目链接**：`https://linear.app/night98/project/scopesentry-68c0e5072f75`
- **Team**：`Sec-Atlas`（`SEC`）｜ **Project**：`ScopeSentry`（`P-SEC-21` / `scopesentry-68c0e5072f75`）
- **状态流转**：`Backlog` → `Todo` → `In Progress` → `In Review` → `Done`（另有 `Canceled`、`Duplicate`）
- **工具通道**：通过 `linear` MCP（`list_issues` / `get_issue` / `save_issue` / `save_comment` / `save_status_update`）操作。

### 2.1 触发与分流规则
- **自动建单 / 关联单**：新功能（`[feat]`）、缺陷修复（`[fix]`）、策略/性能/架构改进（`[improvement]` / `[insight]`）、发版汇总（`[batch]`）。
- **免建单**：纯拼写修正、单行注释/格式化、只读问答排查或例行 `patrol.sh` 只读巡检；若明确隶属已有 `SEC-xxx`，在原单补充评论即可，不重复建单。

### 2.2 五阶段同步协议

| 阶段 | Linear 动作 | 规范要求 |
|---|---|---|
| **1. 立项 / 接单** | 先 `list_issues(project="P-SEC-21")` 查重；无对应单则 `save_issue` 创建 | 标题带 `[feat\|fix\|improvement\|insight\|batch]` 前缀；`team="SEC"`、`project="P-SEC-21"`、`assignee="me"`；按需打 `Feature`/`Bug`/`Improvement` 标签并设置优先级（P1 Urgent / P2 High / P3 Medium / P4 Low）。正文写明**背景/实测现象、根因或方案、验收标准**。 |
| **2. 开工执行** | 通过 `save_issue` 将状态推至 **`In Progress`** | 遇到前置阻塞或等待产品/架构决策时保持 `In Progress` / `Todo`，并用 `save_comment` 记录阻塞点与待决选项。 |
| **3. 提交 / 评审** | 代码提交或开 PR 后推至 **`In Review`**（单人直推 `main` 且紧接发版部署时可直接进入第 4 步） | Commit message 或 PR 标题携带 `SEC-xxx`；如开 PR 或关联合并，附上 commit / PR 链接。 |
| **4. 发版与部署** | 生产部署、冒烟与线上观察通过后，将本次涵盖的所有 `SEC-xxx` 推至 **`Done`**，并在每条单下调用 `save_comment` | 评论固定包含四项：**版本号与 Commit SHA**、**变更摘要**、**实测验证命令/线上观测结果**、**已知限制或未覆盖项（诚实标注）**。 |
| **5. 项目状态播报** | 每次生产发版或阶段收口后，对项目 `P-SEC-21` 调用 `save_status_update` | 简述新版本号、线上健康状态、核心指标对比、本版交付的 `SEC-xxx` 清单与待决策事项。 |

### 2.3 诚实收口纪律
- **未实测不得标 `Done`**：仅完成编码但尚未通过本地门禁或生产部署验证时停留在 `In Review`；仅做部分修复或存在未测路径必须在正文或评论显式注明。
- **取消或重复单**：使用 `Canceled` 或 `Duplicate` 并在评论写明原因或替代单号，不直接删单。

---

## 3. 架构不变量与硬踩坑清单

以下每条均为线上实测踩坑后固化的系统不变量，改动相关模块前必须核对：

1. **任务状态机唯一权威源**：
   - 「运行中」以扫描节点写入的 Redis 集合 `node:*:runningTasks`（15 秒原子快照）为唯一权威源；读路径与统计路径禁止与 Mongo `status=1` 做并集。
   - `stoppedByUser=true` 粘性优先：用户主动停止的任务，在列表、筛选、看板与测绘统计中一律不得计为或展示为「运行中」，也不得被 `reconcile` 翻回 `status=0/1`。
   - 任何将任务置入终态（`status=3` 完成 / `status=4` 失败）的路径（正常结束、`ProgressSummary` 收尾、`reconcile`、`watchdog`、`rejectTask`）必须同时保证：`endTime` 非空、`taskstats.Freeze` 快照落库、`taskstats.NotifyTerminal` 在写库成功后触发。
   - `failCode` 必须与 `internal/failreason/failreason.go` 及前端三语文案严格对齐（受 `scripts/ci/failcode_drift.py` 守卫，不得凭空造未登记的 `failCode`）。
2. **节点运行时配置唯一权威源**：
   - 节点模块并发的唯一权威源是 Redis hash `node:<名>.modulesConfig`（改 `config/modules.yaml` 或 Mongo 会被覆盖）；节点重跑时优先查清该参数在几处读取。
3. **前端产物 `embed.FS` 三步同步铁律**：
   - 部署仅编译 Go 二进制，前端通过 `embed.FS` 嵌在 `cmd/main/static/`。改动 `frontend/src/` 后**必须**执行三步并一起提交：
     ```bash
     cd frontend && pnpm run build:pro
     rm -rf ../cmd/main/static/* && cp -R dist-pro/. ../cmd/main/static/
     cd .. && python3 scripts/ci/frontend_sync.py
     ```
   - 部署后用 grep 二进制核对关键文案已进入最终二进制，不要只看源码。
4. **Go / MCP / UI 契约门禁**：
   - **叶子包测试**：纯单测不 import `internal/bootstrap`，不连库，保证 `make test-hermetic` 与 `scripts/ci/go_tests.sh` 离线可跑。
   - **MCP `jsonschema` tag**：首 token 禁止出现 `=`，否则 `go-sdk` 注册阶段 panic 导致工具静默消失（`jsonschema_tag_check.py`）。
   - **写路由与 MCP 闭环**：新增写路由必须带用例并有前端入口或显式登记（`rest_closure.py` / `ui_api_closure.py`）；新增 MCP 工具必须同步 `docs/MCP.md` 并具备成对反操作或不可逆声明（`mcp_closure.py` / `mcp_tool_pairing.py` / `docs_tool_count.py`）。
   - **前端投影与样式**：新增任务/漏洞等展示字段必须同步更新列表 Mongo projection（`task_projection_fields.py`、`vuln_field_exposure.py`）；`el-table` formatter 单元格类名禁止写在 `<style scoped>` 中（`scoped_cell_css.py`）；标签色只用 Element Plus 语义色或用户覆盖表（`tagColorProps`）；views 下 `ElPagination` 须带空态门（`vue_template_guard.py`）。
   - **根域归并统一入口**：所有根域归一与公共后缀剔除一律走 `internal/utils/rootdomain`（PSL 单一实现），禁止手写按点切割。
5. **观测与实验纪律**：
   - 严禁混淆「模块耗时」与「任务墙钟」、「入队到结束时长」与「真实执行时长（`TaskInfo:start` / `startedAt`）」、「队列背压」与「状态泄漏」。
   - 更改参数或调度策略前先确认当前唯一权威读取点，改动后用实际曲线/对照数据验证，不靠单点采样下结论。

---

## 4. 开发、校验与发版部署纪律

1. **轻量日常校验（优先执行，避免无意义耗时重跑）**：
   - Go 改动：`gofmt -l .` 无输出、`go build ./...`、`go vet ./...`、受影响包定向单测 + `make test-hermetic`。
   - 前端改动：`make frontend-lint` + `make frontend-test`（涉及构建/样式/语言包时跑 `make frontend-check` + 三步同步）。
   - 涉及路由 / MCP / 模型投影 / failCode / 模板等契约面时，运行本地离线总门禁：
     ```bash
     bash scripts/ci/verify_all.sh   # 末尾必须输出 VERIFY_ALL=PASS
     ```
   - 耗时的全量 `-race` / 集成测试仅在具备隔离测试库或按需全量审计时执行，不在日常小改中空转。
2. **Git 提交与分支**：
   - 按逻辑单元拆分提交：`<type>(<scope>): <summary> (SEC-xxx)`。
   - 可选启用本地 pre-commit hook：`git config core.hooksPath .githooks`。
3. **版本与生产部署**：
   - 版本号维护在 `version.json` 的 `server` 字段（**不要加 `v` 前缀**，前端会自动拼接，加了会显示 `vv2.0.xxx`）。
   - 提交并 `git push origin main` 后，通过开发机编译部署到生产（端到端约 27s，内置四项冒烟与自动回滚）：
     ```bash
     ssh dev-tx-sh-app-01 ~/ss-build/deploy.sh          # 部署 main
     ```
   - 如需正式发布 tag / GitHub Release，使用 `./scripts/release.sh X.Y.Z "<说明>"`。
4. **部署后实测验收**：
   - 核对 `/healthz`（HTTP 200 & `version`）、MCP `get_system_info` / `get_dashboard_stats` / `get_mapping_status` / `list_nodes` 口径一致。
   - 运行只读巡检或生产契约检查：
     ```bash
     bash scripts/healthcheck.sh
     # 或带凭据跑 scripts/ops/patrol.sh / scripts/ci/verify_prod.py
     ```
