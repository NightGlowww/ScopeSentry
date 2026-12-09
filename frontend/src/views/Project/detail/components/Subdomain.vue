<script setup lang="tsx">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from '@/hooks/web/useI18n'
import {
  ElAlert,
  ElButton,
  ElDatePicker,
  ElInput,
  ElMessage,
  ElMessageBox,
  ElOption,
  ElSelect,
  ElTag,
  ElText
} from 'element-plus'
import { useTable } from '@/hooks/web/useTable'
import { Table, TableColumn } from '@/components/Table'
import { CrudSchema, useCrudSchemas } from '@/hooks/web/useCrudSchemas'
import { useRoute } from 'vue-router'
import { getProjectSubdomainDataApi } from '@/api/ProjectAggregation'
import { delDataApi } from '@/api/asset'

const { t } = useI18n()
const { query } = useRoute()

const maxHeight = ref(560)
const setMaxHeight = () => {
  const screenHeight = window.innerHeight || document.documentElement.clientHeight
  maxHeight.value = Math.max(360, Math.round(screenHeight * 0.65))
}
onMounted(() => {
  setMaxHeight()
  window.addEventListener('resize', setMaxHeight)
})
onBeforeUnmount(() => {
  window.removeEventListener('resize', setMaxHeight)
})

const timeRange = ref<[string, string] | null>(null)
const loadError = ref(false)
const hostValue = ref('')
const recordType = ref('')
const valueValue = ref('')
const ipValue = ref('')

const recordTypes = ['A', 'CNAME', 'NS', 'TXT', 'SOA', 'PTR']
const recordTypeTag = (tp?: string): any => {
  const map: Record<string, string> = {
    A: 'primary',
    CNAME: 'success',
    TXT: 'warning',
    NS: 'info',
    SOA: 'info',
    PTR: 'info'
  }
  return map[String(tp || '').toUpperCase()] ?? 'info'
}

const filter = reactive<{ [key: string]: any }>({
  project: [query.id as string]
})
const fq = reactive<{ [key: string]: any }>({})

const filterChange = async (newFilters: any) => {
  Object.assign(filter, newFilters)
  getList()
}

const crudSchemas = reactive<CrudSchema[]>([
  {
    field: 'selection',
    type: 'selection',
    width: 48
  },
  {
    field: 'index',
    label: t('tableDemo.index'),
    type: 'index',
    width: 60
  },
  {
    field: 'host',
    label: t('subdomain.subdomainName'),
    minWidth: 230,
    formatter: (row, __: TableColumn, hostVal: string) => (
      <span style="font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px">
        <ElText>{hostVal}</ElText>
        {row.count ? <ElText type="info"> ({row.count})</ElText> : null}
      </span>
    )
  },
  {
    field: 'type',
    label: t('subdomain.recordType'),
    width: 105,
    columnKey: 'type',
    formatter: (_row: any, _col: TableColumn, val: string) =>
      val ? (
        <ElTag size="small" effect="light" type={recordTypeTag(val)}>
          {val}
        </ElTag>
      ) : (
        <span style="color: var(--el-text-color-placeholder)">—</span>
      )
  },
  {
    field: 'value',
    label: t('subdomain.recordValue'),
    minWidth: 220,
    formatter: (_: Recordable, __: TableColumn, recordVal: string[]) => {
      const list = (recordVal || []).filter(Boolean)
      if (!list.length) {
        return <span style="color: var(--el-text-color-placeholder)">—</span>
      }
      return (
        <span style="font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px; white-space: pre-line">
          {list.join('\n')}
        </span>
      )
    }
  },
  {
    field: 'ip',
    label: t('asset.IP'),
    minWidth: 160,
    formatter: (_: Recordable, __: TableColumn, ipVal: string[]) => {
      const list = (ipVal || []).filter(Boolean)
      if (!list.length) {
        return <span style="color: var(--el-text-color-placeholder)">—</span>
      }
      return (
        <span style="font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px; white-space: pre-line">
          {list.join('\n')}
        </span>
      )
    }
  },
  {
    field: 'time',
    label: t('asset.time'),
    width: 175
  }
])

const { allSchemas } = useCrudSchemas(crudSchemas)
const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    try {
      const res = await getProjectSubdomainDataApi('', filter, fq, {
        pageIndex: tableState.currentPage.value,
        pageSize: tableState.pageSize.value,
        startTime: timeRange.value?.[0],
        endTime: timeRange.value?.[1]
      })
      loadError.value = false
      return {
        list: res.data?.list || [],
        total: res.data?.total || 0
      }
    } catch (error) {
      loadError.value = true
      ElMessage.error(t('localization.requestFailed'))
      return { list: [], total: 0 }
    }
  },
  immediate: true
})
const { loading, dataList, currentPage, pageSize, total, fetchError } = tableState
const listEmptyText = computed(() =>
  fetchError.value ? t('common.loadFailed') : t('common.noData')
)
const { getList, getElTableExpose } = tableMethods

