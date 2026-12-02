<script setup lang="ts">
import PanelGroup from './components/PanelGroup.vue'
import {
  ElRow,
  ElCol,
  ElCard,
  ElProgress,
  ElText,
  ElTooltip,
  ElButton,
  ElForm,
  ElFormItem,
  ElInput,
  ElTag,
  ElMessage,
} from 'element-plus'

import { Table, TableColumn } from '@/components/Table'
import { failReasonText } from '@/utils/failReason'

import { Dialog } from '@/components/Dialog'
import { ref, reactive, h, Ref, computed } from 'vue'
import { getNodeDataApi } from '@/api/node'
import { getTaskDataApi } from '@/api/task'
import { useI18n } from '@/hooks/web/useI18n'
import { UPDATEsYSTEMApi, getVersionDataApi } from '@/api/dashboard/analysis'
import {
  getDashboardTrendApi,
  getMappingStatusApi,
  type DashboardTrend,
  type MappingStatus,
} from '@/api/dashboard'
import { checkKeyApi } from '@/api/plugins'
import { useVisibleInterval } from '@/hooks/web/useVisibleInterval'
import { useSingleTabLeader } from '@/hooks/web/useSingleTabLeader'

const { t } = useI18n()

// 服务端自身健康：负载/内存/磁盘。之前这些只在 /healthz 里，界面上看不到——
// 宿主被别的容器吃满 CPU 时（load 19/4 核），服务端会被拖到探活失败还无人察觉（2026-11-20）。
// 近 7 天产出趋势：接口一直有、界面一直没接。/stats 只给「现在有多少」，
// 看不出「这几天还在不在产出」——而后者才是判断扫描是否卡住的第一眼信号。
const trend = ref<DashboardTrend | null>(null)
// 两条序列各自归一：资产日均上万、漏洞个位数，共用一个最大值会把漏洞柱压成一条线，
// 而「这几天有没有新漏洞」正是要看的那条。悬停里给的是真实数字，柱高只表达相对量。
const trendMaxAsset = computed(() => Math.max(1, ...(trend.value?.assets || [1])))
const trendMaxVuln = computed(() => Math.max(1, ...(trend.value?.vulns || [1])))
const loadTrend = async () => {
  try {
    trend.value = (await getDashboardTrendApi(7)).data
  } catch {
    trend.value = null
  }
}
// 测绘进度：回答「还要扫多久」。数字来自服务端 PSL 口径，与 MCP 的 get_mapping_status 同源 ——
// 界面上零散的任务列表看不出「还剩多少房源没动过」。
const mapping = ref<MappingStatus | null>(null)
const loadMapping = async () => {
  try {
    mapping.value = (await getMappingStatusApi()).data
  } catch {
    mapping.value = null
  }
}
const mappingTotal = computed(() => {
  const r = mapping.value?.roots
  if (!r) return 0
  return r.scanned + r.neverScanned
})
const mappingScannedPct = computed(() => {
  const total = mappingTotal.value
  if (!total) return 0
  return Math.round(((mapping.value?.roots.scanned || 0) * 100) / total)
})

const serverHealth = ref<any>(null)
const loadServerHealth = async () => {
  try {
    const res = await fetch('/healthz', { headers: { Accept: 'application/json' } })
    serverHealth.value = await res.json()
  } catch {
    serverHealth.value = null
  }
}
const healthTone = (v: number, warn: number, danger: number) =>
  v >= danger ? 'danger' : v >= warn ? 'warning' : 'success'
// 集群压力汇总：首页第一屏就要能看出「有几台节点在硬撑」
const nodeSummary = computed(() => {
  const list = (nodeData.value || []) as any[]
  if (!list.length) return null
  const online = list.filter((n) => String(n.state) === '1').length
  const high = list.filter((n) => Number(n.containerMem) >= 90).length
  const warm = list.filter(
    (n) => Number(n.containerMem) >= 70 && Number(n.containerMem) < 90
  ).length
  return { total: list.length, online, high, warm }
})

const loadRatio = computed(() => {
  const h = serverHealth.value?.host
  if (!h || !h.cpus) return 0
  return Number((h.load1 / h.cpus).toFixed(2))
})

