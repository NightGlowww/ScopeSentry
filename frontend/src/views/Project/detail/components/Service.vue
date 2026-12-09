<script setup lang="tsx">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from '@/hooks/web/useI18n'
import { ElAlert, ElButton, ElDatePicker, ElInput, ElMessage, ElTag, ElText } from 'element-plus'
import { useTable } from '@/hooks/web/useTable'
import { Table, TableColumn } from '@/components/Table'
import { CrudSchema, useCrudSchemas } from '@/hooks/web/useCrudSchemas'
import { useRoute } from 'vue-router'
import { getProjectServiceDataApi } from '@/api/ProjectAggregation'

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
const serviceValue = ref('')
const domainValue = ref('')
const ipValue = ref('')
const portValue = ref('')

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
    field: 'index',
    label: t('tableDemo.index'),
    type: 'index',
    width: 60
  },
  {
    field: 'service',
    label: t('asset.service'),
    minWidth: 140,
    formatter: (row, __: TableColumn, serviceVal: string) => (
      <span style="display: inline-flex; align-items: center; gap: 6px">
        {serviceVal ? (
          <ElTag size="small" type="info" effect="light">
            {serviceVal}
          </ElTag>
        ) : (
          <span style="color: var(--el-text-color-placeholder)">—</span>
        )}
        {row.count ? <ElText type="info">({row.count})</ElText> : null}
      </span>
    )
  },
  {
    field: 'host',
    label: t('asset.domain'),
    minWidth: 220,
    formatter: (_row, _col: TableColumn, val: string) =>
      val ? (
        <span style="font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px">
          {val}
        </span>
      ) : (
        <span style="color: var(--el-text-color-placeholder)">—</span>
      )
  },
  {
    field: 'ip',
    label: t('asset.IP'),
    minWidth: 180,
    formatter: (_row, _col: TableColumn, val: string) =>
      val ? (
        <span style="font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px">
          {val}
        </span>
      ) : (
        <span style="color: var(--el-text-color-placeholder)">—</span>
      )
  },
  {
    field: 'port',
    label: t('asset.port'),
    width: 110,
    formatter: (_row, _col: TableColumn, val: string | number) =>
      val !== undefined && val !== '' ? (
        <ElTag
          size="small"
          effect="plain"
          style="font-family: ui-monospace, SFMono-Regular, Menlo, monospace"
        >
          {val}
        </ElTag>
      ) : (
        <span style="color: var(--el-text-color-placeholder)">—</span>
      )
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
      const res = await getProjectServiceDataApi('', filter, fq, {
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
const { getList } = tableMethods

function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}

const applyFilters = () => {
  fq.service_service = serviceValue.value.trim()
  fq.service_domain = domainValue.value.trim()
  fq.service_ip = ipValue.value.trim()
  fq.service_port = portValue.value.trim()
  currentPage.value = 1
  getList()
}

const resetFilters = () => {
  serviceValue.value = ''
  domainValue.value = ''
  ipValue.value = ''
  portValue.value = ''
  timeRange.value = null
  applyFilters()
}
</script>

<template>
  <div>
    <div class="detail-filter-bar">
      <div class="detail-filter-bar__fields">
        <ElInput
          v-model="serviceValue"
          size="small"
          clearable
          class="filter-w-sm"
          :placeholder="t('asset.service')"
          @keyup.enter="applyFilters"
          @clear="applyFilters"
        />
        <ElInput
          v-model="domainValue"
          size="small"
          clearable
          class="filter-w-md"
          :placeholder="t('asset.domain')"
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
        <ElInput
          v-model="portValue"
          size="small"
          clearable
          class="filter-w-xs"
          :placeholder="t('asset.port')"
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
.filter-w-xs {
  width: 100px;
}
.filter-w-sm {
  width: 130px;
}
.filter-w-ip {
  width: 145px;
}
.filter-w-md {
  width: 170px;
}
</style>
