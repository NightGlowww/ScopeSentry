# UI/UX Review Log

> 目标：对前端做长期、可追踪的精细化 review 与修复。每轮记录「查了什么、修了什么、还欠什么」。
> 版本基线：v2.0.12

## 审查方法

1. **确定性采集**：在真实登录态浏览器里按路由逐页跑脚本，采集可量化的 UI 指标，避免"看着像没问题"。
   - 页面横向溢出：`documentElement.scrollWidth - innerWidth`
   - 按钮越界：`getBoundingClientRect().left < 0 || right > innerWidth`
   - 工具条按钮间距：同一 `.el-row` 内相邻按钮的水平间隔 < 2px 计数
   - 输入框被压扁：可见 `input` 宽度 < 50px
   - 表格横向溢出：`.el-table__body-wrapper` 的 `scrollWidth - clientWidth`
   - 文字不可见：`color === backgroundColor`
   - 仅统计可见元素（`offsetParent`/rect 过滤），避免被隐藏 tab 面板污染
2. **静态扫描**：对 `frontend/src` 扫已知反模式（字符串列宽、`fixed: 'right'`、`:has()` 用法、内联 margin、硬编码色值、固定高度）。
3. 修复后重跑同一脚本做回归。

## 已修（本轮）

| 版本 | 问题 | 根因 | 修法 |
| --- | --- | --- | --- |
| v2.0.10 | 多处表格列被压扁/挤没 | 列定义写成 `width: '55'`、`minWidth: '200'` 字符串，Element Plus 要 number，字符串被当 CSS 值忽略 → 列退化为 auto/0 | 27 个页面统一转数字 |
| v2.0.11 | 敏感信息规则页「新建」按钮左半被卡片切掉 | 工具条用「一个 col 包一个按钮」+ `:gutter`，ElRow 给行负 margin，col padding 又被归零 → 整行左移 | 行负 margin 归零；注意 **`:has()` 不能嵌套 `:has()`**，嵌套写法整条选择器被丢弃 |
| v2.0.12 | 表格列总宽超出容器时，固定列盖住中间列且看不到滚动条 | 固定列浮动在滚动层之上，容器无可见滚动条提示 | 共享 Table 组件统一 `scrollbar-always-on` |
| v2.0.1–v2.0.9 | 标签栏视觉、插件列表列宽/固定列覆盖、导入按钮白底白字、节点插件弹窗列宽、工具条间距被 `:last-child` 清空 | 见对应 PR | — |


| v2.0.13 | 搜索行在窄屏挤压、label 靠 `top:8px;left:30%` 硬凑 | `ElRow + span 1/5/5` 固定比例 | 统一 flex + wrap，输入 260px，label 归位（12 页共用规则） |
| v2.0.14 | 弹窗/抽屉 30%~80% 在 1280 / 2K 屏上过窄或过宽 | 模板写死百分比 | `max-width:94vw` + `min-width:min(420px,94vw)`（抽屉）/ `min(360px,94vw)`（弹窗） |

## 路由覆盖

已逐页跑过：dashboard、asset-information(14)、task-management(3)、plugin/node/project/poc/fingerprint/sensitive、dictionary-management(4)、configuration(5)、about、project-detail。

当前结果：页面横向溢出 0、按钮越界 0、可见输入框挤压 0。


## 后续轮次（v2.0.13 → v2.0.20）

| 版本 | 内容 |
| --- | --- |
| v2.0.13 | 搜索行统一 flex + wrap（12 页），去掉 label 的 `top:8px;left:30%` 对齐 hack |
| v2.0.14 | 弹窗/抽屉尺寸 `max-width:94vw` + 最小宽夹取；新增 DEPLOY_NOTES |
| v2.0.15 | 搜索按钮 `height:100%` 塌成 16px → 36px；20 处输入 38→36px；unknown 服务提示 |
| v2.0.16 | 资产空状态码/unknown 服务解释 tooltip |
| v2.0.17 | 暗色模式硬编码白底/浅边框改 token（DetailTemplate / Csearch / AssetInfo2） |
| v2.0.18 | 标签页 `flex:0 0 auto`（不再被压到 55px 截字）；暗色表格/body 兜底 |
| v2.0.19 | 17 处 `window.confirm` → Element Plus `confirmDialog`（13 文件）；IP 红图标改中性色 |
| v2.0.20 | 首页仪表盘 126px → 56px；标签栏工具按钮 aria-label + Enter 键 |

