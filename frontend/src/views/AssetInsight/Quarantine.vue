<script setup lang="tsx">
import { computed, reactive, ref } from 'vue'
import {
  ElButton,
  ElCol,
  ElInput,
  ElLink,
  ElMessage,
  ElMessageBox,
  ElOption,
  ElRow,
  ElSelect,
  ElTag
} from 'element-plus'
import { ContentWrap } from '@/components/ContentWrap'
import { Table, TableColumn } from '@/components/Table'
import { useTable } from '@/hooks/web/useTable'
import { useI18n } from '@/hooks/web/useI18n'
import { useIcon } from '@/hooks/web/useIcon'
import { listVulnQuarantineApi, triageVulnQuarantineApi } from '@/api/vulQuarantine'
import type { VulnQuarantineAction, VulnQuarantineRow } from '@/api/vulQuarantine/types'

// 漏洞隔离区：自动核验挡下的候选先落在这里，等人复核后再决定放回看板还是忽略。
// 这条链路此前只有写入方没有读入口——界面只能看到 quality-report 的一个总数，
// 既不知道是哪几条，也不能确认或否定，等于写进黑洞。
const { t } = useI18n()
const searchIcon = useIcon({ icon: 'iconoir:search' })

const keyword = ref('')
const reason = ref('')
const level = ref('')
// 默认只看「待复核」(1)：隔离区里历史记录大多是已经处理过的 3，混在一起看不出还剩多少活
const status = ref<number | ''>(1)

// 常见隔离原因：值必须与后端写入的字面量一致，否则筛不到
const reasonOptions = computed(() => [
  { value: 'evidence-unverified-20261124', label: t('vulQuarantine.reasonEvidence') },
  { value: 'jev: false_positive', label: t('vulQuarantine.reasonJev') },
  { value: 'no http block matcher satisfied', label: t('vulQuarantine.reasonMatcher') },
  { value: 'template excluded (NQ or unverifiable)', label: t('vulQuarantine.reasonTemplate') }
])

const levelOptions = computed(() => [
  { value: 'critical', label: t('vulQuarantine.levelCritical') },
  { value: 'high', label: t('vulQuarantine.levelHigh') },
  { value: 'medium', label: t('vulQuarantine.levelMedium') },
  { value: 'low', label: t('vulQuarantine.levelLow') },
  { value: 'info', label: t('vulQuarantine.levelInfo') }
])

const statusOptions = computed(() => [
  { value: 1, label: t('vulQuarantine.statusPending') },
  { value: 6, label: t('vulQuarantine.statusRejected') },
  { value: '', label: t('vulQuarantine.statusAll') }
])

const levelTagType = (value?: string) => {
  switch ((value || '').toLowerCase()) {
    case 'critical':
      return 'danger'
    case 'high':
      return 'warning'
    case 'medium':
      return 'primary'
    case 'low':
      return 'success'
    default:
      return 'info'
  }
}

const levelLabel = (value?: string) => {
  const hit = levelOptions.value.find((o) => o.value === (value || '').toLowerCase())
  return hit ? hit.label : value || '-'
}

const rowStatusLabel = (value: number) =>
  value === 6 ? t('vulQuarantine.statusRejected') : t('vulQuarantine.statusPending')

const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    const { currentPage, pageSize } = tableState
    const res = await listVulnQuarantineApi({
      keyword: keyword.value.trim(),
      reason: reason.value,
      level: level.value,
      status: status.value === '' ? undefined : Number(status.value),
      pageIndex: currentPage.value,
      pageSize: pageSize.value
    })
    return { list: res?.data?.list ?? [], total: res?.data?.total ?? 0 }
  }
})

const { loading, dataList, total, currentPage, pageSize, fetchError } = tableState
const listEmptyText = computed(() =>
  fetchError.value ? t('common.loadFailed') : t('common.noData')
)
const { getList } = tableMethods

const handleSearch = () => {
  // currentPage 变化时 useTable 会自己拉一次，已经在第一页时才手动拉，避免重复请求
  if (currentPage.value !== 1) {
    currentPage.value = 1
    return
  }
  getList()
}

