<script setup lang="tsx">
import { confirmDialog } from '@/utils/confirm'
import { deleteResultMessage } from '@/utils/deleteResult'
import { ContentWrap } from '@/components/ContentWrap'
import { useI18n } from '@/hooks/web/useI18n'
import { computed, ref, reactive } from 'vue'
import { ElButton, ElCol, ElInput, ElRow, ElText, ElMessage } from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { Dialog } from '@/components/Dialog'
import { Icon } from '@/components/Icon'
import { useTable } from '@/hooks/web/useTable'
import { useIcon } from '@/hooks/web/useIcon'
import { BaseButton } from '@/components/Button'
import {
  getSensitiveDataApi,
  deleteSensitiveDataApi,
  updateStateSensitiveDataApi
} from '@/api/sensitive'
import Detail from './components/Detail.vue'
const searchicon = useIcon({ icon: 'iconoir:search' })
const { t } = useI18n()
const search = ref('')
const emptyHint = computed(() => {
  if (fetchError.value) return t('common.loadFailed')
  const q = (search.value || '').trim()
  return q ? t('common.emptyFilteredHint', { q }) : t('common.noData')
})
const handleSearch = () => {
  // 搜索等于换结果集：不回第 1 页的话，停在第 N 页搜一个小结果会看到空表（2026-11-27）
  if (currentPage.value !== 1) {
    currentPage.value = 1
    return
  }
  getList()
}
const nodeColums = reactive<TableColumn[]>([
  {
    field: 'selection',
    type: 'selection',
    width: 55
  },
  {
    field: 'id',
    hidden: true
  },
  {
    field: 'name',
    label: t('sensitiveInformation.sensitiveName'),
    minWidth: 40
  },
  {
    field: 'regular',
    label: t('sensitiveInformation.sensitiveRegular'),
    minWidth: 100
  },
  {
    field: 'color',
    label: t('sensitiveInformation.sensitiveColor'),
    minWidth: 20
  },
  {
    field: 'state',
    label: t('common.state'),
    minWidth: 40,
    formatter: (_: Recordable, __: TableColumn, stateValue: boolean) => {
      if (stateValue == null) {
        return <div></div>
      }
      let color = ''
      let flag = ''
      if (stateValue == true) {
        color = '#2eb98a'
        flag = t('common.on')
      } else {
        color = 'red'
        flag = t('common.off')
      }
      return (
        <ElRow gutter={20}>
          <ElCol span={1}>
            <Icon icon="clarity:circle-solid" color={color} size={10} />
          </ElCol>
          <ElCol span={5}>
            <ElText type="info">{flag}</ElText>
          </ElCol>
        </ElRow>
      )
    }
  },
  {
    field: 'action',
    label: t('tableDemo.action'),
    minWidth: 40,
    formatter: (row, __: TableColumn, _: number) => {
      return (
        <>
          <BaseButton type="primary" onClick={() => edit(row)}>
            {t('common.edit')}
          </BaseButton>
          <BaseButton type="danger" onClick={() => del(row)}>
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
    const res = await getSensitiveDataApi(search.value, currentPage.value, pageSize.value)
    return {
      list: res.data.list,
      total: res.data.total
    }
  }
})
const { loading, dataList, total, currentPage, pageSize, fetchError } = tableState
const { getList, getElTableExpose } = tableMethods
function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}
const dialogVisible = ref(false)
const addSensitive = async () => {
  sensitiveForm.id = ''
  sensitiveForm.color = 'null'
  sensitiveForm.regular = ''
  sensitiveForm.name = ''
  sensitiveForm.state = true
  dialogVisible.value = true
}
const closeDialog = () => {
  dialogVisible.value = false
}
let sensitiveForm = reactive({
  id: '',
  name: '',
  regular: '',
  color: 'null',
  state: true
})
const edit = (data) => {
  sensitiveForm.id = data.id
  sensitiveForm.color = data.color
  sensitiveForm.regular = data.regular
  sensitiveForm.name = data.name
  sensitiveForm.state = data.state
  dialogVisible.value = true
}
const delLoading = ref(false)
// 未勾选任何行时，工具条上的批量删除应禁用
const tableSelectedCount = ref(0)
const handleTableSelectionChange = (rows: unknown[]) => {
  tableSelectedCount.value = rows?.length ?? 0
}
const del = async (data) => {
  delLoading.value = true
  try {
    const res = await deleteSensitiveDataApi([data.id])
    ElMessage.success(deleteResultMessage(res, 1))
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
  ids.value = []
  const elTableExpose = await getElTableExpose()
  const selectedRows = elTableExpose?.getSelectionRows() || []
  ids.value = selectedRows.map((row) => row.id)
  delLoading.value = true
  try {
    const res = await deleteSensitiveDataApi(ids.value)
    console.log('Data deleted successfully:', res)
    delLoading.value = false
    getList()
  } catch (error) {
    console.error('Error deleting data:', error)
    delLoading.value = false
    getList()
  }
}
const confirmDelete = async () => {
  const confirmed = await confirmDialog(t('common.delMessage'))
  if (confirmed) {
    await delSelect()
  }
}
const updateState = async (state) => {
  const confirmed = await confirmDialog(t('localization.updateConfirm'))
  if (confirmed) {
    ids.value = []
    const elTableExpose = await getElTableExpose()
    const selectedRows = elTableExpose?.getSelectionRows() || []
    ids.value = selectedRows.map((row) => row.id)
    await updateStateSensitiveDataApi(ids.value, state)
    getList()
  }
}
</script>

<template>
  <ContentWrap>
    <ElRow :gutter="20" style="margin-bottom: 15px">
      <ElCol :span="1">
        <ElText class="mx-1" style="position: relative; top: 8px; left: 30%"
          >{{ t('sensitiveInformation.sensitiveName') }} :</ElText
        >
      </ElCol>
      <ElCol :span="5">
        <ElInput v-model="search" :placeholder="t('common.inputText')" style="height: 36px" />
      </ElCol>
      <ElCol :span="5">
        <ElButton type="primary" :icon="searchicon" style="height: 36px" @click="handleSearch">{{
          t('common.search')
        }}</ElButton>
      </ElCol>
    </ElRow>
    <ElRow :gutter="60">
      <ElCol :span="1">
        <div class="mb-10px">
          <ElButton type="primary" @click="addSensitive">{{ t('common.new') }}</ElButton>
        </div>
      </ElCol>
      <ElCol :span="1">
        <div class="mb-10px">
          <ElButton type="success" :disabled="tableSelectedCount === 0" @click="updateState(true)">
            {{ t('common.on') }}
          </ElButton>
        </div>
      </ElCol>
      <ElCol :span="1">
        <div class="mb-10px">
          <ElButton type="danger" :disabled="tableSelectedCount === 0" @click="updateState(false)">
            {{ t('common.off') }}
          </ElButton>
        </div>
      </ElCol>
      <ElCol :span="1">
        <div class="mb-10px">
          <BaseButton
        type="danger"
        :loading="delLoading"
        :disabled="tableSelectedCount === 0"
        @click="confirmDelete"
      >
            {{ t('common.delete') }}
          </BaseButton>
        </div>
      </ElCol>
    </ElRow>
    <Table
      :empty-text="emptyHint"
      v-model:pageSize="pageSize"
      v-model:currentPage="currentPage"
      :columns="nodeColums"
      :data="dataList"
      stripe
      :border="true"
      :loading="loading"
      :resizable="true"
      :pagination="{
        total: total,
        pageSizes: [10, 20, 50, 100, 200, 500, 1000]
      }"
      @selection-change="handleTableSelectionChange"
      @register="tableRegister"
      :headerCellStyle="tableHeaderColor"
      :style="{
        fontFamily:
          '-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,Helvetica Neue,Arial,Noto Sans,sans-serif,Apple Color Emoji,Segoe UI Emoji,Segoe UI Symbol,Noto Color Emoji'
      }"
    />
  </ContentWrap>
  <Dialog
    v-model="dialogVisible"
    :title="sensitiveForm.id ? $t('common.edit') : $t('common.new')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    :maxHeight="300"
  >
    <Detail :closeDialog="closeDialog" :sensitiveForm="sensitiveForm" :getList="getList" />
  </Dialog>
</template>