## 待办（更新）

1. 表格密度与空态继续统一（行高、操作列按钮尺寸、空态插画）。
2. 剩余无 aria-label 的图标按钮（Icon 组件的 `cursor-pointer` 用法、表格内 icon-only 按钮）。
3. 首页「系统版本信息」表 0 行，需确认版本接口返回。
4. 扫描节点侧：PortFingerprint 不走代理导致 service=unknown，AssetMapping 跳过——需要节点逻辑支持未知服务端口也做 HTTP 探测。

## 历史待办（按优先级）

1. **`fixed: 'right'` 复核**：8 处（Task / Node / IcpTask / ScanPolicy / ScopeTable / ServerPlugin / AssetInfo2 / ApiKey）。需逐个确认列宽总和与常见视口宽度，避免再次出现覆盖。
2. **搜索行响应式**：`.locale-search-row`（19 处）+ 各页 `ElRow :gutter` 固定 span 组合，窄屏（<1100px）会挤压输入框，计划统一改成 flex + wrap。
3. **暗色模式对比度**：抽查文字/边框/标签在 dark 下的对比，尤其是 `--app-surface-2` 与表格斑马纹。
4. **对话框宽度**：多处 `width="50%"`/`30%` 在 1280 以下过窄或过宽，改成 `min(px, 92vw)` 策略。
5. **表格密度与空态**：统一行高、操作列按钮尺寸、空数据文案与插画。
6. **可访问性**：给纯图标按钮补 `aria-label`；表格操作按钮补 `title`。
## 回归基线（v2.0.23，27 条路由全量）

每轮发布前跑同一套可见元素检查，当前结果：

| 指标 | 结果 |
| --- | --- |
| 页面横向溢出 `scrollWidth - innerWidth` | 27/27 为 0 |
| 按钮越出视口（排除表格/滚动容器内） | 0 |
| 工具条相邻按钮间距 < 2px | 0 |
| 面包屑空条目 | 0 |
| 表格内零宽列 | 0（列宽全部数值化） |
| 暗色模式大面积浅色面板（>4000px²） | 0（抽查 7 页） |

覆盖路由：dashboard、asset-information 14 个子页、task-management 3 个、plugin、node、project(+detail)、poc、fingerprint、sensitive、dictionary 4 个、configuration 5 个、about。

## 交互规范（评审清单）

新增功能或修 UI 时逐条对照：

1. **确认框**：必须同时有「取消 + 确定」和一句正文（说明后果），不允许只有标题或只有「确定」。
2. **破坏性操作**（删除/清空/覆盖）：按钮用 `danger`，且未满足前置条件（未勾选、未填必填项）时禁用。
3. **空结果**：不显示分页器；空态用 `ElEmpty`，必要时说明「为什么会空、去哪看」。
4. **长文本单元格**：链接负责 `text-overflow: ellipsis`，行内图标 `flex: 0 0 auto`，不允许把图标裁掉。
5. **列表操作列**：宽度按按钮实际需要设定；不需要横向滚动时不要 `fixed: 'right'`。
6. **i18n**：新增文案必须进语言包（zh-CN / en / ko-KR），禁止在组件里写死中英文；新增 key 后要确认三个语言包都有。
7. **加载态**：首屏无数据时用骨架屏；有数据刷新时用 `v-loading`，不要闪骨架。
8. **可访问性**：纯图标按钮必须有 `aria-label`；键盘可聚焦（`role=button` + `tabindex=0` + Enter）。
9. **数字展示**：字节、百分比等按人类可读格式化（B/KB/MB、保留 1~2 位小数），原始值放 `title`。

## 清单审计结果（v2.0.67 实测）