const handleReset = () => {
  keyword.value = ''
  reason.value = ''
  level.value = ''
  status.value = 1
  handleSearch()
}

// 批量选中：85 条候选逐条点太慢，勾选后一次处置（后端单次上限 100）
const selected = ref<VulnQuarantineRow[]>([])
const batchLoading = ref(false)
const handleSelectionChange = (rows: VulnQuarantineRow[]) => {
  selected.value = rows || []
}
const batchTriage = async (action: VulnQuarantineAction) => {
  const ids = selected.value.map((r) => r.id).filter(Boolean)
  if (!ids.length) return
  const tipKey =
    action === 'confirm'
      ? 'vulQuarantine.batchConfirmTip'
      : action === 'reject'
        ? 'vulQuarantine.batchRejectTip'
        : 'vulQuarantine.batchReopenTip'
  try {
    await ElMessageBox.confirm(t(tipKey, { n: ids.length }), {
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      type: action === 'confirm' ? 'warning' : 'info'
    })
  } catch {
    return
  }
  batchLoading.value = true
  try {
    const data = (await triageVulnQuarantineApi({ ids, action }))?.data
    const changed = (data?.confirmed ?? 0) + (data?.rejected ?? 0) + (data?.reopened ?? 0)
    if (changed === 0) {
      ElMessage.warning(t('vulQuarantine.noop'))
    } else {
      ElMessage.success(t('vulQuarantine.batchDone', { n: changed }))
    }
    selected.value = []
    getList()
  } catch (e: any) {
    if (!e?.response) ElMessage.error(e?.message || t('vulQuarantine.triageFailed'))
  } finally {
    batchLoading.value = false
  }
}

// triage 是所有处置的统一出口：三个动作共用一套确认与回执处理，避免各写一遍。
const triage = async (row: VulnQuarantineRow, action: VulnQuarantineAction) => {
  const confirmKey =
    action === 'confirm'
      ? 'vulQuarantine.confirmTip'
      : action === 'reject'
        ? 'vulQuarantine.rejectTip'
        : 'vulQuarantine.reopenTip'
  try {
    await ElMessageBox.confirm(confirmKey ? t(confirmKey, { name: row.vulname || row.url }) : '', {
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      type: action === 'confirm' ? 'warning' : 'info'
    })
  } catch {
    return
  }
  try {
    const res = await triageVulnQuarantineApi({ ids: [row.id], action })
    const data = res?.data
    const changed = (data?.confirmed ?? 0) + (data?.rejected ?? 0) + (data?.reopened ?? 0)
    // 回执说改到几条，就报几条：
    // - 0 且 missing 非空 = 记录已不在隔离区（多半是并发点了两下），按「已处理」提示
    // - 0 且有 matched 说明只是状态本来就一样，提示「已经是该状态」
    if (changed === 0) {
      if ((data?.missing ?? []).length > 0) {
        ElMessage.warning(t('vulQuarantine.gone'))
      } else {
        ElMessage.warning(t('vulQuarantine.noop'))
      }
    } else {
      ElMessage.success(t('vulQuarantine.triageSuccess'))
    }
    getList()
  } catch (e: any) {
    if (!e?.response) ElMessage.error(e?.message || t('vulQuarantine.triageFailed'))
  }
}