const loading = ref(true)
// 首屏就取一次服务端健康（/healthz 是公开接口，不需要登录态）
loadServerHealth()
// 每 30 秒刷新：健康是要"盯"的指标，进来一次就不动等于没有
useVisibleInterval(() => {
  loadServerHealth()
  void loadTrend()
}, 30000)
// 趋势首屏取一次；30 秒轮询里再刷新（按天统计，刷太快没意义）
void loadTrend()
// 测绘进度：房源统计要扫全库 distinct，不进 30 秒轮询；进页面取一次，手动刷新即可。
void loadMapping()

const nodeColumns = reactive<TableColumn[]>([
  {
    field: 'name',
    label: t('node.nodeName')
  },
  {
    field: 'running',
    label: t('node.taskCount'),
    formatter: (_: Recordable, __: TableColumn, cellValue: number) => {
      return h(
        ElTag,
        {
          round: true,
          effect: 'dark'
        },
        () => cellValue
      )
    }
  },
  {
    field: 'finished',
    label: t('node.finished'),
    formatter: (_: Recordable, __: TableColumn, cellValue: number) => {
      return h(
        ElTag,
        {
          round: true,
          effect: 'dark'
        },
        () => cellValue
      )
    }
  },
  {
    field: 'queueLen',
    label: t('node.queueLen'),
    formatter: (_: Recordable, __: TableColumn, cellValue: number) => {
      const n = Number(cellValue || 0)
      // 0 不显示标签，免得每行都是个「0」；>0 给个提示说明「节点一次只跑一个」
      if (!n) return h('span', { class: 'queue-zero' }, '-')
      return h(
        ElTooltip,
        { effect: 'dark', placement: 'top', content: t('node.queueLenHint', { n }) },
        () => h(ElTag, { round: true, effect: 'plain', type: 'warning' }, () => String(n))
      )
    }
  },
  {
    field: 'state',
    label: t('node.nodeStatus'),
    formatter: (_: Recordable, __: TableColumn, cellValue: string) => {
      return h(
        ElTag,
        {
          type: cellValue === '1' ? 'success' : cellValue === '2' ? 'warning' : 'danger',
          effect: 'dark'
        },
        () =>
          cellValue == '1'
            ? t('node.statusRun')
            : cellValue == '2'
              ? t('node.statusStop')
              : t('node.statusError')
      )
    }
  }
])

const taskColums = reactive<TableColumn[]>([
  {
    field: 'name',
    label: t('task.taskName')
  },
  {
    field: 'taskNum',
    label: t('task.taskCount'),
    formatter: (_: Recordable, __: TableColumn, cellValue: number) => {
      return h(
        ElTag,
        {
          round: true,
          effect: 'dark'
        },
        () => cellValue
      )
    }
  },
  {
    field: 'progress',
    label: t('task.taskProgress'),
    formatter: (_: Recordable, __: TableColumn, cellValue: number) => {
      return h(ElProgress, {
        percentage: cellValue,
        type: 'line',
        striped: true,
        status: cellValue < 100 ? '' : 'success',
        stripedFlow: cellValue < 100 ? true : false
      })
    }
  },
  {
    field: 'status',
    label: t('common.state'),
    formatter: (row: Recordable, __: TableColumn, cellValue: number) => {
      // 与任务页同一套配色：待开始/运行中/暂停/完成/失败
      const map: Record<number, { type: any; text: string }> = {
        0: { type: 'primary', text: t('task.waitStart') },
        1: { type: 'info', text: t('task.running') },
        2: { type: 'warning', text: t('task.stop') },
        3: { type: 'success', text: t('task.finish') },
        4: { type: 'danger', text: t('task.failed') }
      }
      const item = map[cellValue] || { type: 'default', text: '—' }
      // 排队中额外说明：状态是待开始但进度不为 0，就是「排在别人后面等着重跑」
      const tip =
        cellValue === 0 && Number(row?.progress) > 0
          ? row?.queuePos
            ? t('task.queuedAt', { n: row.queuePos })
            : t('task.queuedHint')
          : failReasonText(row, t)
      return h(ElTooltip, { effect: 'dark', placement: 'left', content: tip, disabled: !tip }, () =>
        h(ElTag, { type: item.type, size: 'small' }, () => item.text)
      )
    }
  },
  {
    field: 'creatTime',
    label: t('task.createTime')
  }
])

