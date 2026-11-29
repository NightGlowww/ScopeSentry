<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  ElAlert,
  ElButton,
  ElCard,
  ElCol,
  ElRow,
  ElTable,
  ElTableColumn,
  ElTag,
  ElDescriptions,
  ElDescriptionsItem,
  ElMessage
} from 'element-plus'
import { ContentWrap } from '@/components/ContentWrap'
import { useI18n } from '@/hooks/web/useI18n'
import { getConsoleInfoApi, type ConsoleInfo } from '@/api/dashboard'
import request from '@/axios'
import { useVisibleInterval } from '@/hooks/web/useVisibleInterval'
import { useSingleTabLeader } from '@/hooks/web/useSingleTabLeader'

const { t } = useI18n('systemStatus')

const info = ref<ConsoleInfo | null>(null)
const loading = ref(false)
const error = ref('')

// 配置自检：把 /api/system/config-check 的结论搬到界面上。
// 此前这个接口只有 API、没有页面 —— 「配了模板但没勾 nuclei 插件」这类问题
// 只能靠 curl 才发现，看板上只表现为「没有新漏洞」。
type CheckItem = { name: string; ok: boolean; detail: string }
const checks = ref<CheckItem[]>([])
const checksOk = ref(true)
const checksLoading = ref(false)
const checksError = ref('')
// 自检项的中文/英文标签：后端返回的是稳定英文键，未知键回落原样显示
const CHECK_LABEL_KEYS: Record<string, string> = {
  templates: 'checkItemTemplates',
  subfinder_providers: 'checkItemSubfinder',
  github_monitor: 'checkItemGithub',
  nodes: 'checkItemNodes',
  llm: 'checkItemLlm',
  vuln_scan: 'checkItemVulnScan',
  mcp_keys: 'checkItemMcpKeys',
  backups: 'checkItemBackups',
  scheduled_jobs: 'checkItemScheduled',
  dict_refs: 'checkItemDictRefs'
}
const checkLabel = (name: string) => {
  const key = CHECK_LABEL_KEYS[name]
  return key ? t(key) : name
}
// 测绘效率：把「现在快不快」变成数字。口径是 creatTime→endTime 的墙钟（含排队），
// 也就是用户实际等待的时长；纯扫描时长会显得比体感乐观。
type Throughput = {
  finished24h: number
  failed24h: number
  medianMinutes: number
  p90Minutes: number
  tasksPerHour: number
  assets24h: number
  subdomains24h: number
  sampled: number
  stragglers24h: number
}
type Uniqueness = {
  subdomainTotal: number
  duplicateGroups: number
  duplicateExtra: number
  duplicatePct: number
}
const uniq = ref<Uniqueness | null>(null)
const thr = ref<Throughput | null>(null)
const thrLoading = ref(false)
const loadThroughput = async () => {
  thrLoading.value = true
  try {
    const res: any = await request.get({ url: '/api/system/quality-report' })
    thr.value = (res?.data?.throughput || null) as Throughput | null
    uniq.value = (res?.data?.uniqueness || null) as Uniqueness | null
  } catch {
    thr.value = null
    uniq.value = null
  } finally {
    thrLoading.value = false
  }
}

const loadChecks = async () => {
  checksLoading.value = true
  try {
    const res: any = await request.get({ url: '/api/system/config-check' })
    const d = res?.data || {}
    checks.value = (d.items || []) as CheckItem[]
    checksOk.value = !!d.ok
    checksError.value = ''
  } catch (e: any) {
    checksError.value = e?.message || t('checkLoadFailed')
  } finally {
    checksLoading.value = false
  }
}

const load = async () => {
  loading.value = true
  try {
    const res = await getConsoleInfoApi()
    info.value = res.data
    error.value = ''
  } catch (e: any) {
    error.value = e?.message || t('loadFailed')
  } finally {
    loading.value = false
  }
}