const columns = reactive<TableColumn[]>([
  { field: 'selection', type: 'selection', width: 55 },
  { field: 'time', label: t('vulQuarantine.time'), width: 170 },
  {
    field: 'vulname',
    label: t('vulQuarantine.vulname'),
    minWidth: 240,
    formatter: (row: VulnQuarantineRow) => row.vulname || '-'
  },
  {
    field: 'level',
    label: t('vulQuarantine.level'),
    width: 110,
    formatter: (row: VulnQuarantineRow) => (
      <ElTag type={levelTagType(row.level) as any} effect="light">
        {levelLabel(row.level)}
      </ElTag>
    )
  },
  {
    field: 'url',
    label: t('vulQuarantine.url'),
    minWidth: 260,
    formatter: (row: VulnQuarantineRow) =>
      row.url ? (
        <ElLink type="primary" href={row.url} target="_blank">
          {row.url}
        </ElLink>
      ) : (
        '-'
      )
  },
  {
    field: 'reason',
    label: t('vulQuarantine.reason'),
    minWidth: 200,
    formatter: (row: VulnQuarantineRow) => <span title={row.reason}>{row.reason || '-'}</span>
  },
  { field: 'taskName', label: t('vulQuarantine.taskName'), minWidth: 200 },
  {
    field: 'status',
    label: t('vulQuarantine.status'),
    width: 110,
    formatter: (row: VulnQuarantineRow) => (
      <ElTag type={row.status === 6 ? 'info' : 'warning'} effect="plain">
        {rowStatusLabel(row.status)}
      </ElTag>
    )
  },
  {
    field: 'action',
    label: t('vulQuarantine.action'),
    width: 210,
    formatter: (row: VulnQuarantineRow) => (
      <div style="display:flex;gap:6px;flex-wrap:wrap">
        <ElButton size="small" type="success" plain onClick={() => triage(row, 'confirm')}>
          {t('vulQuarantine.confirm')}
        </ElButton>
        <ElButton size="small" type="danger" plain onClick={() => triage(row, 'reject')}>
          {t('vulQuarantine.reject')}
        </ElButton>
        <ElButton size="small" onClick={() => triage(row, 'reopen')}>
          {t('vulQuarantine.reopen')}
        </ElButton>
      </div>
    )
  }
])
</script>

<template>
  <ContentWrap>
    <ElRow :gutter="12" class="filter-row">
      <ElCol :span="5">
        <ElInput
          v-model="keyword"
          :placeholder="t('vulQuarantine.keywordPlaceholder')"
          clearable
          @keyup.enter="handleSearch"
          @clear="handleSearch"
        />
      </ElCol>
      <ElCol :span="4">
        <ElSelect v-model="reason" :placeholder="t('vulQuarantine.reason')" clearable @change="handleSearch">
          <ElOption v-for="opt in reasonOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
        </ElSelect>
      </ElCol>
      <ElCol :span="3">
        <ElSelect v-model="level" :placeholder="t('vulQuarantine.level')" clearable @change="handleSearch">
          <ElOption v-for="opt in levelOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
        </ElSelect>
      </ElCol>
      <ElCol :span="3">
        <ElSelect v-model="status" :placeholder="t('vulQuarantine.status')" @change="handleSearch">
          <ElOption v-for="opt in statusOptions" :key="String(opt.value)" :label="opt.label" :value="opt.value" />
        </ElSelect>
      </ElCol>
      <ElCol :span="6">
        <ElButton type="primary" :icon="searchIcon" @click="handleSearch">
          {{ t('common.search') }}
        </ElButton>
        <ElButton @click="handleReset">{{ t('common.reset') }}</ElButton>
      </ElCol>
    </ElRow>
    <ElRow v-if="selected.length" :gutter="12" class="filter-row">
      <ElCol :span="24">
        <span class="selected-hint">{{ t('vulQuarantine.selectedCount', { n: selected.length }) }}</span>
        <ElButton
          type="success"
          plain
          :loading="batchLoading"
          @click="batchTriage('confirm')"
        >
          {{ t('vulQuarantine.batchConfirm') }}
        </ElButton>
        <ElButton type="danger" plain :loading="batchLoading" @click="batchTriage('reject')">
          {{ t('vulQuarantine.batchReject') }}
        </ElButton>
        <ElButton :loading="batchLoading" @click="batchTriage('reopen')">
          {{ t('vulQuarantine.batchReopen') }}
        </ElButton>
      </ElCol>
    </ElRow>
    <Table
      :empty-text="listEmptyText"
      v-model:pageSize="pageSize"
      v-model:currentPage="currentPage"
      :columns="columns"
      :data="dataList"
      stripe
      :border="true"
      :loading="loading"
      :resizable="true"
      :pagination="{ total, pageSizes: [10, 20, 50, 100, 200] }"
      @register="tableRegister"
      @selection-change="handleSelectionChange"
    />
  </ContentWrap>
</template>
<style scoped>
.filter-row {
  margin-bottom: 12px;
}
.selected-hint {
  margin-right: 12px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
</style>
