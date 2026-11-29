<script setup lang="tsx">
import { ContentWrap } from '@/components/ContentWrap'
import { useI18n } from '@/hooks/web/useI18n'
import { computed, ref, reactive, onMounted, h } from 'vue'
import {
  ElButton,
  ElCol,
  ElInput,
  ElRow,
  ElText,
  ElMessageBox,
  ElDrawer,
  ElTooltip
} from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { useTable } from '@/hooks/web/useTable'
import { useIcon } from '@/hooks/web/useIcon'
import { deleteTemplateDetailApi, getTemplateDataApi } from '@/api/task'
import { BaseButton } from '@/components/Button'
import DetailTemplate from './components/DetailTemplate.vue'
const searchicon = useIcon({ icon: 'iconoir:search' })
const { t } = useI18n()
const search = ref('')
const handleSearch = () => {
  // 搜索等于换结果集：不回第 1 页的话，停在第 N 页搜一个小结果会看到空表（2026-11-27）
  if (currentPage.value !== 1) {
    currentPage.value = 1
    return
  }
  getList()
}
const taskColums = reactive<TableColumn[]>([
  {
    field: 'selection',
    type: 'selection',
    minWidth: 55
  },
  {
    field: 'name',
    label: t('task.templateName')
  },
  // 模板 ID 是 24 位 ObjectID：整列展示只占宽度，缩成 8 位 + 悬停看全值（2026-11-27）
  {
    field: 'id',
    label: 'ID',
    minWidth: 120,
    formatter: (row: any) => {
      const id = String(row?.id || '')
      if (!id) return '-'
      const short = id.length > 10 ? id.slice(0, 8) + '…' : id
      return h(ElTooltip, { content: id, placement: 'top', effect: 'light' }, () =>
        h(
          'span',
          {
            style:
              'font-family: ui-monospace, Menlo, monospace; font-size: 12px; color: var(--el-text-color-secondary)'
          },
          short
        )
      )
    }
  },
  {
    field: 'action',
    label: t('tableDemo.action'),
    formatter: (row, __: TableColumn, _: number) => {
      return (
        <>
          <BaseButton type="success" onClick={() => editTemplate(row.id)}>
            {t('common.edit')}
          </BaseButton>
          <BaseButton type="danger" onClick={() => confirmDelete(row)}>
            {t('common.delete')}
          </BaseButton>
        </>
      )
    }
  }
])

const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    const { currentPage, pageSize } = tableState
    const res = await getTemplateDataApi(search.value, currentPage.value, pageSize.value)
    return {
      list: res.data.list,
      total: res.data.total
    }
  },
  immediate: true
})
const { loading, dataList, total, currentPage, pageSize, fetchError } = tableState
const listEmptyText = computed(() =>
  fetchError.value ? t('common.loadFailed') : t('common.noData')
)
pageSize.value = 20
const { getList, getElTableExpose } = tableMethods
function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}
const dialogVisible = ref(false)

let DialogTitle = t('task.addTemplate')
const closeDialog = () => {
  dialogVisible.value = false
}
// 确认框要说清「删什么、几个」：原来一律用「是否删除所选中数据？」，
// 点单行删除时既没说是哪个模板，也根本没「选中」这回事（2026-11-27）
const confirmDeleteSelect = async () => {
  const n = tableSelectedCount.value
  ElMessageBox({
    showCancelButton: true,
    cancelButtonText: t('common.cancel'),
    message: t('task.deleteSelectedTemplates', { n }),
    title: t('common.delete'),
    draggable: true
  }).then(async () => {
    await delSelect()
  })
}

