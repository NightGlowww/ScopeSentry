<script setup lang="tsx">
import { computed, reactive, ref } from 'vue'
import { ElButton, ElDrawer, ElMessage, ElMessageBox, ElTag } from 'element-plus'
import { ContentWrap } from '@/components/ContentWrap'
import { Dialog } from '@/components/Dialog'
import AddTask from '../Task/components/AddTask.vue'
import { Table, TableColumn } from '@/components/Table'
import { useTable } from '@/hooks/web/useTable'
import { useI18n } from '@/hooks/web/useI18n'
import {
  deleteResultSetApi,
  getResultSetApi,
  listResultSetApi,
  type ResultSetDetail,
  type ResultSetMeta
} from '@/api/resultSet'

// 结果集管理：把「选中/筛出来的那批目标」留得住。
// 资产列表页的「保存为结果集」把目标存进来，这里能看、能取回原文、能删。
// 之前只有 MCP 工具 —— 人这边没有任何入口，存了也看不见。
const { t } = useI18n()

const detailVisible = ref(false)
const detailLoading = ref(false)
const detail = ref<ResultSetDetail | null>(null)

// 后端返回的是 RFC3339（2026-11-30T04:58:50.493+08:00），直接显示又长又难读；
// 列表和详情统一成 YYYY-MM-DD HH:mm:ss（与任务列表、导出记录一致）。
const fmtTime = (v?: string) => {
  if (!v) return '-'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    const res = await listResultSetApi()
    const data = (res?.data || {}) as { list?: ResultSetMeta[] }
    return { list: data.list || [], total: (data.list || []).length }
  }
})
const { loading, dataList, total, currentPage, pageSize, fetchError } = tableState
// 加载失败要说出来：空表格 + 无提示会被当成「一个结果集都没有」
const listEmptyText = computed(() =>
  fetchError.value ? t('resultSet.loadFailed') : t('common.noData')
)
const { getList } = tableMethods

const openDetail = async (row: ResultSetMeta) => {
  detailVisible.value = true
  detailLoading.value = true
  detail.value = null
  try {
    const res = await getResultSetApi(row.id)
    detail.value = (res?.data || null) as ResultSetDetail | null
  } catch (error) {
    ElMessage.error(t('resultSet.detailFailed'))
  } finally {
    detailLoading.value = false
  }
}

const copyItems = async () => {
  const items = detail.value?.items || []
  if (!items.length) return
  try {
    await navigator.clipboard.writeText(items.join('\n'))
    ElMessage.success(t('resultSet.copied', { n: items.length }))
  } catch (error) {
    ElMessage.error(t('resultSet.copyFailed'))
  }
}

// 反向入口：结果集里存的就是「要扫的那批目标」，从这里直接开建任务弹窗，
// 省得先去任务页再回来选一遍（预置来源=结果集 + 本条 id）。
const taskVisible = ref(false)
const presetResultSetId = ref('')
const openCreateTask = (row: ResultSetMeta) => {
  presetResultSetId.value = row.id
  taskVisible.value = true
}
const closeTaskDialog = () => {
  taskVisible.value = false
}

const confirmDelete = (row: ResultSetMeta) => {
  ElMessageBox.confirm(t('resultSet.deleteConfirm', { total: row.total }), t('common.delWarning'), {
    type: 'warning'
  })
    .then(async () => {
      await deleteResultSetApi([row.id])
      ElMessage.success(t('resultSet.deleted'))
      if (detail.value?.id === row.id) detailVisible.value = false
      getList()
    })
    .catch(() => {})
}

const columns = reactive<TableColumn[]>([
  {
    field: 'createdAt',
    label: t('resultSet.createdAt'),
    width: 180,
    formatter: (row: ResultSetMeta) => fmtTime(row.createdAt)
  },
  {
    field: 'type',
    label: t('resultSet.sourceType'),
    width: 170,
    formatter: (row: ResultSetMeta) => (
      <ElTag size="small" type="info">
        {row.type || t('resultSet.noType')}
      </ElTag>
    )
  },
  {
    field: 'total',
    label: t('resultSet.total'),
    width: 110,
    formatter: (row: ResultSetMeta) => String(row.total ?? 0)
  },
  {
    field: 'note',
    label: t('resultSet.note'),
    minWidth: 200,
    formatter: (row: ResultSetMeta) => row.note || '-'
  },
  {
    field: 'action',
    label: t('common.operation'),
    width: 280,
    formatter: (row: ResultSetMeta) => (
      <div>
        <ElButton type="primary" link onClick={() => openDetail(row)}>
          {t('resultSet.detail')}
        </ElButton>
        <ElButton type="primary" link onClick={() => openCreateTask(row)}>
          {t('resultSet.createTask')}
        </ElButton>
        <ElButton type="danger" link onClick={() => confirmDelete(row)}>
          {t('common.delete')}
        </ElButton>
      </div>
    )
  }
])
</script>

<template>
  <ContentWrap>
    <div class="rs-head">
      <div class="rs-title">{{ t('resultSet.title') }}</div>
      <div class="rs-hint">{{ t('resultSet.hint') }}</div>
    </div>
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
      :pagination="{ total, pageSizes: [10, 20, 50, 100] }"
      @register="tableRegister"
    />
  </ContentWrap>

  <ElDrawer v-model="detailVisible" :title="t('resultSet.detail')" size="50%">
    <div v-loading="detailLoading">
      <template v-if="detail">
        <div class="rs-meta">
          <ElTag size="small" type="info">{{ detail.type || t('resultSet.noType') }}</ElTag>
          <span>{{ t('resultSet.total') }}: {{ detail.total }}</span>
          <span>{{ fmtTime(detail.createdAt) }}</span>
        </div>
        <div v-if="detail.note" class="rs-note">{{ detail.note }}</div>
        <ElButton size="small" @click="copyItems">{{ t('resultSet.copyAll') }}</ElButton>
        <pre class="rs-items">{{ (detail.items || []).join('\n') }}</pre>
      </template>
    </div>
  </ElDrawer>

  <Dialog
    v-model="taskVisible"
    :title="t('task.addTask')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
  >
    <AddTask
      :closeDialog="closeTaskDialog"
      :getList="getList"
      :create="true"
      :schedule="false"
      taskid=""
      tp="scan"
      :targetIds="[]"
      presetTargetSource="resultSet"
      :presetResultSetId="presetResultSetId"
    />
  </Dialog>
</template>

<style scoped>
.rs-head {
  margin-bottom: 12px;
}
.rs-title {
  font-size: 16px;
  font-weight: 600;
}
.rs-hint {
  margin-top: 4px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
.rs-meta {
  display: flex;
  gap: 12px;
  align-items: center;
  margin-bottom: 8px;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}
.rs-note {
  margin-bottom: 8px;
  font-size: 13px;
}
.rs-items {
  margin-top: 8px;
  max-height: 60vh;
  overflow: auto;
  padding: 8px;
  font-size: 12px;
  line-height: 1.6;
  background: var(--el-fill-color-light);
  border-radius: 4px;
}
</style>