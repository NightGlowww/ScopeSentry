#!/usr/bin/env bash
# 一键本地门禁：不碰线上数据，全部可重复。线上契约用 scripts/ci/verify_contract.sh（需要 SS_BASE/SS_TOKEN）。
#
# 每条门禁的契约只有一条：最后一行必须出现 =PASS。没有就打印输出尾部并以 1 退出，
# 避免「脚本跑失败但汇总看起来是绿的」这种最糟的情况。
#
# 用法：bash scripts/ci/verify_all.sh
set -uo pipefail
cd "$(dirname "$0")/../.." || exit 2
FAIL=0

gate() {
  local name="$1"; shift
  local out
  out=$("$@" 2>&1)
  if printf '%s' "$out" | grep -q '=PASS'; then
    printf '  OK   %-18s %s\n' "$name" "$(printf '%s' "$out" | grep '=PASS' | tail -1)"
  elif printf '%s' "$out" | grep -q '=SKIP'; then
    # 需要外部凭据的门禁：脚本自己声明 SKIP，汇总里照样能看见它「没跑」
    printf '  SKIP %-18s %s\n' "$name" "$(printf '%s' "$out" | grep '=SKIP' | tail -1)"
  else
    printf '  FAIL %-18s\n' "$name"
    printf '%s\n' "$out" | tail -12 | sed 's/^/        /'
    FAIL=1
  fi
}

echo '== 本地门禁 =='
gate typecheck    bash scripts/ci/typecheck.sh
gate frontend_sync python3 scripts/ci/frontend_sync.py   # 前端产物不能旧于源码
# 前端单测：150 个用例（含 i18n 用词、failReason 码表、策略/严重度工具函数）
gate unit_tests   bash scripts/ci/unit_tests.sh
gate i18n_keys    node scripts/ci/i18n_keys.js
gate i18n_hardcode python3 scripts/ci/i18n_guard.py
gate feedback     python3 scripts/ci/feedback_guard.py
gate payload      python3 scripts/ci/frontend_payload_contract.py
gate scope_drift  python3 scripts/ci/mcp_scope_drift.py
gate mcp_closure  python3 scripts/ci/mcp_closure.py --strict
# 成对性：create_/add_/start_ 类工具必须有反操作或显式登记不可逆（防「只能建不能删」）
gate mcp_pairing  python3 scripts/ci/mcp_tool_pairing.py
gate mcp_schema_strict python3 scripts/ci/mcp_schema_strictness.py
# jsonschema tag 第一个 token 里的等号会让 go-sdk panic、工具静默消失（2026-11-29 与 11-30 各踩一次）
gate jsonschema_tag python3 scripts/ci/jsonschema_tag_check.py

# Go 侧：能编译 + vet 干净（不跑需要 Mongo 的集成测试）
GO_OUT=$(go build ./... 2>&1); GO_RC=$?
GO_OUT2=$(go vet ./internal/mcp/... ./internal/services/maintenance/... ./internal/services/task/taskstats/... 2>&1); GO_RC2=$?
if [ "$GO_RC" = "0" ] && [ "$GO_RC2" = "0" ]; then
  printf '  OK   %-18s go build + vet\n' go
else
  printf '  FAIL %-18s go build/vet\n' go
  printf '%s\n%s\n' "$GO_OUT" "$GO_OUT2" | tail -12 | sed 's/^/        /'
  FAIL=1
fi

# 列字段核对需要线上读权限：没给凭据就跳过，不算失败
if [ -n "${SS_TOKEN:-}" ]; then
  gate column_field python3 scripts/ci/column_field_check.py
else
  printf '  SKIP %-18s 需要 SS_BASE + SS_TOKEN\n' column_field
fi

# MCP 输出契约：读类工具「返回的东西和库里一致」——需要真实 key，没有就跳过
if [ -n "${SS_MCP_KEY:-}" ]; then
  # 声明 vs 实际注册：注册期 panic 会让工具静默消失（2026-11-30 create_export_task 就是这么没的）
  gate mcp_registry python3 scripts/ci/mcp_tool_registry.py
  gate mcp_output python3 scripts/ci/mcp_output_contract.py
  # 只读工具面全量冒烟：44 个读类工具逐个真调一次（喂真实 id），比契约脚本更能捞出死工具
  gate mcp_smoke python3 scripts/ci/mcp_tool_smoke.py
  # 返回体积预算：pageSize=200 时 list_assets/list_tasks 曾经 200-690 KB，Agent 一次就吃满上下文
  gate mcp_budget python3 scripts/ci/mcp_response_budget.py
  # 分页口径：pageSize/pageSizeCapped/越界页三条必须一致，否则调用方无从判断是否被收敛
  gate mcp_paging python3 scripts/ci/mcp_paging_contract.py
  # 行跨度不变量：前端的 el-table 合并单元格直接用 ipRowSpan/portRowSpan，和实际行数一脱节表格就错位
  gate mcp_rowspan python3 scripts/ci/mcp_rowspan_invariant.py
else
  printf '  SKIP %-18s 需要 SS_BASE + SS_MCP_KEY\n' mcp_output
fi