// 存储占用：解释「库为什么这么大、备份为什么这么久」。
// 2026-11-28 实测 SensitiveBody 18.3GB / 1.9 万条，其余集合加起来不到 1GB。
type StorageCol = { name: string; bytes: number; docs: number }
const storage = ref<{ total: number; collections: StorageCol[]; collectedAt: string } | null>(null)
// 瘦身试算（dry-run，limit=0 = 一次聚合统计全量；实测 18.8k 条约 26 秒）
const slimLoading = ref(false)
const slimResult = ref<{ wouldTrim: number; reclaimBytes: number; durationMs: number } | null>(null)
const estimateSlim = async () => {
  slimLoading.value = true
  try {
    const res: any = await request.post({
      url: '/api/system/storage/slim',
      data: { collection: 'SensitiveBody', limit: 0 }
    })
    const d = res?.data
    if (d) {
      slimResult.value = {
        wouldTrim: Number(d.wouldTrim || 0),
        reclaimBytes: Number(d.reclaimBytes || 0),
        durationMs: Number(d.durationMs || 0)
      }
    }
  } catch (e: any) {
    ElMessage.error(e?.message || t('common.operateFailed'))
  } finally {
    slimLoading.value = false
  }
}
const loadStorage = async () => {
  try {
    const res: any = await request.get({ url: '/api/system/storage' })
    storage.value = res?.data || null
  } catch {
    storage.value = null
  }
}
const mb = (bytes: number) => {
  const v = Number(bytes) || 0
  if (v >= 1024 ** 3) return (v / 1024 ** 3).toFixed(2) + ' GB'
  if (v >= 1024 ** 2) return (v / 1024 ** 2).toFixed(1) + ' MB'
  return (v / 1024).toFixed(0) + ' KB'
}
const topShare = (col: any) => {
  const total = Number(storage.value?.total) || 0
  if (!total) return ''
  return ((Number(col.bytes) / total) * 100).toFixed(1) + '%'
}

const depTag = (dep?: { connected: boolean; latencyMs: number; error?: string }) => {
  if (!dep) return { type: 'info' as const, text: '-' }
  if (!dep.connected)
    return { type: 'danger' as const, text: t('depDisconnected', { error: dep.error || '' }) }
  return { type: 'success' as const, text: t('depOk', { latency: dep.latencyMs.toFixed(1) }) }
}

onMounted(() => {
  load()
  loadChecks()
  loadThroughput()
  loadStorage()
  const { isLeader: statusLeader } = useSingleTabLeader('system-status')
  useVisibleInterval(() => {
    if (!statusLeader.value) return
    load()
  }, 15000)
})
</script>