| 检查项 | 范围 | 结果 |
| --- | --- | --- |
| 空结果隐藏分页 | 插件 / 敏感信息 / 指纹 / POC | 全部 `pagination = 0`，空态存在 |
| 空态统一 | 共享 Table 覆盖的 33 个列表页 | `ElEmpty` + `common.noData` |
| 首屏骨架屏 | 共享 Table | 无数据 + loading 时渲染 6 行骨架 |
| 破坏性操作前置禁用 | 敏感信息/节点/指纹/字典/POC/插件/任务 | 未勾选时按钮 disabled |
| 确认框取消+正文 | 17 处 ElMessageBox | 全部有取消与正文 |
| 图标可访问名称 | 资产侧 9 个复制图标 | `aria-label` + `role=button` + Enter 可触发 |
| 长文本单元格 | URL / 敏感信息 URL | 链接省略号，复制图标不裁切 |
| 数字人性化 | URL / 目录扫描长度列 | B/KB/MB/GB，原始值在 title |
## 审计脚本

`scripts/ui-audit.browser.js` 提供 `uiAudit(routes)`，在已登录页面里通过 Agent Bridge `eval` 执行，返回每页的 pageOverflow / tables / rows / pagination / emptyState / paginationWithoutRows / destructiveEnabledWithoutSelection / unnamedIconControls / skeletonVisible。除 skeletonVisible（加载瞬间可为 1）外都应为 0。基线见 `docs/ui-audit-baseline.json`。
## 发版前置

出包前先跑一次审计（`scripts/ui-audit.routes.js` 是路由清单）：

1. 打开已登录页面，执行 `scripts/ui-audit.browser.js` 的 `uiAudit(routes)`；
2. 确认 `notFound=false`，且除 `skeletonVisible` 外所有指标为 0；
3. 结果更新到 `docs/ui-audit-baseline.json`。
## 列表加载失败态：从「空表格」到「加载失败，请点击重试」（2026-11-30，v2.0.410）

问题不在样式，在口径：`useTable` 以前把 `fetchDataApi` 的异常吞进 `console.log`，界面拿到的是一张空表格。
于是接口 500、网关超时、token 过期，在用户眼里全是「暂无数据」——他以为筛空了，实际是请求挂了。

**改法**（三层，缺一层就还是假绿）：

1. `useTable` 暴露 `fetchError`：`getList` 开始置 `null`，`catch` 里置错误对象并保留 `console.error`，同时给出 `retry()`；
2. `useEmptyHint` 增加可选 `isLoadFailed`，计算时**先判失败**再判筛选，失败时返回 `common.loadFailed`；
3. 所有 `Table` 绑 `:empty-text="listEmptyText"`。已有富提示（`emptyHint` / `smartEmpty`）的视图不覆盖它，而是在计算属性首行插失败分支——
   「筛选过窄」那层解释必须留着，否则用户会收到更差的第二版提示。

**三个坑，都在这一次里踩到了**：

- 静态写死的 `:empty-text="t('common.noData')"` 看着像已接线，实际照样把 500 显示成空——这类一律改指 `listEmptyText`；
- 已有 `:empty-text` 的视图再加一行就是同一个 prop 两个绑定，`vue-tsc` 报 `TS1117`（模板编译成属性对象，重名即重复 key）。必须替换不能追加；
- `useI18n(namespace)` 会给 key 加前缀，`t('common.noData')` in `github` 命名空间会去查 `github.common.noData`——命名空间化的视图要另取一个无 namespace 的 `t`。

**门禁收紧**：`scripts/ci/ui_list_error_state.py` 的判据从「出现 empty-text」改成「必须读 `fetchError`」，`BASELINE_MISSING` 固定 `0`，
覆盖 `53/53` 个 useTable 视图。新建列表页不接失败态直接失败，不会再靠人工回忆补。

**prod 实测（不是看代码猜的）**：在已登录页面把 `XMLHttpRequest.prototype.open` 里 `/api/github/task/list` 改写成不存在的路径，
进入 GitHub 监控页 → 表格空态显示 `Failed to load, please retry`；`location.reload()` 后补丁随页面销毁，同一页恢复渲染真实行。
一失败一成功两次观察，才算证明这条链路是活的。
## 全站审计复跑：32 条路由 0 项违规（2026-11-30，v2.0.410）

错误态这轮动过 53 个视图，必须证明没把布局和交互带坏。用 `scripts/ui-audit.browser.js` 在 prod 已登录页里跑完 32 条路由：