const nodeUsageColumns = reactive<TableColumn[]>([
  {
    field: 'name',
    label: t('node.nodeName')
  },
  {
    field: 'cpuNum',
    label: t('node.nodeUsageCpu'),
    formatter: (_: Recordable, __: TableColumn, cellValue: string) => {
      let numericValue = parseFloat(cellValue)
      numericValue = parseFloat(numericValue.toFixed(2))
      return h(ElProgress, {
        percentage: numericValue,
        type: 'dashboard',
        /* 默认 126px 的仪表盘放在表格里会把行撑到 130px 高，缩到 56px */
        width: 56,
        strokeWidth: 5,
        color: numericValue < 50 ? '#26a33f' : numericValue <= 80 ? '#fe9900' : '#df2800'
      })
    }
  },
  {
    field: 'memNum',
    label: t('node.nodeUsageMemory'),
    formatter: (_: Recordable, __: TableColumn, cellValue: string) => {
      let numericValue = parseFloat(cellValue)
      numericValue = parseFloat(numericValue.toFixed(2))
      return h(ElProgress, {
        percentage: numericValue,
        type: 'dashboard',
        width: 56,
        strokeWidth: 5,
        color: numericValue < 50 ? '#26a33f' : numericValue < 80 ? '#fe9900' : '#df2800'
      })
    }
  }
])

const versionColumns = reactive<TableColumn[]>([
  {
    field: 'name',
    label: t('common.name')
  },
  {
    field: 'cversion',
    label: t('common.cversion')
  },
  {
    field: 'lversion',
    label: t('common.lversion'),
    formatter: (row: Recordable, __: TableColumn, cellValue: string) => {
      if (row.cversion != row.lversion) {
        updateFlag.value = true
        const msgArray = row.msg.split('\\n')
        let content = ''
        msgArray.forEach((line) => {
          content += `<div>${line}</div>`
        })
        return h(
          ElTooltip,
          {
            placement: 'top',
            content: content,
            rawContent: true
          },
          [
            h(
              ElText,
              {
                type: 'danger'
              },
              cellValue
            )
          ]
        )
      } else {
        return h(ElText, cellValue)
      }
    }
  }
])

let nodeUsageData: Ref<{ name: string; cpuNum: number; memNum: number }[]> = ref([])

const nodeData = ref<
  {
    name: string
    running: number
    finished: number
    state: number
    cpuNum: number
    memNum: number
    containerMem?: number
    // 排队任务数：节点一次只跑一个任务，队列深度直接决定「下一个任务什么时候开始」
    queueLen?: number
  }[]
>([])

const getNodeState = async () => {
  try {
    const res = await getNodeDataApi()
    if (res && res.data && Array.isArray(res.data.list)) {
      nodeData.value = res.data.list.map((node) => ({
        name: node.name,
        running: node.running,
        state: node.state,
        finished: node.finished,
        cpuNum: node.cpuNum,
        memNum: node.memNum,
        // 容器内存才是节点的真实压力（宿主 memNum 看不出 cgroup 限制）
        containerMem: node.containerMem,
        queueLen: node.queueLen
      }))
      nodeUsageData.value = reactive(
        res.data.list.map((node) => ({
          name: node.name,
          cpuNum: node.cpuNum,
          memNum: node.memNum
        }))
      )
    }
  } catch (error) {
    console.error('Error fetching node data:', error)
  } finally {
    // 不论请求成功或失败，都会执行的代码块
    loading.value = false
  }
}

const taskData = ref<
  {
    name: string
    taskNum: string
    progress: string
    status: number
    // 排队信息：进度 92% 但状态是「待开始」时，只有这两个字段能解释为什么
    queued?: boolean
    queuePos?: number
    failReason?: string
    creatTime: string
  }[]
>([])

const getTaskData = async () => {
  const res = await getTaskDataApi('', 1, 10)
  // 只挑表格要用的字段，但 status/排队信息必须带上：
  // 首页只看进度条会把「排队中 92%」误读成「跑到 92% 卡住了」（2026-11-28）
  taskData.value = reactive(
    res.data.list.map((task) => ({
      name: task.name,
      taskNum: task.taskNum,
      progress: task.progress,
      status: task.status ?? 0,
      queued: task.queued,
      queuePos: task.queuePos,
      failReason: task.failReason,
      creatTime: task.creatTime
    }))
  )
}

const versionData = ref<
  {
    name: string
    cversion: string
    lversion: string
    msg: string
  }[]
>([])

const getVersionData = async () => {
  const res = await getVersionDataApi()
  console.log(res)
  versionData.value = reactive(
    res.data.list.map((v) => ({
      name: v.name,
      cversion: v.cversion,
      lversion: v.lversion,
      msg: v.msg
    }))
  )
}