function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}

const applyFilters = () => {
  fq.sub_host = hostValue.value.trim()
  fq.sub_value = valueValue.value.trim()
  fq.sub_ip = ipValue.value.trim()
  filter.type = recordType.value ? [recordType.value] : []
  currentPage.value = 1
  getList()
}

const resetFilters = () => {
  hostValue.value = ''
  recordType.value = ''
  valueValue.value = ''
  ipValue.value = ''
  timeRange.value = null
  applyFilters()
}

const ids = ref<string[]>([])
const deleteDisplay = ref(false)
const changeDeleteDisplay = async () => {
  const elTableExpose = await getElTableExpose()
  const selectedRows = elTableExpose?.getSelectionRows() || []
  ids.value = selectedRows.map((row) => row.id)
  deleteDisplay.value = ids.value.length > 0
}

const delSelect = async () => {
  ElMessageBox.confirm(t('common.delMessage'), t('common.delWarning'), {
    confirmButtonText: t('common.ok'),
    cancelButtonText: t('common.cancel'),
    type: 'warning'
  })
    .then(async () => {
      const elTableExpose = await getElTableExpose()
      const selectedRows = elTableExpose?.getSelectionRows() || []
      ids.value = selectedRows.map((row) => row.id)
      await delDataApi(ids.value, 'subdomain')
      deleteDisplay.value = false
      getList()
    })
    .catch(() => {
      ElMessage({
        type: 'info',
        message: t('localization.deleteCanceled')
      })
    })
}
</script>

<template>
  <div>
    <div class="detail-filter-bar">
      <div class="detail-filter-bar__fields">
        <ElInput
          v-model="hostValue"
          size="small"
          clearable
          class="filter-w-md"
          :placeholder="t('subdomain.subdomainName')"
          @keyup.enter="applyFilters"
          @clear="applyFilters"
        />
        <ElSelect
          v-model="recordType"
          size="small"
          clearable
          class="filter-w-sm"
          :placeholder="t('subdomain.recordType')"
          @change="applyFilters"
        >
          <ElOption v-for="rt in recordTypes" :key="rt" :label="rt" :value="rt" />
        </ElSelect>
        <ElInput
          v-model="valueValue"
          size="small"
          clearable
          class="filter-w-md"
          :placeholder="t('subdomain.recordValue')"
          @keyup.enter="applyFilters"
          @clear="applyFilters"
        />
        <ElInput
          v-model="ipValue"
          size="small"
          clearable
          class="filter-w-ip"
          :placeholder="t('asset.IP')"
          @keyup.enter="applyFilters"
          @clear="applyFilters"
        />
        <ElDatePicker
          v-model="timeRange"
          size="small"
          type="datetimerange"
          value-format="YYYY-MM-DD HH:mm:ss"
          :start-placeholder="t('export.timeRangeStart')"
          :end-placeholder="t('export.timeRangeEnd')"
          clearable
          style="width: 280px; flex: 0 0 280px"
          @change="applyFilters"
        />
      </div>
      <div class="detail-filter-bar__actions">
        <ElButton size="small" type="primary" @click="applyFilters">{{
          t('common.search')
        }}</ElButton>
        <ElButton size="small" @click="resetFilters">{{ t('common.reset') }}</ElButton>
        <ElButton size="small" @click="getList">{{ t('common.refresh') }}</ElButton>
        <ElButton v-if="deleteDisplay" @click="delSelect" type="danger" size="small">
          {{ t('project.deleteSelectedCount', { n: ids.length }) }}
        </ElButton>
      </div>
    </div>

    <ElAlert
      v-if="loadError"
      class="mb-10px"
      type="error"
      :title="t('localization.requestFailed')"
      :closable="false"
      show-icon
    />

    <Table
      v-model:currentPage="currentPage"
      v-model:pageSize="pageSize"
      :columns="allSchemas.tableColumns"
      :data="dataList"
      stripe
      :max-height="maxHeight"
      :border="true"
      :loading="loading"
      :empty-text="listEmptyText"
      :pagination="{ total, pageSizes: [20, 50, 100] }"
      @selection-change="changeDeleteDisplay"
      rowKey="id"
      :resizable="true"
      @register="tableRegister"
      @filter-change="filterChange"
      :headerCellStyle="tableHeaderColor"
    />
  </div>
</template>

<style scoped>
.detail-filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.detail-filter-bar__fields {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}
.detail-filter-bar__actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}
.filter-w-sm {
  width: 115px;
}
.filter-w-ip {
  width: 140px;
}
.filter-w-md {
  width: 165px;
}
</style>