# 资产过滤器矩阵：每个索引的每个 filter 键必须真的能筛出东西（需要 token，没有就跳过）
if [ -n "${SS_TOKEN:-}" ]; then
  gate filter_matrix python3 scripts/ci/filter_matrix.py
else
  printf '  SKIP %-18s 需要 SS_BASE + SS_TOKEN\n' filter_matrix
fi

# 接口覆盖预算：未覆盖写操作不得超过基线（新增写路由必须带用例，不能悄悄加）
gate closure_budget python3 scripts/ci/rest_closure.py --budget 0
# 界面 ↔ 接口：写路由必须有前端入口或已登记原因（反方向的「死接口」）
gate ui_closure   python3 scripts/ci/ui_api_closure.py
# 列表错误态覆盖率：加载失败必须能显示成「加载失败」而不是空表格（缺口只许降不许升）
gate ui_error_state python3 scripts/ci/ui_list_error_state.py
# 界面清单基线：页面里量出来的违规（空表还画分页、同一个筛选显示两遍、页面溢出…）必须是 0
# 基线由 scripts/ui-audit.browser.js 在真实页面里跑出来，这条只做断言（不需要浏览器）
gate ui_audit     python3 scripts/check-ui-audit.py docs/ui-audit-baseline.json
# 列表投影 vs 前端读的字段：后端写了新字段、投影没带上，界面就会永远显示空
# （failCode/bindProject/reconcileNote 三次同型，2026-11-30 固化）
gate task_projection python3 scripts/ci/task_projection_fields.py
# 列表筛选器三方对齐：ListOptions 的每个字段，REST 与 MCP 都必须真的接上
# （Status/Node/Sort 三个字段后端早就有，只有 MCP 没接，队列排障只能拉全量自己在客户端数）
gate task_filter    python3 scripts/ci/task_filter_parity.py
# 漏洞溯源字段：谁确认的 / 自动还是人工 / 从哪儿放回来的 —— 写库不算，模型声明了才看得见
gate vuln_fields   python3 scripts/ci/vuln_field_exposure.py
gate export_spec   python3 scripts/ci/export_spec_fields.py
gate style_syntax  python3 scripts/ci/style_syntax.py
# 模板层：`::span` 这种双冒号属性 Vue 当普通属性收下，绑定的 prop 永远不生效；
# views 下的 ElPagination 没空态门时 0 条数据也画「共 0 条」（2026-12-02 全站 14 处 + 3 处）
gate vue_template  python3 scripts/ci/vue_template_guard.py
# 文档里的工具数必须等于代码：文档说谎会让 Agent 漏掉一半能力（110 vs 49 的实测）
gate docs_count    python3 scripts/ci/docs_tool_count.py
# 产出报告字段契约：UI / MCP / 运维脚本都在读它，字段被删或改名必须失败
gate quality_contract python3 scripts/ci/quality_contract.py
# 模板核心模块与配置自检的关键模块必须同一口径（口径分叉会让 production 模板无法保存）
gate module_policy python3 scripts/ci/module_policy_sync.py
# Go 单测：以前只跑 build + vet，TestXxx 从未进门禁（口径断言红了也没人知道）
gate go_tests     bash scripts/ci/go_tests.sh
# 权限边界：受限 key 只能看到/调用它 scope 内的工具（需 SS_MCP_KEY_LIMITED，未设置则 SKIP）
gate mcp_scope_enforce python3 scripts/ci/mcp_scope_enforcement.py
# 死代码：包级函数零引用必须删掉或登记原因（「写好了没人调」是这轮挖出三处断链的共同形态）
gate dead_code    python3 scripts/ci/dead_code.py
# 死样式：表格 formatter 的 vnode 不带 scope 标记，写进 <style scoped> 的单元格类名永远匹配不到
# （2026-11-29 实测：任务表产出列的红点没有尺寸、进度副标题字号和失败色全失效，肉眼可见但工具不报）
gate cell_css     python3 scripts/ci/scoped_cell_css.py
# 失败原因 code：后端写入 / 回填解析 / 前端映射 / 三语词条必须一致（漏一个就在英韩界面冒出中文）
gate failcode     python3 scripts/ci/failcode_drift.py
# 后端文案 key：必须有词条或命中「后缀/前缀兜底」，否则界面上会露出 api.xxx 裸 key
gate backend_i18n node scripts/ci/backend_i18n.js

# MCP 工具面：声明的必填参数必须真的被 handler 读取；写工具必须在某处被点名验过
gate mcp_param python3 scripts/ci/mcp_param_audit.py

# 写接口幽灵 id：按 id 改/删的接口给不存在的 id 必须 4xx（需要 token）
if [ -n "${SS_TOKEN:-}" ]; then
  gate write_ghost python3 scripts/ci/write_ghost_probe.py
else
  printf '  SKIP %-18s 需要 SS_BASE + SS_TOKEN\n' write_ghost
fi

printf '  SKIP %-18s 需要真实 Mongo/Redis：bash scripts/ci/integration.sh\n' integration

if [ "$FAIL" = "0" ]; then echo 'VERIFY_ALL=PASS'; else echo 'VERIFY_ALL=FAIL'; fi
exit $FAIL