| 指标 | 结果 |
| --- | --- |
| `notFound` | 32 条全为 false |
| `pageOverflow` | 全 0 |
| `paginationWithoutRows` | 全 0 |
| `destructiveEnabledWithoutSelection` | 全 0 |
| `unnamedIconControls` | 全 0 |

基线已刷新到 `docs/ui-audit-baseline.json`（version 2.0.410）。空态页逐个复查文案，两类都对：

- 有富提示的页（`scan policy` / `ICP task`）显示「还没有 X：点右上角新建…」，不是干巴巴的「暂无数据」；
- 无富提示的页落到 `common.noData`；拉取失败时两者都优先显示「加载失败，请点击重试」。

两个**看起来像问题、实际不是**的读数，顺手记下来免得下次重查：

- `#/project-management/index` 与 `#/configuration/syslog` 审计里 `rows=0`，但页面根本不是表格：前者是项目卡片网格（Total 2），后者是 `.log-list` 自定义列表。
  审计脚本按 `.el-table` 数行，这两页 N/A——**别照 rows=0 去修一个不存在的空表**。
## 新页面：漏洞隔离区（2026-11-30）

隔离区此前只有写入方——界面上只有一个总数，看不到是哪几条、也不能处置。这次补成可用页面：

- 过滤：关键字（URL / 模板 / 命中特征）、隔离原因（四个已知值做成下拉，值必须与后端字面量一致否则筛不到）、等级、状态；
- 默认 `status=1 待复核`：隔离区历史记录大多是已处理过的 3，混在一起看不出还剩多少活；
- 行内三个动作走同一个出口（confirm / reject / reopen），每个都二次确认；
- 回执按**真实改到的条数**报：改到 0 且 `missing` 非空 → 「该记录已不在隔离区」；否则 → 「已经是该状态」。
  这两句必须分开——上一版把两种情况都写成「已经是该状态」，掩盖了 id 传空的 bug；
- 空态接 `fetchError`，与全站 53 个列表页一套口径；三语词条齐备。
## 「后端写了、投影漏了、界面永远空」——第四次之后固化门禁（2026-11-30）

任务列表接口用显式 `projection` 控制返回体积。新增字段只写进库与 model、忘了加进 projection 时：
接口不报错、前端不报错，**只是那个值永远是空**。同一天踩了四次：`failCode`/`failParams`、`bindProject`、`reconcileNote`。

`reconcileNote` 这次的具体形状：库里明明有「reconciled: 逐目标进度已达 100%…」这句话，
`models.Task` 也加了字段，但列表返回里没有它 —— 界面上那条任务只显示「Finish」，说不出它是被巡检收的尾。
排查路径值得记：先怀疑部署（`commit` 对得上）、再怀疑浏览器缓存（`?cb=` 重载对得上）、
最后才在 `services/task/task/task.go` 找到 19 个键的 projection 白名单。

**新门禁 `scripts/ci/task_projection_fields.py`**（接入 `verify_all`，`gate task_projection`）：

1. 解析 projection 的键集合；
2. 解析 `models/task.go` 里真实映射到库列的字段（跳过 `bson:"-"` 的运行期字段，如 queued/cmdFail/currentSince）；
3. 解析前端 `row.<field>` 的读法；
4. 只报「模型有 + 前端读 + 投影没带」的交集，并允许 `DETAIL_ONLY` 登记「只在详情用」。

当前读数：`投影 19 个键 / 模型 69 个字段 / 前端读 28 个字段：无遗漏`。
门禁有效性也验证过：把 `"reconcileNote": 1` 那一行临时删掉 → `FAIL` 并点名该字段；恢复后 `PASS`。
**没验证过会失败的门禁，不敢算门禁。**

线上复核：列表接口对 `map-auto-1795964415-2` 返回 `reconcileNote`；页面上该行显示
`Closed by watchdog (hover for reason)`，悬停 title 就是原文。
## 隔离区批量处置 + 一次「key 名撞车」的 i18n 事故（2026-11-30）

隔离区 85 条候选，逐条点太慢。表格加选择列，选中后出现批量工具栏：批量放回看板 / 批量忽略 / 批量待复核，
每个都二次确认，回执报「已处置 N 条」（按真实改到的条数，不是请求条数）。复用同一 triage 接口，单次上限 100，与 MCP 一致。