const getAllApi = async () => {
  await Promise.all([getNodeState(), getTaskData()])
  loading.value = false
}
getVersionData()
getAllApi()
const { isLeader: dashLeader } = useSingleTabLeader('dashboard')
useVisibleInterval(() => {
  if (!dashLeader.value) return
  getAllApi()
}, 10000)

const pluginKey = ref('')
const savePluginKey = async () => {
  if (pluginKey.value) {
    const res = await checkKeyApi(pluginKey.value)
    if (res.code == 200) {
      localStorage.setItem('plugin_key', pluginKey.value)
      keyDialogVisible.value = false
      UpdatedialogVisible.value = true
    }
  }
}
const updateFlag = ref(false)

const form = ref({
  server: 'https://github.com/Autumn-27/ScopeSentry/archive/refs/heads/main.zip',
  scan: ''
})
const UpdatedialogVisible = ref(false)
const keyDialogVisible = ref(false)
async function handleSubmit() {
  const key = localStorage.getItem(`plugin_key`) as string
  // 原来提交成功什么都不发生：弹窗不关、没有提示，用户以为按钮没生效
  try {
    const res = await UPDATEsYSTEMApi(form.value.server, form.value.scan, key)
    if (res.code == 505) {
      localStorage.removeItem('plugin_key')
      ElMessage.error(t('plugin.keyInvalid'))
      return
    }
    if (res.code == 200) {
      ElMessage.success(t('dashboard.updateStarted'))
      UpdatedialogVisible.value = false
    }
  } catch (error: any) {
    ElMessage.error(error?.message || t('common.operateFailed'))
  }
}
</script>