<template>
  <ContentWrap>
    <ElRow :gutter="12" class="mb-12px">
      <ElCol :span="18">
        <span class="hint"
          >{{ t('autoRefreshHint')
          }}{{ info ? t('collectedAtSuffix', { at: info.collectedAt }) : '' }}</span
        >
        <span v-if="error" class="err">{{ error }}</span>
      </ElCol>
      <ElCol :span="6" style="text-align: right">
        <ElButton type="primary" :loading="loading" @click="load">{{ t('refresh') }}</ElButton>
      </ElCol>
    </ElRow>

    <ElCard shadow="never" class="mb-12px">
      <template #header>
        <div class="check-header">
          <span>{{ t('checkTitle') }}</span>
          <ElTag :type="checksOk ? 'success' : 'danger'" effect="light">
            {{ checksOk ? t('checkPass') : t('checkFail') }}
          </ElTag>
          <ElButton size="small" :loading="checksLoading" @click="loadChecks">
            {{ t('refresh') }}
          </ElButton>
        </div>
      </template>
      <div v-if="checksError" class="err">{{ checksError }}</div>
      <div v-for="item in checks" :key="item.name" class="check-row">
        <ElTag :type="item.ok ? 'success' : 'warning'" effect="plain" size="small">
          {{ item.ok ? t('checkPass') : t('checkFail') }}
        </ElTag>
        <span class="check-name">{{ checkLabel(item.name) }}</span>
        <span class="check-detail" :title="item.detail">{{ item.detail }}</span>
      </div>
    </ElCard>

    <ElCard shadow="never" class="mb-12px">
      <template #header>
        <div class="check-header">
          <span>{{ t('thrTitle') }}</span>
          <ElButton size="small" :loading="thrLoading" @click="loadThroughput">
            {{ t('refresh') }}
          </ElButton>
        </div>
      </template>
      <ElRow v-if="thr" :gutter="12">
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrFinished') }}</div>
          <div class="stat-value">{{ thr.finished24h }} / {{ thr.failed24h }}</div>
        </ElCol>
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrMedian') }}</div>
          <div class="stat-value">{{ thr.medianMinutes }} {{ t('thrMinutes') }}</div>
        </ElCol>
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrP90') }}</div>
          <div class="stat-value">{{ thr.p90Minutes }} {{ t('thrMinutes') }}</div>
        </ElCol>
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrPerHour') }}</div>
          <div class="stat-value">{{ thr.tasksPerHour }}</div>
        </ElCol>
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrAssets') }}</div>
          <div class="stat-value">{{ thr.assets24h }}</div>
        </ElCol>
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrSubs') }}</div>
          <div class="stat-value">{{ thr.subdomains24h }}</div>
        </ElCol>
        <ElCol :span="4">
          <div class="stat-label">{{ t('thrStragglers') }}</div>
          <div class="stat-value">{{ thr.stragglers24h }}</div>
        </ElCol>
      </ElRow>
      <div v-else class="hint">{{ t('thrEmpty') }}</div>
      <div v-if="uniq" class="uniq-line">
        <span class="stat-label">{{ t('uniqTitle') }}</span>
        <span class="uniq-value">
          {{ t('uniqDetail', { total: uniq.subdomainTotal, extra: uniq.duplicateExtra, pct: uniq.duplicatePct }) }}
        </span>
      </div>
    </ElCard>

    <ElRow :gutter="12" class="mb-12px">
      <ElCol :span="6">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('serviceVersion') }}</div>
          <div class="stat-value">{{ info?.version || '-' }}</div>
        </ElCard>
      </ElCol>
      <ElCol :span="6">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('uptime') }}</div>
          <div class="stat-value">{{ info?.uptimeHuman || '-' }}</div>
        </ElCard>
      </ElCol>
      <ElCol :span="6">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('nodes') }}</div>
          <div class="stat-value">{{ info ? info.nodeOnline + ' / ' + info.nodeCount : '-' }}</div>
        </ElCard>
      </ElCol>
      <ElCol :span="6">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('tasks') }}</div>
          <div class="stat-value">{{ info ? info.taskRunning + ' / ' + info.taskCount : '-' }}</div>
        </ElCard>
      </ElCol>
    </ElRow>

    <ElRow :gutter="12" class="mb-12px" v-if="info && info.hostStats">
      <ElCol :span="8">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('diskFree') }}</div>
          <div class="stat-value">{{ info.hostStats.diskFreePercent.toFixed(1) }}%</div>
          <div class="hint">
            {{ (info.hostStats.diskFreeBytes / 1024 / 1024 / 1024).toFixed(1) }} GB /
            {{ (info.hostStats.diskTotalBytes / 1024 / 1024 / 1024).toFixed(1) }} GB
          </div>
        </ElCard>
      </ElCol>
      <ElCol :span="8">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('load1m') }}</div>
          <div class="stat-value">{{
            info.hostStats.load1 >= 0 ? info.hostStats.load1.toFixed(2) : '-'
          }}</div>
          <div class="hint">{{ t('cpuCores', { cpus: info.hostStats.cpus }) }}</div>
        </ElCard>
      </ElCol>
      <ElCol :span="8">
        <ElCard shadow="never">
          <div class="stat-label">{{ t('memAvailable') }}</div>
          <div class="stat-value">
            {{
              info.hostStats.memAvailablePercent >= 0
                ? info.hostStats.memAvailablePercent.toFixed(1) + '%'
                : '-'
            }}
          </div>
          <div class="hint">{{ t('memWarn') }}</div>
        </ElCard>
      </ElCol>
    </ElRow>
    <ElAlert
      v-if="info && info.hostWarnings && info.hostWarnings.length"
      type="warning"
      :closable="false"
      show-icon
      class="mb-12px"
      :title="t('hostWarning', { list: info.hostWarnings.join(', ') })"
    />
    <ElCard shadow="never">
      <template #header
        ><span>{{ t('runInfo') }}</span></template
      >
      <ElDescriptions :column="2" border>
        <ElDescriptionsItem :label="t('startTime')">{{
          info?.startTime || '-'
        }}</ElDescriptionsItem>
        <ElDescriptionsItem :label="t('timezone')">{{ info?.timezone || '-' }}</ElDescriptionsItem>
        <ElDescriptionsItem label="MongoDB">
          <ElTag :type="depTag(info?.mongo).type" effect="light">{{
            depTag(info?.mongo).text
          }}</ElTag>
        </ElDescriptionsItem>
        <ElDescriptionsItem label="Redis">
          <ElTag :type="depTag(info?.redis).type" effect="light">{{
            depTag(info?.redis).text
          }}</ElTag>
        </ElDescriptionsItem>
        <ElDescriptionsItem :label="t('uptimeSeconds')">{{
          info?.uptimeSeconds ?? '-'
        }}</ElDescriptionsItem>
        <ElDescriptionsItem :label="t('collectedTime')">{{
          info?.collectedAt || '-'
        }}</ElDescriptionsItem>
      </ElDescriptions>
    </ElCard>

    <ElCard shadow="never" class="mt-12px">
      <template #header>
        <span>{{ t('storageUsage') }}</span>
        <span v-if="storage" class="hint" style="margin-left: 8px">
          {{ t('storageSummary', { total: mb(storage.total) }) }}
        </span>
        <!-- 大字段瘦身只做「试算」：真跑是不可逆操作，留在接口层 + confirm 门禁，
             不放进页面按钮里，避免误点。 -->
        <ElButton
          class="slim-btn"
          size="small"
          :loading="slimLoading"
          :title="t('slimHint')"
          @click="estimateSlim"
        >
          {{ t('slimEstimate') }}
        </ElButton>
      </template>
      <ElTable v-if="storage?.collections?.length" :data="storage.collections" size="small">
        <ElTableColumn prop="name" :label="t('colCollection')" min-width="180" />
        <ElTableColumn :label="t('colUsage')" width="120">
          <template #default="{ row }">{{ mb(row.bytes) }}</template>
        </ElTableColumn>
        <ElTableColumn :label="t('colShare')" width="90">
          <template #default="{ row }">{{ topShare(row) }}</template>
        </ElTableColumn>
        <ElTableColumn prop="docs" :label="t('colDocs')" width="120" />
      </ElTable>
      <div v-if="slimResult" class="hint slim-result">
        {{
          t('slimResult', {
            n: slimResult.wouldTrim,
            reclaim: mb(slimResult.reclaimBytes),
            seconds: (slimResult.durationMs / 1000).toFixed(1)
          })
        }}
      </div>
      <div v-else class="hint">{{ t('noData') }}</div>
    </ElCard>
  </ContentWrap>
</template>

<style scoped>
.slim-btn {
  float: right;
}
.slim-result {
  margin-top: 8px;
}
.mb-12px {
  margin-bottom: 12px;
}
.mt-12px {
  margin-top: 12px;
}
.stat-label {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  margin-bottom: 6px;
}
.stat-value {
  font-size: 22px;
  font-weight: 600;
}
.hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.err {
  margin-left: 12px;
  color: var(--el-color-danger);
  font-size: 12px;
}
.check-header {
  display: flex;
  align-items: center;
  gap: 10px;
}
.check-row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 4px 0;
  border-bottom: 1px dashed var(--el-border-color-lighter);
}
.check-row:last-child {
  border-bottom: none;
}
.check-name {
  min-width: 150px;
  font-weight: 500;
}
.check-detail {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  word-break: break-all;
}
</style>