线上实测：勾选 2 条 → 工具栏显示 `2 selected` → 点「Ignore selected」→ 确认框「Mark 2 selected record(s) as ignored?」
→ 行数 9→7、total 7、提示 `2 record(s) updated`、选中态清空；后台 `reopen` 复位后回到 9/0，数据回到改前状态。

**顺手记一个自己造的坑**：三语词条插入时我用「`batchDone` 这个名字是否已存在」做幂等判断，
而 `batchDone` 在别的命名空间里本来就有 —— 判断为「已存在」，于是 8 个 key 一条都没插进去。
`i18n_keys` 门禁当场抓到（`MISS vulQuarantine.batchDone <- views/AssetInsight/Quarantine.vue`），
连带 `unit_tests` 里的键位一致性用例也红了。

正确做法：**按块定位**（找到 `vulQuarantine: {` 到它的 `},` 之间），再判断块内有没有目标 key；
而不是在全文件里按 key 名查重——键名在不同命名空间重复是正常的。
## 第 13 轮全站审计（33 条路由）+ 三处列宽缺陷（2026-11-30）

加完「确认来路」列之后跑了一次 33 条路由的审计（新增了漏洞隔离区与系统状态页），所有指标为 0：

| 指标 | 结果 |
| --- | --- |
| notFound / pageOverflow / paginationWithoutRows | 全 0 |
| destructiveEnabledWithoutSelection / unnamedIconControls | 全 0 |

但**指标全绿不等于页面好看**。截图复核漏洞 tab 时看到三处列宽问题，都是审计脚本测不到的：

1. **状态列被截断**：minWidth 100，下拉里「已确认 / 已忽略」显示成「Co…」「Ign…」。这是全表最常点的一列；
2. **操作列挤成两行**：详情 / POC / LLM 三个按钮没有定宽，右侧还被横向滚动吃掉一截；
3. **新加的「确认来路」列偏宽**（120），把标签改短（`Automatic→Auto`、`自动确认→自动`），全称放 tooltip。

修正后实测：`selWidth=104`、单元格文本 `Confirmed` 完整显示、操作单元格高度 49px（单行）。
状态列 100→130 且 `select { width: 100% }`，操作列定宽 230，确认来路 120→110。

教训：**布局审计只能保证「没有溢出 / 没有空分页」，保证不了「文字没被切」**。
像「下拉被截成两个字母」这种事，只有截图或测元素宽度才能发现——后面每次加列都该顺手量一下最窄那格。
## 审计新增「控件文字被切」指标（2026-11-30）

上一轮靠截图才发现状态列被裁成「Co…」。这件事应该由脚本发现，所以给 `ui-audit.browser.js` 加了 `clippedControls`。

**量什么**：控件里**承载文字的叶子**（`.el-select__placeholder` / `.el-select__selected-item` / `.el-button > span` / `.el-input__inner` / `.el-tag__content`），
比较 `scrollWidth - clientWidth > 2`。

两次自测都证明这个指标不能想当然：

1. 只量控件外壳（`.el-select`）→ 把下拉压到 48px 也不报，因为 Element Plus 的文本在子元素里，外壳永远 `sw == cw`；
2. 「有 tooltip 就豁免」→ 把真缺陷一起放过了：Element Plus 给 select 的 wrapper 也挂了 `el-tooltip__trigger`。
   最终只豁免标签（技术名标签 `max-width: 96px` + 悬停看全称，是设计），下拉/按钮/输入框一律算缺陷。

**验证过它会红**：人为把漏洞表状态列的下拉压到 48px → 报 `over=62`；恢复后 0 处。

顺带量出真实缺口：状态列 130px 时 `.el-select__placeholder` **sw=68 / cw=62**，还差 6px —— 肉眼几乎看不出，但确实裁了最后一点。加到 150 后全站 33 条路由 `clippedControls: 0`。
## 一次「以为是 bug、其实是自己的检测方法错了」的排查（2026-11-30）

做漏洞详情的端到端验收时：点行内「Detail」，我查 `.el-drawer`（用 offsetParent 非空判可见）→ 什么都没找到，
差点记成「详情打不开」。再查 DOM 才发现**弹窗一直开着**：`.el-dialog` 里 8,254 字符，URL / 风险等级 / 模板 / 命中都在；
接口层也正常：`POST /api/assets/vulnerability/detail` 返回 req 237 字节 + res 7,802 字节。