<template>
  <PanelGroup />
  <!-- 近 7 天产出：/stats 只说「现在有多少」，这一条回答「这几天还在不在产出」 -->
  <ElCard v-if="trend && trend.labels.length" shadow="never" class="mb-12px trend-card">
    <div class="trend-head">
      <span class="trend-title">{{ t('dashboard.trendTitle') }}</span>
      <ElTag size="small" effect="plain" type="primary">{{ t('dashboard.trendAssets') }}</ElTag>
      <ElTag size="small" effect="plain" type="danger">{{ t('dashboard.trendVulns') }}</ElTag>
      <span class="trend-range">{{ trend.start.slice(0, 10) }} → {{ trend.end.slice(0, 10) }}</span>
    </div>
    <div class="trend-body">
      <ElTooltip v-for="(label, i) in trend.labels" :key="label" placement="top">
        <template #content>
          {{ label }} · {{ t('dashboard.trendAssets') }} {{ trend.assets[i] || 0 }} ·
          {{ t('dashboard.trendVulns') }} {{ trend.vulns[i] || 0 }}
        </template>
        <div class="trend-col">
          <div class="trend-bars">
            <div
              class="trend-fill is-asset"
              :style="{ height: Math.max(2, Math.round(((trend.assets[i] || 0) / trendMaxAsset) * 48)) + 'px' }"
            />
            <div
              class="trend-fill is-vuln"
              :style="{ height: Math.max(2, Math.round(((trend.vulns[i] || 0) / trendMaxVuln) * 48)) + 'px' }"
            />
          </div>
          <span class="trend-label">{{ label.slice(5) }}</span>
        </div>
      </ElTooltip>
    </div>
  </ElCard>
  <ElCard v-if="serverHealth" shadow="never" class="mb-12px server-health">
    <div class="server-health__row">
      <span class="server-health__title">{{ t('dashboard.serverHealth') }}</span>
      <ElTag size="small" effect="plain" type="info">v{{ serverHealth.version }}</ElTag>
      <ElTag size="small" effect="plain" :type="healthTone(loadRatio, 0.9, 1.5)">
        {{ t('dashboard.load') }} {{ serverHealth.host?.load1 }} / {{ serverHealth.host?.cpus }}
        {{ t('common.cores') }}
      </ElTag>
      <ElTag
        size="small"
        effect="plain"
        :type="healthTone(100 - (serverHealth.host?.memAvailablePercent || 100), 80, 92)"
      >
        {{ t('dashboard.memAvailable') }}
        {{ (serverHealth.host?.memAvailablePercent || 0).toFixed(0) }}%
      </ElTag>
      <ElTag
        size="small"
        effect="plain"
        :type="healthTone(100 - (serverHealth.host?.diskFreePercent || 100), 80, 92)"
      >
        {{ t('dashboard.diskFree') }} {{ (serverHealth.host?.diskFreePercent || 0).toFixed(0) }}%
      </ElTag>
      <!-- 依赖状态：宿主健康但 Mongo/Redis 挂了，服务端一样不能用 -->
      <ElTag
        size="small"
        effect="plain"
        :type="serverHealth.checks?.mongo?.ok ? 'success' : 'danger'"
      >
        MongoDB {{ serverHealth.checks?.mongo?.ok ? t('dashboard.depOk') : t('dashboard.depDown') }}
      </ElTag>
      <ElTag
        size="small"
        effect="plain"
        :type="serverHealth.checks?.redis?.ok ? 'success' : 'danger'"
      >
        Redis {{ serverHealth.checks?.redis?.ok ? t('dashboard.depOk') : t('dashboard.depDown') }}
      </ElTag>
      <template v-if="nodeSummary">
        <ElTag
          size="small"
          effect="plain"
          :type="nodeSummary.online === nodeSummary.total ? 'success' : 'danger'"
        >
          {{ t('dashboard.nodesOnline', { a: nodeSummary.online, b: nodeSummary.total }) }}
        </ElTag>
        <ElTag v-if="nodeSummary.high" size="small" effect="dark" type="danger">
          {{ t('dashboard.nodesHigh', { n: nodeSummary.high }) }}
        </ElTag>
        <ElTag v-else-if="nodeSummary.warm" size="small" effect="plain" type="warning">
          {{ t('dashboard.nodesWarm', { n: nodeSummary.warm }) }}
        </ElTag>
        <ElTag v-else size="small" effect="plain" type="success">
          {{ t('dashboard.nodesFine') }}
        </ElTag>
      </template>
    </div>
  </ElCard>
  <!-- 测绘进度：还剩多少房源、跑多快、多久扫完。数字与 MCP get_mapping_status 同源 -->
  <ElCard v-if="mapping" shadow="never" class="mb-12px mapping-card">
    <div class="mapping-head">
      <span class="mapping-title">{{ t('dashboard.mappingTitle') }}</span>
      <ElTag size="small" effect="plain" type="info">
        {{ t('dashboard.mappingQueue', { p: mapping.queue.pending, r: mapping.queue.running }) }}
      </ElTag>
      <ElTag v-if="mapping.quality.lowYieldPct >= 40" size="small" effect="plain" type="warning">
        {{ t('dashboard.mappingLowYield', { p: mapping.quality.lowYieldPct }) }}
      </ElTag>
    </div>
    <ElProgress
      :percentage="mappingScannedPct"
      :stroke-width="14"
      :format="() => mappingScannedPct + '%'"
    />
    <div class="mapping-nums">
      <span>{{ t('dashboard.mappingScanned', { n: mapping.roots.scanned }) }}</span>
      <span>{{ t('dashboard.mappingNever', { n: mapping.roots.neverScanned }) }}</span>
      <span>{{ t('dashboard.mappingRate', { n: mapping.rate.tasksPerHour }) }}</span>
      <span>{{ t('dashboard.mappingEta', { n: mapping.rate.etaDays }) }}</span>
    </div>
    <div v-if="mapping.samples.length" class="mapping-samples">
      {{ t('dashboard.mappingSamples') }}
      <ElTag v-for="s in mapping.samples" :key="s" size="small" effect="plain">{{ s }}</ElTag>
    </div>
  </ElCard>
  <ElRow :gutter="20" justify="space-between">
    <ElCol :xl="12" :lg="12" :md="24" :sm="24" :xs="24">
      <ElCard shadow="hover" class="mb-20px">
        <template #header>
          <span>{{ t('dashboard.nodeInfo') }}</span>
        </template>
        <Table :columns="nodeColumns" :data="nodeData" stripe :border="false" :height="250" />
      </ElCard>
    </ElCol>
    <ElCol :xl="12" :lg="12" :md="24" :sm="24" :xs="24">
      <ElCard shadow="hover" class="mb-20px">
        <template #header>
          <span>{{ t('dashboard.taskInfo') }}</span>
        </template>
        <Table
          :columns="taskColums"
          :data="taskData"
          stripe
          :border="false"
          :height="250"
          :tooltip-options="{
            offset: 1,
            showArrow: false,
            effect: 'dark',
            enterable: false,
            showAfter: 0,
            popperOptions: {},
            popperClass: 'test',
            placement: 'bottom',
            hideAfter: 0,
            disabled: true
          }"
        />
      </ElCard>
    </ElCol>
    <ElCol :span="12">
      <ElCard shadow="hover" class="mb-25px">
        <template #header>
          <div>
            <span>{{ t('node.nodeUsageStatus') }}</span>
          </div>
        </template>
        <Table
          :columns="nodeUsageColumns"
          :data="nodeUsageData"
          :highlightCurrentRow="false"
          stripe
          :border="false"
          :height="600"
        />
      </ElCard>
    </ElCol>
    <ElCol :span="12">
      <ElCard shadow="hover" class="mb-25px">
        <template #header>
          <ElRow>
            <ElCol :span="12">
              <div>
                <span>{{ t('common.version') }}</span>
                <ElText
                  v-if="updateFlag"
                  type="danger"
                  size="small"
                  style="position: relative; left: 1rem"
                  >*{{ t('common.updatemsg') }}</ElText
                >
              </div>
            </ElCol>
            <!-- <ElCol :span="3" :offset="8" v-if="updateFlag">
              <ElPopconfirm title="Are you sure?" @confirm="updateSystem">
                <template #reference>
                  <ElButton color="#626aef">
                    {{ t('common.update') }}
                  </ElButton>
                </template>
              </ElPopconfirm>
            </ElCol> -->
          </ElRow>
        </template>
        <Table :columns="versionColumns" :data="versionData" stripe :border="false" :height="600" />
      </ElCard>
    </ElCol>
  </ElRow>
  <Dialog
    v-model="UpdatedialogVisible"
    :title="t('common.update')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    :maxHeight="430"
  >
    <ElText type="danger" size="small" style="position: relative; left: 1rem">{{
      t('localization.updateHelp')
    }}</ElText>
    <ElForm :model="form" label-width="120px" class="upload-form">
      <ElFormItem :label="t('localization.serverUrl')">
        <ElInput v-model="form.server" :placeholder="t('localization.serverUrl')" />
      </ElFormItem>
      <ElFormItem :label="t('localization.scanUrl')">
        <ElInput
          v-model="form.scan"
          placeholder="scan url(https://github.com/Autumn-27/ScopeSentry-Scan/releases/download/vx.x.x/ScopeSentry-Scan_linux_amd64_vx.x.x.zip)"
        />
      </ElFormItem>
      <ElFormItem>
        <ElButton type="primary" @click="handleSubmit">{{ t('common.submit') }}</ElButton>
      </ElFormItem>
    </ElForm>
  </Dialog>
  <Dialog
    v-model="keyDialogVisible"
    :title="t('plugin.key')"
    center
    width="30%"
    style="max-width: 400px; height: 200px"
  >
    <div class="flex flex-col gap-2">
      <el-tooltip class="item" effect="dark" :content="t('plugin.keyMsg')" placement="top">
        <ElInput v-model="pluginKey" />
      </el-tooltip>
      <BaseButton @click="savePluginKey" type="primary" class="w-full">{{
        t('common.ok')
      }}</BaseButton>
    </div>
  </Dialog>