const confirmDelete = async (data: any) => {
  ElMessageBox({
    showCancelButton: true,
    cancelButtonText: t('common.cancel'),
    message: t('task.deleteTemplateOne', { name: data?.name || data?.id || '' }),
    title: t('common.delete'),
    draggable: true
  }).then(async () => {
    await del(data)
  })
}
const delLoading = ref(false)
// 未勾选模板时，批量删除禁用
const tableSelectedCount = ref(0)
const handleTableSelectionChange = (rows: unknown[]) => {
  tableSelectedCount.value = rows?.length ?? 0
}
const del = async (data) => {
  delLoading.value = true
  try {
    const res = await deleteTemplateDetailApi([data.id])
    console.log('Data deleted successfully:', res)
    delLoading.value = false
    getList()
  } catch (error) {
    console.error('Error deleting data:', error)
    delLoading.value = false
    getList()
  }
}
const ids = ref<string[]>([])
const delSelect = async () => {
  const elTableExpose = await getElTableExpose()
  const selectedRows = elTableExpose?.getSelectionRows() || []
  ids.value = selectedRows.map((row) => row.id)
  delLoading.value = true
  try {
    const res = await deleteTemplateDetailApi(ids.value)
    console.log('Data deleted successfully:', res)
    delLoading.value = false
    getList()
  } catch (error) {
    console.error('Error deleting data:', error)
    delLoading.value = false
    getList()
  }
}

onMounted(() => {
  setMaxHeight()
  window.addEventListener('resize', setMaxHeight)
})
const maxHeight = ref(0)

const setMaxHeight = () => {
  const screenHeight = window.innerHeight || document.documentElement.clientHeight
  maxHeight.value = screenHeight * 0.8
}
const addTemplate = async () => {
  templateId.value = ''
  DialogTitle = t('task.addTemplate')
  dialogVisible.value = true
}

const templateId = ref('')
const editTemplate = async (data) => {
  templateId.value = data
  DialogTitle = t('task.editTemplate')
  dialogVisible.value = true
}
</script>

<template>
  <ContentWrap>
    <ElRow>
      <ElCol :span="1">
        <ElText class="mx-1" style="position: relative; top: 8px">
          {{ t('task.templateName') }}:
        </ElText>
      </ElCol>
      <ElCol :span="5">
        <ElInput v-model="search" :placeholder="t('common.inputText')" style="height: 36px" />
      </ElCol>
      <ElCol :span="5" style="position: relative; left: 16px">
        <ElButton type="primary" :icon="searchicon" @click="handleSearch">{{
          t('common.search')
        }}</ElButton>
      </ElCol>
    </ElRow>
    <ElRow>
      <ElCol style="position: relative; top: 16px">
        <div class="mb-10px">
          <BaseButton type="primary" @click="addTemplate">{{ t('task.addTemplate') }}</BaseButton>
          <BaseButton
            type="danger"
            :loading="delLoading"
            :disabled="tableSelectedCount === 0"
            @click="confirmDeleteSelect"
          >
            {{ t('task.deleteTemplate') }}
          </BaseButton>
        </div>
      </ElCol>
    </ElRow>
    <div style="position: relative; top: 12px">
      <Table
        :empty-text="listEmptyText"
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
        v-model:pageSize="pageSize"
        v-model:currentPage="currentPage"
        :columns="taskColums"
        :data="dataList"
        stripe
        :border="true"
        :loading="loading"
        :max-height="maxHeight"
        :resizable="true"
        :pagination="{
          total: total,
          pageSizes: [20, 30, 50, 100, 200, 500, 1000]
        }"
        @selection-change="handleTableSelectionChange"
        @register="tableRegister"
        :headerCellStyle="tableHeaderColor"
        :style="{
          fontFamily:
            '-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,Helvetica Neue,Arial,Noto Sans,sans-serif,Apple Color Emoji,Segoe UI Emoji,Segoe UI Symbol,Noto Color Emoji'
        }"
      />
    </div>
  </ContentWrap>
  <ElDrawer v-model="dialogVisible" :title="DialogTitle" direction="rtl" size="80%">
    <DetailTemplate :closeDialog="closeDialog" :getList="getList" :id="templateId" />
  </ElDrawer>
</template>
