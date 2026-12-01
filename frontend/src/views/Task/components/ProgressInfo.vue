<script setup lang="ts">
import { useRouter } from 'vue-router'
import { useI18n } from '@/hooks/web/useI18n'
import { reactive, h, ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { Table, TableColumn } from '@/components/Table'
import { getTaskProgressApi, pauseTaskTargetApi, resumeTaskTargetApi } from '@/api/task'
import { useTable } from '@/hooks/web/useTable'
import {
  ElButton,
  ElMessage,
  ElMessageBox,
  ElPagination,
  ElTag,
  ElTooltip,
  ElAlert,
  ElCheckbox,
  ElEmpty
} from 'element-plus'
import { Icon } from '@/components/Icon'
const { t } = useI18n()

const props = defineProps<{
  closeDialog: () => void
  getProgressInfoID: string
  getProgressInfotype: string
  getProgressInforunnerid: string
  // 该任务期间外部工具失败次数（0 表示无异常产出）
  cmdFail?: number
  // 当前任务名：产出一栏点击时带过去筛选
  taskName?: string
  // 弹窗是否打开：关闭后必须停掉 5 秒轮询，否则关掉对话框还在后台一直打接口
  visible?: boolean
}>()
// （2026-11-20 实测点「关闭」没反应，正是这个坑）。
// 模块列：直接显示耗时，而不是"完成/运行中"标签 + 悬停才看得到的时间戳。
// 用时：<60s → 「12s」；>=60s → 「1m23s」；>=1h → 「1h05m」。
const fmtDuration = (start: string, end: string): string => {
  if (!start) return ''
  const s = new Date(start.replace(/-/g, '/')).getTime()
  const e = end ? new Date(end.replace(/-/g, '/')).getTime() : Date.now()
  if (!isFinite(s) || !isFinite(e) || e < s) return ''
  const sec = Math.round((e - s) / 1000)
  if (sec < 60) return sec + 's'
  const m = Math.floor(sec / 60)
  if (m < 60) return m + 'm' + String(sec % 60).padStart(2, '0') + 's'
  const hh = Math.floor(m / 60)
  return hh + 'h' + String(m % 60).padStart(2, '0') + 'm'
}

const moduleCell = (_: Recordable, __: TableColumn, cellValue: string[]) => {
  if (!Array.isArray(cellValue)) return '-'
  if (cellValue.length == 3) {
    return h(Icon, { icon: 'ph:prohibit' })
  }
  if (!cellValue[0]) return '-'
  const dur = fmtDuration(cellValue[0], cellValue[1])
  const done = !!cellValue[1]
  const tip = h('div', {}, [h('div', {}, ['Start: ' + cellValue[0]]), h('div', {}, ['End: ' + (cellValue[1] || '-')])])
  return h(ElTooltip, { placement: 'top' }, {
    content: () => tip,
    default: () =>
      h(ElTag, { type: done ? 'success' : 'primary', size: 'small' }, () =>
        (done ? dur : t('task.running') + ' ' + dur)
      )
  })
}

const progressColums = reactive<TableColumn[]>([
  {
    field: 'target',
    label: t('task.taskTarget'),
    minWidth: 40,
    formatter: (row: Recordable, __: TableColumn, cellValue: string) => {
      const tooltipContent = row.node && row.node !== '' ? row.node : null
      const base = tooltipContent
        ? h(
            ElTooltip,
            { content: tooltipContent, placement: 'top', rawContent: true },
            {
              default: () => cellValue // 用 cellValue 作为原始数据显示
            }
          )
        : cellValue // 如果 row.node 是空字符串，则直接显示 cellValue
      if (row.paused === true) {
        return h('span', { class: 'paused-target' }, [
          base,
          h(ElTag, { type: 'info', size: 'small', class: 'ml-2' }, () => t('task.targetPaused'))
        ])
      }
      return base
    }
  },
  {
    field: 'TargetHandler',
    label: t('scanTemplate.TargetHandler'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'SubdomainScan',
    label: t('scanTemplate.SubdomainScan'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'SubdomainSecurity',
    label: t('scanTemplate.SubdomainSecurity'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'PortScanPreparation',
    label: t('scanTemplate.PortScanPreparation'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'PortScan',
    label: t('scanTemplate.PortScan'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'PortFingerprint',
    label: t('scanTemplate.PortFingerprint'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'AssetMapping',
    label: t('scanTemplate.AssetMapping'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'AssetHandle',
    label: t('scanTemplate.AssetHandle'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'URLScan',
    label: t('scanTemplate.URLScan'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'WebCrawler',
    label: t('scanTemplate.WebCrawler'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'URLSecurity',
    label: t('scanTemplate.URLSecurity'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'DirScan',
    label: t('scanTemplate.DirScan'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'VulnerabilityScan',
    label: t('scanTemplate.VulnerabilityScan'),
    minWidth: 30,
    formatter: moduleCell
  },
  {
    field: 'All',
    label: t('common.all'),
    // 这一列放的是「运行中 52m48s」这类长标签，30px 会把它裁掉半边（2026-11-25 截图复现）。
    minWidth: 150,
    formatter: moduleCell
  },
  {
    field: 'pausedAction',
    label: t('common.operation'),
    width: 100,
    formatter: (row: Recordable) => {
      const paused = row.paused === true
      return h(
        ElButton,
        {
          link: true,
          type: paused ? 'primary' : 'warning',
          onClick: () => toggleTarget(row)
        },
        () => (paused ? t('task.resumeTarget') : t('task.pauseTarget'))
      )
    }
  }
])
const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    const res = await getTaskProgressApi(props.getProgressInfoID, currentPage.value, pageSize.value)
    // 顺带取任务级工具失败数（接口已返回），不再依赖父组件传参
    cmdFail.value = (res.data as any).cmdFail || 0
    outcome.value = (res.data as any).outcome || {}
    timeSpend.value = (res.data as any).timeSpend || { modules: [], totalMinutes: 0, spanMinutes: 0, targets: 0 }
    wallClock.value = (res.data as any).wallClock || null
    return {
      total: res.data.total,
      list: res.data.list
    }
  },
  immediate: false
})
const { loading, dataList, total, currentPage, pageSize, fetchError } = tableState
const listEmptyText = computed(() =>
  fetchError.value ? t('common.loadFailed') : t('common.noData')
)

// 目标级小结：表格里每行一个目标、每列一个模块，肉眼统计很费劲。
// 按「模块字段是否都结束」算出 已完成/进行中/跳过，一眼看出整体推进（2026-11-20）。
const targetStats = computed(() => {
  const rows = (dataList.value || []) as any[]
  // 「全部」列（All）才是目标级的权威标记：[start, end]。
  // 之前按各模块字段推算，模块数是动态增加的，永远凑不齐 → 81% 的任务显示「已完成 0」
  // （2026-11-20 实测：All 已有 end，但模块还没列全）。
  const moduleFields = (progressColums as any[])
    .map((c) => c.field)
    .filter((f) => f && !['target', 'node', 'action', 'pausedAction', 'All'].includes(f))
  let done = 0
  let running = 0
  let skipped = 0
  for (const r of rows) {
    const all = r?.All
    if (Array.isArray(all) && all.length >= 2) {
      if (all[1]) { done++; continue }
      if (all[0]) { running++; continue }
    }
    // 没有 All 记录时退回按模块估算
    let started = 0
    let ended = 0
    let skippedMark = false
    for (const f of moduleFields) {
      const v = r?.[f]
      if (!Array.isArray(v)) continue
      if (v.length === 3) { skippedMark = true; continue }
      if (v[0]) started++
      if (v[0] && v[1]) ended++
    }
    if (started === 0 && skippedMark) skipped++
    else if (started > 0 && ended >= started) done++
    else if (started > 0) running++
  }
  return { total: rows.length, done, running, skipped }
})

// 模块列默认只显示「真的有数据」的那些：任务没跑到的模块留空列只会拉长横向滚动。
// 想看全部就打开「显示全部模块」。
const showAllModules = ref(false)
const visibleColumns = computed(() => {
  // 还没拿到数据时不能折叠：否则列数组变空，表格渲染不出来（实测首屏空白）
  if (showAllModules.value || !(dataList.value || []).length) return progressColums
  return progressColums.filter((c: any) => {
    const f = c.field
    if (!f || f === 'target' || f === 'node' || f === 'action') return true
    return (dataList.value || []).some((row: any) => {
      const v = row[f]
      if (Array.isArray(v)) return v.some((x: string) => x !== '' && x !== undefined && x !== null)
      return !!v
    })
  })
})
const { getList } = tableMethods

// 暂停/恢复单个目标（issue #277）：暂停前确认一次，恢复直接执行
const toggleTarget = async (row: Recordable) => {
  const paused = row.paused === true
  try {
    if (paused) {
      await resumeTaskTargetApi(props.getProgressInfoID, row.target)
    } else {
      await ElMessageBox.confirm(
        t('task.pauseTargetConfirm', { target: row.target }),
        t('common.delWarning'),
        { confirmButtonText: 'OK', cancelButtonText: t('common.cancel'), type: 'warning' }
      )
      await pauseTaskTargetApi(props.getProgressInfoID, row.target)
    }
    ElMessage.success(t('common.success'))
    getList()
  } catch {
    // 取消确认或请求失败：失败提示由 axios 拦截器统一弹出
  }
}

// 自动刷新：任务进度是动态的，弹窗打开期间每 5 秒静默刷新一次，
// 用户不用手动点、也看不到整表闪白（Table 的 loading 只在新查询时置位）。
const outcomeLabels: Record<string, string> = { subdomain: t("task.outSubdomain"), url: t("task.outUrl"), asset: t("task.outAsset"), vulnerability: t("task.outVuln") }
// 产出标签跳转：漏洞去结果页，子域/资产去资产页对应 Tab（带 task=="名字" 过滤）
const router = useRouter()
const clickableTabs: Record<string, string> = { vulnerability: '', subdomain: 'subdomain', asset: 'asset' }
const onOutcomeClick = (key: string) => {
  const tab = clickableTabs[key]
  if (tab === undefined || !props.taskName) return
  if (key === 'vulnerability') {
    router.push({ path: '/asset-information/nuclei-result', query: { taskName: props.taskName } })
  } else {
    router.push({
      path: '/asset-information',
      query: { tab, search: 'task=="' + props.taskName + '"' }
    })
  }
  props.closeDialog && props.closeDialog()
}
const cmdFail = ref(0)
// 任务产出统计（子域/URL/资产/漏洞）
const outcome = ref<Record<string, number>>({})
// 时间花在哪：接口按「当前页目标 × 模块」累加好的模块耗时分布（降序）
const timeSpend = ref<{ modules: { module: string; minutes: number; percent: number }[]; totalMinutes: number; spanMinutes: number; targets: number }>({
  modules: [],
  totalMinutes: 0,
  spanMinutes: 0,
  targets: 0
})
// 墙钟 vs 真正在扫：一条 47 小时的任务可能只有 24 分钟在扫（排队/重启/暂停），
// 只报「花了 47 小时」会让人误判成扫描慢。
const wallClock = ref<{
  wallMinutes: number
  scanMinutes: number
  idleMinutes?: number
  sampled?: boolean
  paused?: boolean
} | null>(null)
const wallText = computed(() => {
  const w = wallClock.value
  if (!w || !w.wallMinutes) return ''
  const wall = fmtMinutes(w.wallMinutes)
  // 采样态只给墙钟：当前页目标没覆盖全量时，空档会被算大
  if (w.sampled || w.idleMinutes == null) return t('task.wallClockOnly', { wall })
  return w.paused
    ? t('task.wallClockPaused', { wall, scan: fmtMinutes(w.scanMinutes) })
    : t('task.wallClock', { wall, scan: fmtMinutes(w.scanMinutes), idle: fmtMinutes(w.idleMinutes) })
})

// 只显示前三名：剩下的塞进 tooltip。一屏最多十几列模块，全铺出来又是一片噪音。
const topModules = computed(() => (timeSpend.value.modules || []).slice(0, 3))
const restModules = computed(() => (timeSpend.value.modules || []).slice(3))
const fmtMinutes = (min: number): string => {
  if (!isFinite(min) || min <= 0) return '0m'
  if (min < 1) return '<1m'
  if (min < 60) return Math.round(min) + 'm'
  const h = Math.floor(min / 60)
  const m = Math.round(min % 60)
  return h + 'h' + String(m).padStart(2, '0') + 'm'
}
const fmtPercent = (pct: number): string => (pct >= 10 ? Math.round(pct) + '%' : pct.toFixed(1) + '%')
// 模块字段名 → 界面标签，复用进度表头同一套 i18n key
const moduleLabel = (name: string): string => {
  const col = (progressColums as any[]).find((c) => c.field === name)
  return col ? col.label : name
}
const lastRefresh = ref('')
const autoRefresh = ref(true)
let timer: ReturnType<typeof setInterval> | null = null

const refreshOnce = async () => {
  // 注意：只有「定时轮询」该跳过后台，首次加载不能跳过——
  // 否则在后台标签里打开弹窗会永远显示「暂无数据」（2026-11-20 实测）。
  try {
    await getList()
    const d = new Date()
    const pad = (n: number) => String(n).padStart(2, '0')
    lastRefresh.value = `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
  } catch {
    // 静默失败：不打扰用户，下一轮继续
  }
}

const startAuto = () => {
  stopAuto()
  if (!autoRefresh.value) return
  timer = setInterval(() => {
    // 后台标签页不轮询：看不见的时候纯浪费
    if (typeof document !== 'undefined' && document.hidden) return
    void refreshOnce()
  }, 5000)
}
const stopAuto = () => {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
}
const toggleAuto = () => {
  if (autoRefresh.value) {
    startAuto()
    refreshOnce()
  } else {
    stopAuto()
  }
}

// 换了任务就要重新拉数据：弹窗没关（Esc 没生效/连续点两行）时 id 变了但 visible 没变，
// 不重新取数就会一直显示上一个任务的目标（2026-11-20 实测）。
watch(
  () => props.getProgressInfoID,
  (id, old) => {
    if (!id || id === old) return
    currentPage.value = 1
    refreshOnce()
  }
)

// 后台标签页不轮询；关闭弹窗立即停
watch(
  () => props.visible,
  (v) => {
    if (v) {
      refreshOnce()
      startAuto()
    } else {
      stopAuto()
    }
  }
)
onMounted(async () => {
  await refreshOnce()
  if (props.visible !== false) startAuto()
})
onUnmounted(stopAuto)
</script>
<template>
  <ElAlert
    v-if="cmdFail > 0"
    type="error"
    :closable="false"
    show-icon
    style="margin-bottom: 8px"
    :title="t('task.cmdFailBanner', { n: cmdFail })"
  />
  <div v-if="targetStats.total" class="target-stats">
    <span>{{ t('task.targetStats', { total: targetStats.total }) }}</span>
    <ElTag type="success" size="small" effect="plain">{{ t('task.targetDone', { n: targetStats.done }) }}</ElTag>
    <ElTag v-if="targetStats.running" type="primary" size="small" effect="plain">
      {{ t('task.targetRunning', { n: targetStats.running }) }}
    </ElTag>
    <ElTag v-if="targetStats.skipped" type="info" size="small" effect="plain">
      {{ t('task.targetSkipped', { n: targetStats.skipped }) }}
    </ElTag>
  </div>

  <div class="module-toggle">
    <ElCheckbox v-model="showAllModules" size="small">{{ t('task.showAllModules') }}</ElCheckbox>
    <span class="module-toggle__hint">{{ t('task.moduleColumnsHint', { n: visibleColumns.length - 2 }) }}</span>
  </div>

  <div v-if="Object.values(outcome).some(v => v > 0)" class="outcome-bar">
    <span class="outcome-title">{{ t("task.outcome") }}</span>
    <ElTag
      v-for="(label, key) in outcomeLabels"
      :key="key"
      v-show="(outcome as any)[key]"
      size="small"
      type="info"
      effect="plain"
      :class="{ 'outcome-clickable': clickableTabs[key] !== undefined }"
      @click="onOutcomeClick(key)"
    >
      {{ label }} {{ (outcome as any)[key] }}
    </ElTag>
  </div>
  <!-- 时间花在哪：进度矩阵是「目标 × 模块」的格子，人眼算不出谁吃掉了时间。
       只在有实测数据时出现，样本量写在右侧（弹窗按页取，不等于全任务）。 -->
  <div v-if="timeSpend.totalMinutes > 0" class="outcome-bar time-spend">
    <span class="outcome-title">{{ t('task.timeSpend') }}</span>
    <ElTooltip v-for="m in topModules" :key="m.module" placement="top">
      <template #content>
        {{ moduleLabel(m.module) }} · {{ fmtMinutes(m.minutes) }} · {{ fmtPercent(m.percent) }}
      </template>
      <ElTag size="small" :type="m.percent >= 50 ? 'warning' : 'info'" effect="plain">
        {{ moduleLabel(m.module) }} {{ fmtMinutes(m.minutes) }} · {{ fmtPercent(m.percent) }}
      </ElTag>
    </ElTooltip>
    <ElTooltip v-if="restModules.length" placement="top">
      <template #content>
        <div v-for="m in restModules" :key="m.module">
          {{ moduleLabel(m.module) }} · {{ fmtMinutes(m.minutes) }} · {{ fmtPercent(m.percent) }}
        </div>
      </template>
      <ElTag size="small" type="info" effect="plain">
        {{ t('task.timeSpendMore', { n: restModules.length }) }}
      </ElTag>
    </ElTooltip>
    <span class="time-spend__sample">{{ t('task.timeSpendSample', { n: timeSpend.targets }) }}</span>
  </div>
  <!-- 墙钟 vs 扫描：数字来自接口，不在这里做减法 -->
  <div v-if="wallText" class="wall-clock">
    <span class="wall-clock__text">{{ wallText }}</span>
  </div>
  <div class="progress-hint">
    <span class="hint-text">
      {{ t('task.autoRefreshHint') }}
      <span v-if="lastRefresh">· {{ t('task.lastRefresh') }} {{ lastRefresh }}</span>
    </span>
    <ElButton size="small" :type="autoRefresh ? 'primary' : 'default'" @click="toggleAuto">
      {{ autoRefresh ? t('task.autoRefreshOn') : t('task.autoRefreshOff') }}
    </ElButton>
  </div>
  <!-- 空态要说清「为什么还没数据」：节点领取任务后才会按模块写进度，
       只显示 el-table 默认的「暂无数据」看不出是没跑还是没产出 -->
  <ElEmpty
    v-if="!loading && !dataList.length"
    :description="t('task.progressEmptyHint')"
    :image-size="80"
  />
  <Table
    :empty-text="listEmptyText"
    v-else
    v-model:pageSize="pageSize"
    v-model:currentPage="currentPage"
    @register="tableRegister"
    :columns="visibleColumns"
    :data="dataList"
    rowKey="_id"
    :loading="loading"
    :resizable="true"
    max-height="600"
    :tooltip-options="{
      offset: 1,
      showArrow: false,
      effect: 'dark',
      enterable: true,
      showAfter: 0,
      popperOptions: {},
      popperClass: 'test',
      placement: 'top',
      hideAfter: 0,
      disabled: true
    }"
    :style="{
      fontFamily:
        '-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,Helvetica Neue,Arial,Noto Sans,sans-serif,Apple Color Emoji,Segoe UI Emoji,Segoe UI Symbol,Noto Color Emoji'
    }"
  />
  <!-- 分页不再套 ElCard：弹窗里再嵌一层卡片会多出边框和底色，看着像两页叠在一起 -->
  <div class="progress-footer">
    <ElPagination
      v-if="total > 0"
      v-model:pageSize="pageSize"
      v-model:currentPage="currentPage"
      :page-sizes="[10, 20, 50, 100, 200, 500, 1000]"
      layout="total, sizes, prev, pager, next, jumper"
      :total="total"
    />
  </div>
</template>

<style scoped>
.progress-footer {
  display: flex;
  justify-content: flex-end;
  padding-top: 8px;
}

.target-stats {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.module-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}
.module-toggle__hint {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.progress-footer {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}

/* 刷新提示行：文字左、开关右，空间不足时换行。
   原来是裸 div，按钮会压到「更新于 …」上面（2026-11-25 截图复现）。 */
.progress-hint {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin: 4px 0 10px;
}
.progress-hint .hint-text {
  flex: 1 1 240px;
  min-width: 0;
}

.outcome-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
  font-size: 13px;
}
.outcome-title {
  color: var(--el-text-color-secondary);
}
.outcome-clickable {
  cursor: pointer;
}
.time-spend {
  flex-wrap: wrap;
}
.time-spend__sample {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
/* 墙钟 vs 扫描：一行灰字，不与上面的模块标签抢注意力 */
.wall-clock {
  margin: 2px 0 8px;
}
.wall-clock__text {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.outcome-clickable:hover {
  border-color: var(--el-color-primary);
}
</style>