根因是判断方法错了：**Element Plus 的弹窗/抽屉挂在 position: fixed 的 overlay 里，offsetParent 恒为 null**。
用它判可见，会把所有打开着的弹层当成不存在。

顺手修了 `ui-audit.browser.js` 的 `vis()`：优先用 `el.checkVisibility(...)`，回退到 `getBoundingClientRect()` 尺寸判断。
修完重跑三条路由，指标仍全 0——说明之前不是「没测到弹层所以是 0」，而是本来就没问题。

教训：**验收脚本的「看不到」不等于产品的「没有」**。遇到「点了没反应」，先确认探测手段对这类 DOM 是否成立，再判断是不是 bug。

## 第 211 轮：导出弹窗的两个「点了也没用」

IP 资产页（`IPAsset`）与页面监控（`PageMonitoring`）的导出弹窗，字段区一直是空白：
这两个 index 不在 `models.Field` 里，`POST /api/export/fields` 返回 500，
而 `getField()` 没有 try/catch —— `res.data` 抛 TypeError，`fields` 留空、`checkedField` 留空，
用户点 Create 才被后端 `400 fields cannot be empty` 拒。**界面上没有任何一句话说清为什么。**

补的是两头：后端把这两个集合补进字段表（上一轮），前端把失败路径兜住 ——
`catch` 后给错误文案、Create 直接禁用、一个字段都没勾时提示「至少勾选一个」。

线上验收（真浏览器，prod `c5906912`）：

```
IP 页        导出弹窗字段：ip / ports / project / taskName / rootDomain / time（6 个）+ All
页面监控页   导出弹窗字段：url / hash / created_at / updated_at（4 个）+ All
取消勾选 All → Create 按钮 disabled=true，提示 "Select at least one field to export"
```

顺带记一条工程教训：给这个弹窗加注释时写了 `// ...`，而 `<style scoped>` 没有 `lang`，
按纯 CSS 解析 —— `ts:check` 绿、vitest 绿、`verify_all` 全绿，**到 `pnpm build:pro` 才炸**。
typecheck 只做类型检查、不编译模板与样式，所以这一整类错误都能穿过所有本地门禁。
新增 `style_syntax` 门禁补这个洞（184 个 .vue，纯 CSS 块里的 `//` 行直接 FAIL）。

## 第 214 轮：13 个资产页导出弹窗全量点一遍

上一轮只修了 IP 与页面监控两个页面的导出弹窗，剩下的没有逐个验过 —— 这轮在真浏览器里全点一遍，
每个页签点 Export、读弹窗里的字段勾选项数量、再关掉：

```
Asset 35    IP 6        Root Domain 6   Subdomain 9      Subdomain Takeover 8
APP 12      Mini Prog 8 URL 13          Crawler 9        Sensitive Info 12
DirScan 8   Vulnerability 17            Page Monitoring 4
```

13 个全部与 `models.Field` 的条目数一一对上，Create 都可点（字段默认全选）。
顺手验了弹窗里的 Batch export：选 `url` 点 Preview，回执写着「304,972 rows matched, previewing the first 20」，
预览表 20 行、列名与接口的 `availableFields` 一致。

顺带确认第 210 轮加的漏洞来路列真的在界面上：Vulnerability 页表头
`Index / URL / Vulnerability / Risk Level / Matched / State / **Confirmed by** / TAG / time / LLM verdict / Action`，
4 行数据（与 `vulnerability` 集合 total=4 一致）。

结论：这一面没有新缺陷 —— 上一轮的修复把整个资产面都盖住了，而不是只补了两个页面。

## 第 215 轮：33 条路由全量布局审计（zh-CN）

`scripts/ui-audit.browser.js` 的指标在中文界面下才有意义（「删除」这类按钮按中文匹配），
所以先把 `localStorage.lang` 切成 `zh-CN`、整页重载，再逐条路由量。33 条全量结果：

```
pageOverflow / unnamedIconControls / clippedControls
destructiveEnabledWithoutSelection / paginationWithoutRows  →  全部 0（33/33）
```