</template>

<style scoped>
.trend-card :deep(.el-card__body) {
  padding: 12px 16px;
}
.trend-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}
.trend-title {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.trend-range {
  margin-left: auto;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.trend-body {
  display: flex;
  align-items: flex-end;
  gap: 14px;
}
.trend-col {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  cursor: default;
}
.trend-bars {
  display: flex;
  align-items: flex-end;
  gap: 3px;
  height: 48px;
}
.trend-fill {
  width: 10px;
  min-height: 2px;
  border-radius: 2px 2px 0 0;
}
.trend-fill.is-asset {
  background: var(--el-color-primary);
}
.trend-fill.is-vuln {
  background: var(--el-color-danger);
}
.trend-label {
  font-size: 11px;
  color: var(--el-text-color-secondary);
}
.server-health__row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.server-health__title {
  font-weight: 600;
  margin-right: 4px;
}

.header-container {
  display: flex;
  justify-content: center;
  align-items: center;
  height: 100%;
}
.tooltip-content {
  white-space: pre-line !important;
}
</style>
<style scoped>
.mapping-card .mapping-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; }
.mapping-card .mapping-title { font-weight: 600; }
.mapping-card .mapping-nums { display: flex; flex-wrap: wrap; gap: 18px; margin-top: 12px; color: var(--el-text-color-regular); font-size: 13px; }
.mapping-card .mapping-samples { margin-top: 10px; font-size: 12px; color: var(--el-text-color-secondary); display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
</style>
