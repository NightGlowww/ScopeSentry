<script setup lang="tsx">
import { useI18n } from '@/hooks/web/useI18n'
import { computed, reactive, ref } from 'vue'
import { onMounted } from 'vue'
import { useTable } from '@/hooks/web/useTable'
import {
  ElCard,
  ElRow,
  ElCol,
  ElInput,
  ElMessageBox,
  ElMessage,
  ElButton,
  ElDatePicker,
  ElAlert,
  ElText
} from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { CrudSchema, useCrudSchemas } from '@/hooks/web/useCrudSchemas'
import { useRoute } from 'vue-router'
import { getProjectSubdomainDataApi } from '@/api/ProjectAggregation'
import { delDataApi } from '@/api/asset'
const { t } = useI18n()
const { query } = useRoute()
onMounted(() => {
  setMaxHeight()
  window.addEventListener('resize', setMaxHeight)
})

const maxHeight = ref(0)

const setMaxHeight = () => {
  const screenHeight = window.innerHeight || document.documentElement.clientHeight
  maxHeight.value = screenHeight * 0.8
}

// 时间范围（可选）：后端按 time 字符串边界过滤，空值表示不限
const timeRange = ref<[string, string] | null>(null)
// 接口失败状态：接口 4xx/5xx 时不再只是"空表格"，而是明确提示
const loadError = ref(false)

const filter = reactive<{ [key: string]: any }>({})
filter.project = [query.id as string]
const filterChange = async (newFilters: any) => {
  Object.assign(filter, newFilters)
  getList()
}
const crudSchemas = reactive<CrudSchema[]>([
  {
    field: 'selection',
    type: 'selection',
    minWidth: 55
  },
  {
    field: 'index',
    label: t('tableDemo.index'),
    type: 'index',
    minWidth: 30
  },
  {
    field: 'host',
    label: t('subdomain.subdomainName'),
    minWidth: 200,
    formatter: (row, __: TableColumn, hostValue: string) => {
      if (!row.count) {
        return <ElText>{hostValue}</ElText>
      }
      return (
        <>
          <ElText>{hostValue}</ElText>
          <ElText type="info">({row.count})</ElText>
        </>
      )
    },
    slots: {
      header: () => {
        return (
          <div>
            <span>{t('subdomain.subdomainName')}</span>
            <ElInput
              v-model={hostValue.value}
              placeholder={t('common.search')}
              style="width: 200px; margin-left: 10px;"
              size="small"
              onChange={() => filterSearchChange('sub_host')}
            />
          </div>
        )
      }
    }
  },
  {
    field: 'type',
    label: t('subdomain.recordType'),
    minWidth: 200,
    columnKey: 'type',
    filters: [
      { text: 'A', value: 'A' },
      { text: 'NS', value: 'NS' },
      { text: 'CNAME', value: 'CNAME' },
      { text: 'PTR', value: 'PTR' },
      { text: 'TXT', value: 'TXT' },
      { text: 'SOA', value: 'SOA' }
    ]
  },
  {
    field: 'value',
    label: t('subdomain.recordValue'),
    minWidth: 250,
    // 后端保证 value / ip 恒为数组（null 已归一成 []），这里再做一层兜底
    formatter: (_: Recordable, __: TableColumn, RecordValue: string[]) => {
      let content = ''
      ;(RecordValue || []).forEach((item) => {
        content += `${item}\r\n`
      })
      return content
    },
    slots: {
      header: () => {
        return (
          <div>
            <span>{t('subdomain.recordValue')}</span>
            <ElInput
              v-model={valueValue.value}
              placeholder={t('common.search')}
              style="width: 200px; margin-left: 10px;"
              size="small"
              onChange={() => filterSearchChange('sub_value')}
            />
          </div>
        )
      }
    }
  },
  {
    field: 'ip',
    label: t('asset.IP'),
    minWidth: 150,
    formatter: (_: Recordable, __: TableColumn, IPValue: string[]) => {
      let content = ''
      ;(IPValue || []).forEach((item) => {
        content += `${item}\r\n`
      })
      return content
    },
    slots: {
      header: () => {
        return (
          <div>
            <span>IP</span>
            <ElInput
              v-model={ipValue.value}
              placeholder={t('common.search')}
              style="width: 180px; margin-left: 10px;"
              size="small"
              onChange={() => filterSearchChange('sub_ip')}
            />
          </div>
        )
      }
    }
  },
  {
    field: 'time',
    label: t('asset.time'),
    minWidth: 200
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
      // axios 拦截器已弹过一次后端错误文案，这里补一个页内可重试的空态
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

const hostValue = ref('')
const valueValue = ref('')
const ipValue = ref('')
const fq = reactive<{ [key: string]: any }>({})
const filterSearchChange = async (type: string) => {
  let value = ''
  if (type == 'sub_host') {
    value = hostValue.value
  }
  if (type == 'sub_value') {
    value = valueValue.value
  }
  if (type == 'sub_ip') {
    value = ipValue.value
  }
  fq[type] = value
  getList()
}
const search = () => {
  // 表头搜索/时间范围改动后回到第一页，避免停留在不存在的页码上
  currentPage.value = 1
  getList()
}
const ids = ref<string[]>([])
const delSelect = async () => {
  ElMessageBox.confirm(t('common.delMessage'), t('common.delWarning'), {
    confirmButtonText: 'OK',
    cancelButtonText: 'Cancel',
    type: 'warning'
  })
    .then(async () => {
      const elTableExpose = await getElTableExpose()
      const selectedRows = elTableExpose?.getSelectionRows() || []
      ids.value = selectedRows.map((row) => row.id)
      await delDataApi(ids.value, 'subdomain')
      getList()
    })
    .catch(() => {
      ElMessage({
        type: 'info',
        message: t('localization.deleteCanceled')
      })
    })
}
let deleteDisplay = ref(false)
const changeDeleteDisplay = async () => {
  const elTableExpose = await getElTableExpose()
  const selectedRows = elTableExpose?.getSelectionRows() || []
  ids.value = selectedRows.map((row) => row.id)
  if (ids.value.length != 0) {
    deleteDisplay.value = true
  } else {
    deleteDisplay.value = false
  }
}
</script>

<template>
  <ElRow>
    <ElCol>
      <ElCard style="height: min-content">
        <div class="aggregation-toolbar">
          <ElDatePicker
            v-model="timeRange"
            type="datetimerange"
            value-format="YYYY-MM-DD HH:mm:ss"
            :start-placeholder="t('export.timeRangeStart')"
            :end-placeholder="t('export.timeRangeEnd')"
            clearable
            @change="search"
          />
          <ElButton size="small" @click="search">{{ t('common.refresh') }}</ElButton>
          <ElButton v-if="deleteDisplay" @click="delSelect" type="danger" size="small">{{
            t('common.delete')
          }}</ElButton>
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
          :style="{
            fontFamily:
              '-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,Helvetica Neue,Arial,Noto Sans,sans-serif,Apple Color Emoji,Segoe UI Emoji,Segoe UI Symbol,Noto Color Emoji'
          }"
        />
      </ElCard>
    </ElCol>
  </ElRow>
</template>

<style lang="less" scoped>
.el-button {
  margin-top: 10px;
}
.aggregation-toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}
.aggregation-toolbar .el-button {
  margin-top: 0;
}
:deep(.el-table .cell.el-tooltip) {
  white-space: pre-line;
}
</style>