唯一一次非零是我自己的量法错：把 wait 压到 700ms 时 `stat-finger` 还停在骨架屏（tables=0、skeleton=1），
放宽到 1800ms 就是正常的 20 行。基线文件里记了这句，避免下次有人把它当缺陷。

另一处自我纠正：我在临时脚本里把 `notFound` 判成 `/页面不存在|Page not found|404/`，
结果 4 条路由误报成「页面不存在」—— 表里本来就有 404 状态码。原脚本只用 `/页面不存在/`，是对的。
**判定器比被测对象更容易出错**，这类临时脚本必须和原脚本保持同一口径。

基线已按本轮结果刷新（`docs/ui-audit-baseline.json`，33 条路由，zh-CN，wait=700ms）。

## 第 217 轮：结果集界面入口的验收

新页面 `#/asset-information/result-set` 与列表菜单里的「保存为结果集」在真浏览器里验过：

```
页面渲染：标题 / 说明 / 表头（创建时间 来源维度 目标数 备注 操作）/ 空态「暂无数据」
读路径：REST 造一条记录 → 刷新页面 → 1 行，时间列 2026-11-30 04:58:50（不是 RFC3339 原文）
详情抽屉：类型 subdomain / 目标数 2 / 备注 / 「复制全部目标」/ 两条 items 全在
入口存在：「操作」菜单里有「保存为结果集」
未选中点它：提示「请先勾选要保存的资产」—— 说明入口、handler、守卫都通
```

一处自我纠正：时间列原来直接显示后端返回的 `2026-11-30T04:58:50.493+08:00`，又长又难读，
已改成与任务列表/导出记录一致的 `YYYY-MM-DD HH:mm:ss`。这种问题布局审计（溢出/裁剪）看不到，
只有真打开页面读内容才发现。

验收方法的教训（记下来免得下次再撞）：Element Plus 表格的行勾选框对合成 click（`el.click()`）**不响应**，
必须用可信输入（CDP 真实点击）才切换选中态。我用 untrusted click 试了两次都是「没选中」，
差点判成「保存按钮坏了」——**测不了 ≠ 坏了**，先确认探测手段对这类组件是否成立。

仍未在浏览器里跑通的一段：勾选行 → 点保存 → 看到成功提示的完整闭环（受上面那条限制）。
服务端那条已由 REST 6/6 覆盖（create/list/detail/delete/404/缺 confirm 400），入口侧由「未选中提示」覆盖。

## 第 219 轮：建任务弹窗的「从结果集」——验到哪一步，说清楚

建任务弹窗的目标来源多了「从结果集」：选中后出现下拉（显示「条数 · 维度 · 时间」），提交带 `resultSetId`。
校验规则改成「用结果集时必须选结果集，否则 target 必填」；只有一次性任务提供这个选项
（计划任务走 `/api/task/scheduled/add`，那个 handler 还没接 `resultSetId`，与其静默丢掉 id，不如不出现）。

**已验证**：

```
Web → 任务页 → 新建任务 → 弹窗正常打开（目标来源默认「普通」）
已发布的 AddTask chunk 里：fromResultSet / resultSetPlaceholder / resultSetHint / msgResultSet 四个词条都在，
option 的 value 字面量 "resultSet" 也在（说明选项与文案都进包了）
服务端：POST /api/task/add {resultSetId} → taskNum=2，get_task.target 就是两条 items（上一轮实测）
```

**没验到**：在浏览器里展开那个下拉、选中一个结果集、提交并看到新任务 —— 目标来源用的是 `ElSelectV2`
（虚拟列表），我用坐标/选择器点击都没能让它的下拉渲染出来，AX 也拿不到选项节点。
这条我按「未验」记，不按「通过」记：证据只到「代码进包 + 服务端行为正确」，没到「人点得通」。

## 第 220 轮：把上一轮「没验到」那段点通了（并修了两个真问题）

上一轮我说 ElSelectV2 的下拉在 DOM 里点不开、`ax_find` 也拿不到选项。这轮换了条路，通了：

```
可信点击聚焦 → press_key ArrowDown ×N → Enter      ← 真实用户路径，不受虚拟列表渲染时机影响
目标来源切到「从结果集」后，表单出现：结果集 / 选择一个结果集 / 「用结果集里的目标建任务（与直接填目标二选一）」
结果集下拉里读到：2 条 · ui-check · 2026-11-30 05:23:45；ArrowDown+Enter 后 select 值就是它
```

