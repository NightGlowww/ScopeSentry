/**
 * UI 清单审计（页面内执行）
 *
 * 用法（Agent Bridge）：
 *   1) 读取本文件内容，拼成 `uiAudit(['#/plugin-management/index', ...])`
 *   2) 通过 eval 在已登录的 ScopeSentry 页面里执行
 *   3) 返回 JSON 数组，保存为 docs/ui-audit-baseline.json
 *
 * 检查项对应 docs/UI_UX_REVIEW.md 的交互规范。
 */
async function uiAudit(routes, opts) {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
  // 列表页首屏要等接口返回，900ms 时可能还在骨架屏
  const wait = (opts && opts.wait) || 1600
  // 可见性判断不能用 offsetParent：Element Plus 的弹窗/抽屉内容挂在 position:fixed 的
  // overlay 里，offsetParent 恒为 null，于是「打开的弹窗」会被当成不存在
  // （2026-11-30 实测：漏洞详情弹窗明明开着，用它判断却是 false）。
  const vis = (el) => {
    if (!el) return false
    if (typeof el.checkVisibility === 'function') {
      return el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })
    }
    const r = el.getBoundingClientRect()
    return (r.width > 0 || r.height > 0) && getComputedStyle(el).visibility !== 'hidden'
  }
  const out = []

  for (const route of routes) {
    location.hash = route
    await sleep(wait)

    const vw = window.innerWidth
    const tables = [...document.querySelectorAll('.el-table')].filter(vis)
    const rows = tables.reduce(
      (n, t) => n + t.querySelectorAll('.el-table__body-wrapper tbody tr').length,
      0
    )
    const paginations = [...document.querySelectorAll('.el-pagination')].filter(vis).length
    const empties = [...document.querySelectorAll('.el-empty, .el-table__empty-text')].filter(vis)
      .length

    const destructive = [...document.querySelectorAll('button')]
      // 只统计「删除」类（依赖选中项）；清空/清除属于全局操作，不需要选中
      .filter((b) => vis(b) && !b.closest('.el-table') && /^删除/.test(b.innerText.trim()))
      .filter((b) => !b.disabled).length

    const anyChecked = !!document.querySelector(
      '.el-table__body-wrapper tbody tr .el-checkbox.is-checked'
    )

    // 图标本身或它的可点击父级有 aria-label 都算有名字
    const unnamedIcons = [...document.querySelectorAll('i.el-icon.cursor-pointer')].filter((i) => {
      if (!vis(i)) return false
      if (i.getAttribute('aria-label')) return false
      const labelledParent = i.closest('[aria-label]')
      return !labelledParent
    }).length

    const skeletonVisible = [...document.querySelectorAll('.el-skeleton')].filter(vis).length

    // 控件被切：下拉/按钮/标签这类「有边框的东西」不该出现文字被裁。
    // 2026-11-30 实测：漏洞表状态列 minWidth=100 时，「已确认」被截成「Co…」，
    // 而布局审计（溢出/空分页）全绿 —— 这类问题只能靠量 scrollWidth 发现。
    // 表格里的 URL 列是故意 ellipsis 的（带 tooltip），所以只量控件，不量普通单元格。
    // 量「承载文字的叶子」，不是控件外壳：Element Plus 的 select 把文本放在
    // .el-select__placeholder 里，外壳（.el-select__wrapper）永远 sw==cw，
    // 只量外壳的话，把下拉压到 48px 也测不出来（本轮自测踩过）。
    const clipTargets = [
      '.el-select__placeholder',
      '.el-select__selected-item',
      '.el-button > span',
      '.el-input__inner',
      '.el-tag__content'
    ]
    const clippedControls = []
    clipTargets.forEach((sel) => {
      document.querySelectorAll(sel).forEach((el) => {
        if (!vis(el)) return
        if (el.parentElement && el.parentElement.closest(sel)) return
        // 只有「标签」的省略号是设计（技术名标签 max-width 96px + 悬停看全称）。
        // 下拉/按钮/输入框被切一律算缺陷——2026-11-30 实测状态列就是这么把「已确认」切成「Co…」的，
        // 而 Element Plus 给 select 的 wrapper 也挂了 el-tooltip__trigger，
        // 用「有 tooltip 就跳过」会把真缺陷一起放过（本轮自测抓到）。
        if (sel === '.el-tag__content') {
          const tag = el.closest('.el-tag')
          const hasTooltip =
            !!el.getAttribute('title') ||
            (tag && (tag.classList.contains('el-tooltip__trigger') || !!tag.getAttribute('title')))
          if (hasTooltip) return
        }
        const over = el.scrollWidth - el.clientWidth
        if (over > 2) {
          clippedControls.push({
            sel,
            text: (el.innerText || '').replace(/\s+/g, ' ').trim().slice(0, 24),
            over
          })
        }
      })
    })

    // 路由不存在时会渲染 404 页，此时所有指标都是 0，容易误判为"干净"
    const notFound = /页面不存在/.test(document.body.innerText || '')

    out.push({
      route,
      notFound,
      pageOverflow: Math.max(0, document.documentElement.scrollWidth - vw),
      tables: tables.length,
      rows,
      pagination: paginations,
      emptyState: empties,
      // 只有「有表格但没数据却还显示分页」才算问题（卡片列表页本来就没有 el-table）
      paginationWithoutRows: tables.length > 0 && rows === 0 && paginations > 0 ? 1 : 0,
      destructiveEnabledWithoutSelection: !anyChecked ? destructive : 0,
      unnamedIconControls: unnamedIcons,
      skeletonVisible,
      clippedControls: clippedControls.length,
      clippedSamples: clippedControls.slice(0, 3)
    })
  }

  return JSON.stringify(out)
}