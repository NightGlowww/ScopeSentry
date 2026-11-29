<script setup lang="tsx">
import { confirmDialog } from '@/utils/confirm'
import { setPocStateApi } from '@/api/poc'
import { deleteResultMessage } from '@/utils/deleteResult'
import { ContentWrap } from '@/components/ContentWrap'
import { useI18n } from '@/hooks/web/useI18n'
import { computed, ref, reactive, onUnmounted } from 'vue'
import {
  ElButton,
  ElCol,
  ElInput,
  ElRow,
  ElText,
  ElUpload,
  ElTooltip,
  ElMessage,
  UploadProps,
  UploadRawFile,
  UploadInstance,
  ElTag,
  ElProgress
} from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { useTable } from '@/hooks/web/useTable'
import { syncPocApi, getImportStatusApi } from '@/api/poc'
import { Icon } from '@/components/Icon'
import { Upload, Refresh } from '@element-plus/icons-vue'
import { useIcon } from '@/hooks/web/useIcon'
import { BaseButton } from '@/components/Button'
import { getPocDataApi, deletePocDataApi, getPocDetailApi } from '@/api/poc'
import Detail from './components/Detail.vue'
import { Dialog } from '@/components/Dialog'
import { useUserStore } from '@/store/modules/user'
const searchicon = useIcon({ icon: 'iconoir:search' })
const { t } = useI18n()
const dialogVisible = ref(false)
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
    field: 'name',
    label: t('poc.pocName'),
    minWidth: 70
  },
  {
    field: 'level',
    label: t('poc.level'),
    minWidth: 50,
    columnKey: 'level',
    formatter: (_: Recordable, __: TableColumn, levelValue: string) => {
      if (levelValue == null) {
        return <div></div>
      }
      let color = ''
      let flag = ''
      if (levelValue === 'critical') {
        color = 'red'
        flag = t('poc.critical')
      } else if (levelValue === 'high') {
        color = 'orange'
        flag = t('poc.high')
      } else if (levelValue === 'medium') {
        color = 'yellow'
        flag = t('poc.medium')
      } else if (levelValue === 'low') {
        color = 'blue'
        flag = t('poc.low')
      } else if (levelValue === 'info') {
        color = 'green'
        flag = t('poc.info')
      } else if (levelValue === 'unknown') {
        color = 'gray'
        flag = t('poc.unknown')
      }
      return (
        <ElRow gutter={20} style="width: 80%">
          <ElCol span={1}>
            <Icon icon="clarity:circle-solid" color={color} size={10} />
          </ElCol>
          <ElCol span={5}>
            <ElText type="info">{flag}</ElText>
          </ElCol>
        </ElRow>
      )
    },
    filters: [
      { text: t('poc.critical'), value: 'critical' },
      { text: t('poc.high'), value: 'high' },
      { text: t('poc.medium'), value: 'medium' },
      { text: t('poc.low'), value: 'low' },
      { text: t('poc.info'), value: 'info' },
      { text: t('poc.unknown'), value: 'unknown' }
    ]
  },
  {
    field: 'disabled',
    label: t('poc.state'),
    // 96 是量出来的：'Disabled' 标签约 90px，窄了会裁成省略号
    width: 96,
    formatter: (_: Recordable, __: TableColumn, disabled: boolean) => (
      <ElTag type={disabled ? 'info' : 'success'} effect="light">
        {disabled ? t('poc.disabled') : t('poc.enabled')}
      </ElTag>
    )
  },
  {
    field: 'tags',
    label: t('localization.tag'),
    fit: 'true',
    formatter: (_row: Recordable, __: TableColumn, tags: string[]) => {
      if (tags.length != 0) {
        return (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '8px' }}>
            {tags.map((product) => (
              <div
                key={product}
                onClick={() => changeTags('app', product)}
                style={{ cursor: 'pointer' }}
              >
                <ElTag type={'success'}>{product}</ElTag>
              </div>
            ))}
          </div>
        )
        // if (ProductsValue.length > 1) {
        //   let contentTool = ''
        //   if (Array.isArray(ProductsValue)) {
        //     // It's an array, you can use forEach
        //     ProductsValue.forEach((item, _) => {
        //       contentTool += `<div>${item}</div>`
        //     })
        //   } else {
        //     console.error('ProductsValue is not an array')
        //   }
        //   return (
        //     <div class="flex">
        //       <ElTag type="success" effect="light" round>
        //         {ProductsValue[0]}
        //       </ElTag>
        //       <ElTooltip
        //         class="box-item"
        //         effect="dark"
        //         placement="top-start"
        //         content={contentTool}
        //         popper-class="tagtooltip"
        //         rawContent
        //       >
        //         <ElTag type="info" effect="plain" round style={'left:3px; position:relative'}>
        //           {t('asset.total')} {ProductsValue.length} {t('asset.p')}
        //         </ElTag>
        //       </ElTooltip>
        //     </div>
        //   )
        // } else {
        //   return (
        //     <div class="flex">
        //       <ElTag type="success" effect="light">
        //         {ProductsValue[0]}
        //       </ElTag>
        //     </div>
        //   )
        // }
      }
    }
  },
  {
    field: 'time',
    label: t('node.createTime'),
    minWidth: 50
  },

  {
    field: 'action',
    label: t('tableDemo.action'),
    // 220：三个按钮（Edit/Disable/Delete）实测要 187px，minWidth 30 会把 Delete 裁掉（prod 实测）
    width: 220,
    formatter: (row, __: TableColumn, _: number) => {
      return (
        <>
          <BaseButton type="primary" onClick={() => edit(row)}>
            {t('common.edit')}
          </BaseButton>
          <BaseButton
            type={row.disabled ? 'success' : 'warning'}
            onClick={() => toggleState(row)}
          >
            {row.disabled ? t('poc.enable') : t('poc.disable')}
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
    const res = await getPocDataApi(search.value, currentPage.value, pageSize.value, filter)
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

const changeTags = (type, value) => {
  const key = `${type}=${value}`
  console.log(key)
  // dynamicTags.value = [...dynamicTags.value, key]
}

let pocForm = reactive({
  id: '',
  name: '',
  level: '',
  content: '',
  tags: []
})
const addPoc = async () => {
  pocForm.id = ''
  pocForm.name = ''
  pocForm.level = ''
  pocForm.content = ''
  pocForm.tags = []
  dialogVisible.value = true
}
const edit = async (data) => {
  pocForm.id = data.id
  pocForm.name = data.name
  pocForm.level = data.level
  pocForm.tags = data.tags
  const res = await getPocDetailApi(pocForm.id)
  pocForm.content = res.data.content
  dialogVisible.value = true
}

const closeDialog = () => {
  dialogVisible.value = false
}
const delLoading = ref(false)
// 没勾选任何行时批量删除按钮应禁用，避免点了弹确认却什么都不删
const selectedCount = ref(0)
const handleSelectionChange = (rows: unknown[]) => {
  selectedCount.value = rows?.length ?? 0
}
const del = async (data) => {
  delLoading.value = true
  try {
    const res = await deletePocDataApi([data.id])
    ElMessage.success(deleteResultMessage(res, 1))
    delLoading.value = false
    getList()
  } catch (error) {
    console.error('Error deleting data:', error)
    delLoading.value = false
    getList()
  }
}
// 停用/启用模板。停用会影响扫描载荷（引用它的扫描模板不再下发这个模板），
// 所以停用要二次确认；启用是恢复，直接执行。
const toggleState = async (row: Recordable) => {
  const next = !row.disabled
  if (next) {
    try {
      await confirmDialog(t('poc.disableConfirm', { name: row.name }), t('common.reminder'))
    } catch {
      return
    }
  }
  try {
    await setPocStateApi([row.id], next)
    ElMessage.success(t('poc.stateOk', { name: row.name, state: next ? t('poc.disabled') : t('poc.enabled') }))
  } catch (e: any) {
    ElMessage.error(e?.message || t('common.operateFailed'))
  } finally {
    getList()
  }
}

// 批量停用选中的模板：与单行同一条后端接口，失败也要说清楚
const disableSelected = async () => {
  const elTableExpose = await getElTableExpose()
  const selectedRows = elTableExpose?.getSelectionRows() || []
  const sel = selectedRows.filter((r: Recordable) => !r.disabled).map((r: Recordable) => r.id)
  if (sel.length === 0) {
    ElMessage.warning(t('poc.disableBatch', { n: 0 }))
    return
  }
  try {
    await confirmDialog(t('poc.disableConfirm', { name: sel.length + ' ×' }), t('common.reminder'))
  } catch {
    return
  }
  try {
    await setPocStateApi(sel, true)
    ElMessage.success(t('common.success'))
  } catch (e: any) {
    ElMessage.error(e?.message || t('common.operateFailed'))
  } finally {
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
    const res = await deletePocDataApi(ids.value)
    ElMessage.success(deleteResultMessage(res, ids.value.length))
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
const userStore = useUserStore()
const uploadHeaders = ref({ Authorization: `${userStore.getToken}` })

// 「立即同步」：从上游仓库拉取 POC 并导入（后端复用每日定时任务的同一实现）
const syncLoading = ref(false)
const handleSync = async () => {
  syncLoading.value = true
  try {
    const res: any = await syncPocApi()
    startImportPoll()
    const d = res?.data || {}
    ElMessage.success(
      t('poc.syncDone', {
        added: d.success_num ?? 0,
        updated: d.update_num ?? 0,
        same: d.repeat_num ?? 0,
        failed: d.error_num ?? 0
      })
    )
    getList()
  } catch (e: any) {
    ElMessage.error(t('poc.syncFailed', { msg: e?.message || t('common.unknownError') }))
  } finally {
    syncLoading.value = false
  }
}

const upload = ref<UploadInstance>()
const handleExceed: UploadProps['onExceed'] = (files) => {
  upload.value!.clearFiles()
  const file = files[0] as UploadRawFile
  upload.value!.handleStart(file)
}

// 导入进度轮询：上传/同步后每 1 秒查一次，把「黑盒等待」变成进度反馈
const importStatus = ref<any>(null)
let importTimer: ReturnType<typeof setInterval> | null = null
const stopImportPoll = () => {
  if (importTimer) {
    clearInterval(importTimer)
    importTimer = null
  }
}
const startImportPoll = () => {
  stopImportPoll()
  // 同步是异步启动的：刚返回时后台可能还没开始跑，
  // 因此前几轮看到 running=false 不能立刻停，要等它真正开跑（最多等 15 秒）。
  let sawRunning = false
  let attempts = 0
  importTimer = setInterval(async () => {
    // 后台标签页先不查：导入跑完与否不依赖这里，回来会立刻补一次
    if (document.hidden) return
    attempts++
    try {
      const res: any = await getImportStatusApi()
      // 兼容三种响应形态：payload / {data:payload} / {code,message,data:payload}
      const pick = (o: any) => (o && typeof o === 'object' && 'running' in o ? o : null)
      importStatus.value = pick(res) || pick(res?.data) || pick(res?.data?.data) || null
      if (importStatus.value?.running) sawRunning = true
      if (!sawRunning && attempts < 15) return
      if (importStatus.value && importStatus.value.running === false) {
        stopImportPoll()
        getList()
        const d = importStatus.value
        ElMessage.success(
          t('poc.importDone', {
            total: d.total ?? 0,
            update: d.update ?? 0,
            repeat: d.repeat ?? 0,
            failed: d.failed ?? 0
          })
        )
      }
    } catch {
      stopImportPoll()
    }
  }, 1000)
}
onUnmounted(stopImportPoll)

const handleUploadSuccess = (response) => {
  console.log(response)
  if (response.code === 200) {
    ElMessage.success(t('localization.uploadSuccess'))
    startImportPoll()
  } else {
    ElMessage.error(response.message)
  }
  if (response.code == 505) {
    localStorage.removeItem('plugin_key')
  }
  getList()
  upload.value?.clearFiles()
}
const handleFileChange = (_file, fileList) => {
  if (fileList.length > 0) {
    upload.value!.submit()
  }
}
const filter = reactive<{ [key: string]: any }>({})
const filterChange = async (newFilters: any) => {
  Object.assign(filter, newFilters)
  getList()
}
</script>

<template>
  <ContentWrap>
    <div class="poc-toolbar">
      <span class="poc-toolbar__label">{{ t('poc.pocName') }}</span>
      <ElInput
        v-model="search"
        :placeholder="t('common.inputText')"
        class="poc-toolbar__input"
        style="height: 36px"
      />
      <ElButton type="primary" :icon="searchicon" style="height: 36px" @click="handleSearch">{{
        t('common.search')
      }}</ElButton>
    </div>
    <div class="poc-actions">
      <ElButton type="primary" @click="addPoc">{{ t('common.new') }}</ElButton>
      <BaseButton
        type="danger"
        :loading="delLoading"
        :disabled="selectedCount === 0"
        @click="confirmDelete"
      >
        {{ t('common.delete') }}
      </BaseButton>
      <BaseButton type="warning" :disabled="selectedCount === 0" @click="disableSelected">
        {{ t('poc.disableBatch', { n: selectedCount }) }}
      </BaseButton>
      <ElButton :loading="syncLoading" :icon="Refresh" @click="handleSync">
        {{ t('poc.syncNow') }}
      </ElButton>
      <!-- 导入进行中：工具栏直接显示进度，不用等结束才知道在跑 -->
      <div
        v-if="importStatus && importStatus.total > 0 && importStatus.done < importStatus.total"
        class="import-progress"
      >
        <ElProgress
          :percentage="
            importStatus.total ? Math.floor((importStatus.done / importStatus.total) * 100) : 0
          "
          :stroke-width="8"
          style="width: 160px"
        />
        <span class="import-progress-text">{{ importStatus.done }}/{{ importStatus.total }}</span>
      </div>
      <ElTooltip
        :content="t('common.uploadMsg')"
        placement="top-start"
        popper-class="poc-upload-tip"
      >
        <ElUpload
          ref="upload"
          class="flex items-center"
          action="/api/poc/data/import"
          :headers="uploadHeaders"
          :on-success="handleUploadSuccess"
          :limit="1"
          :on-exceed="handleExceed"
          :auto-upload="false"
          @change="handleFileChange"
        >
          <!-- 2026-11-18：这里原来用 BaseButton + #icon 插槽包文字，线上出现过整块空白按钮。
               换成标准 ElButton（图标走 :icon、文字走默认插槽），样式与同一行的「新建」一致，
               也不可能再渲染成一个没有内容的空盒子。 -->
          <template #trigger>
            <ElButton :icon="Upload">{{ t('plugin.import') }}</ElButton>
          </template>
        </ElUpload>
      </ElTooltip>
    </div>
    <Table
      :empty-text="emptyHint"
      v-model:pageSize="pageSize"
      v-model:currentPage="currentPage"
      @selection-change="handleSelectionChange"
      @filter-change="filterChange"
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
    :title="pocForm.id ? $t('common.edit') : $t('common.new')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    :maxHeight="800"
  >
    <Detail :closeDialog="closeDialog" :pocForm="pocForm" :getList="getList" />
  </Dialog>
</template>

<style scoped>
.poc-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 15px;
}
.poc-toolbar__label {
  flex: 0 0 auto;
  white-space: nowrap;
  color: var(--el-text-color-regular);
}
.poc-toolbar__input {
  width: 320px;
}
.import-progress {
  display: flex;
  align-items: center;
  gap: 8px;
}
.import-progress-text {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.poc-actions {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 10px;
}
</style>

<style>
.poc-upload-tip.el-popper {
  max-width: 360px;
  line-height: 1.6;
  white-space: normal;
}
</style>