**顺带修了两个真问题**（都是这条路走下来才暴露的）：

1. 结果集下拉只在「切换目标来源」时拉一次列表并缓存 —— 库里当时没有结果集就会一直空着，
   之后保存了新的也得关掉弹窗重开。改成打开下拉时 `force` 重拉（loading 时仍跳过，防连点）。
2. 计划任务的 `RunScheduledTaskNow` 提前挡了「Target 为空」；而结果集当目标的计划任务 Target
   本来就是空的（每轮才解析），于是「立即运行」对合法配置永远报「计划任务没有目标」。
   改成 `Target 空 && ResultSetID 也空`才拦。

另一条验收笔记（第 221 轮更正）：上一轮写「按 `el-select-dropdown__item` 查永远是 0 条」是**错的** ——
`ElSelectV2` 的选项同样是 `.el-select-dropdown__item`，查到 0 条的真实原因是当时 popper 还没展开
（`.el-select__popper` 的 `display:none`）。正确判据是「先确认 popper 可见（`display` 非 none 且高度 > 0），
再在 popper 内部按 class 找选项」。

## 第 221 轮：从结果集建任务，全链路真点通（含反向入口）

上一轮停在「选了结果集，但节点/模板两个下拉展开不了」。这轮把三个卡点逐个定位掉，并把闭环走完。

**卡点一：节点下拉其实打开了，点错了地方。** `ElSelectV2` 的下拉 popper 上沿在 `y=667`，
选项矩形在 `y=728..762`（中心 745）；我一直在点 667，命中的是 popper 的上边框。
改按选项矩形中心点 → `node-jp-01` 标签立刻出现。

**卡点二：模板下拉的 popper 卡在入场动画。** 它有内容、`display:block`、`aria-hidden=false`，
但 `opacity:0` 且 `transform: matrix(1,0,0,0,0,0)`（scaleY 0）—— 停在 `el-zoom-in-top-enter-from`。
这是**后台标签页**里 Vue `Transition` 依赖的 `requestAnimationFrame` 被节流，动画不推进；
前景浏览器里不会出现这种状态。绕法：不碰 popper，聚焦后 `ArrowDown` + `Enter`，
选中结果与视觉状态无关（键盘路径两轮都稳）。

**卡点三：模板字段"点不到"。** 弹窗 body 是 `.el-scrollbar__wrap`（`scrollHeight=856` / `clientHeight=600`），
模板在折叠线以下，`elementFromPoint` 在那个坐标返回的是遮罩层。先 `scrollTop = scrollHeight` 再量坐标。

**闭环证据**（prod `7da83de7`，全部真实点击/按键）：

```
任务页 → 新建任务 → 目标来源「从结果集」→ 选 2 条 · e2e → 节点 node-jp-01 → 模板 deep-dirscan → 保存
→ toast「任务创建成功」
→ 任务 taskNum=2，target = ci-e2e-1.invalid / ci-e2e-2.invalid，resultSetId 持久化，template 落的是模板 id
```

**新增反向入口**：原来只有「资产列表 → 保存为结果集」，存完就没有回去的路。
结果集页每行加「建任务」，打开建任务弹窗时预置 `targetSource=resultSet` + 该条 id。
`AddTask` 加两个可选 props（`presetTargetSource` / `presetResultSetId`）；
预置赋值必须写在 `targetSource` 的 watch **之后** —— 那个 watch（flush: pre）会把非 resultSet 来源的
`resultSetId` 清空，先写会被它抹掉。下拉 label 由列表拼出来，所以预置时强制 `loadResultSets(true)`，
否则框里只有一个裸 id。

**反向入口验收**（prod `befde1b19`，真实点击）：

```
结果集页 → 行内「建任务」→ 弹窗「新建任务」：目标来源=从结果集，结果集=3 条 · ui-check · 2026-11-30 05:37:47
→ 填名 → 模板 deep-dirscan → 保存 → toast「任务创建成功」
→ 任务 taskNum=3，target = rs-ui-1/2/3.invalid，resultSetId 与预置一致
```

两次验收建的测试任务与结果集都已删掉（`deleted:1` ×2），prod 队列没留垃圾任务。

