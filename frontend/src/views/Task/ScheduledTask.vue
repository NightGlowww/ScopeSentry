<script setup lang="tsx">
import { confirmDialog } from '@/utils/confirm'
import { ContentWrap } from '@/components/ContentWrap'
import { useI18n } from '@/hooks/web/useI18n'
import { computed, ref, reactive, onMounted } from 'vue'
import {
  ElButton,
  ElCol,
  ElInput,
  ElRow,
  ElText,
  ElTabs,
  ElTabPane,
  ElForm,
  ElFormItem,
  ElInputNumber,
  ElMessage,
  CheckboxValueType,
  ElSelectV2,
  ElCheckbox,
  ElTooltip,
  ElSwitch
} from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { useTable } from '@/hooks/web/useTable'
import { useIcon } from '@/hooks/web/useIcon'
import {
  getScheduledTaskDataApi,
  scheduledDeleteTaskApi,
  setScheduledTaskStateApi,
  taskRunApi,
  updateScheduledTaskPageMonitApi
} from '@/api/task'
import { Dialog } from '@/components/Dialog'
import { BaseButton } from '@/components/Button'
import AddTask from './components/AddTask.vue'
import AddProject from '../Project/components/AddProject.vue'
import { Icon } from '@iconify/vue'
import PageMonit from './components/PageMonit.vue'
import { getNodeDataOnlineApi } from '@/api/node'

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
    width: 55
  },
  {
    field: 'name',
    label: t('task.taskName'),
    minWidth: 30
  },
  {
    field: 'cycle',
    label: t('task.taskCycle'),
    minWidth: 20
  },
  {
    field: 'type',
    label: t('task.typeTask'),
    minWidth: 20
  },
  {
    field: 'lastTime',
    label: t('task.lastTime'),
    minWidth: 40,
    formatter: (_: Recordable, __: TableColumn, cellValue: string) => {
      if (cellValue == '') {
        return '-'
      }
      return cellValue
    }
  },
  {
    field: 'nextTime',
    label: t('task.nextTime'),
    minWidth: 40,
    formatter: (row: Recordable, __: TableColumn, cellValue: string) => {
      // 启用开关实际在 scheduledTasks 上。
      const on = row?.scheduledTasks ?? row?.state
      const enabled = !(on === false || on === 'false' || on === 0)
      if (cellValue == '') {
        // 启用但还没跑过时 nextTime 是空的：它由**第一次触发**时写回
        // （scheduler/jobs/scan.go），不是坏了。显示 '-' 会让人以为任务失联，
        // 说清楚「等首次触发」才是真实状态。
        return enabled ? t('task.nextTimePending') : '-'
      }
      if (!enabled) {
        return '-'
      }
      return cellValue
    }
  },
  {
    field: 'state',
    label: t('common.state'),
    minWidth: 20,
    formatter: (row: Recordable, __: TableColumn, stateValue: boolean) => {
      // 列表接口回的是 scheduledTasks（bson 字段名），模型里的 json 名才是 state。
      // 只读 state 的话这一列永远是空的（2026-11-28 实测：Page Monitoring 那行 State 一片空白）。
      const raw = row?.scheduledTasks ?? stateValue
      if (raw == null) {
        return <span>-</span>
      }
      const on = raw === true || raw === 'true' || raw === 1
      const color = on ? '#2eb98a' : 'red'
      const flag = on ? t('common.on') : t('common.statusStop')
      return (
        <ElRow gutter={20}>
          <ElCol span={1}>
            <Icon icon="clarity:circle-solid" color={color} />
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
          {row.TaskID === 'page_monitoring' ? (
            <BaseButton type="success" onClick={() => getPageMonitContent(row)}>
              {t('common.edit')}
            </BaseButton>
          ) : (
            <>
              <BaseButton type="success" onClick={() => getTaskContent(row)}>
                {t('common.edit')}
              </BaseButton>
              <BaseButton type="warning" onClick={() => handleRunNow(row)}>
                {t('task.runNow')}
              </BaseButton>
              <BaseButton type="danger" onClick={() => confirmDelete(row)}>
                {t('common.delete')}
              </BaseButton>
            </>
          )}
        </>
      )
    }
  }
])

const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    const { currentPage, pageSize } = tableState
    const res = await getScheduledTaskDataApi(search.value, currentPage.value, pageSize.value)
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

// 立即运行：走的是后端 jobs.Scan（与周期触发同一条路径），只生成一条独立扫描任务，不动周期。
// 这个按钮以前是注释状态 —— 前端 api 客户端早就有 taskRunApi，后端却没有 /scheduled/run，
// 点下去只会 404；现在两边补齐，失败也要把原因（例如「目标不能为空」）弹出来。
const handleRunNow = async (row: Recordable) => {
  try {
    await confirmDialog(t('task.runNowConfirm', { name: row.name }), t('common.reminder'))
  } catch {
    return
  }
  try {
    await taskRunApi(row.id)
    ElMessage.success(t('task.runNowOk', { name: row.name }))
  } catch (e: any) {
    ElMessage.error(e?.message || t('common.operateFailed'))
  } finally {
    getList()
  }
}
function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}
const dialogVisible = ref(false)
let DialogTitle = t('task.addTask')
const closeDialog = () => {
  dialogVisible.value = false
}
let ProjectId = ''
let TaskId = ref('')
let Create = ref(true)
const getTaskContent = async (data) => {
  TaskId.value = data.id
  DialogTitle = t('common.edit')
  dialogVisible.value = true
}

const confirmDeleteSelect = async () => {
  const confirmed = await confirmDialog(t('common.delMessage'))
  if (confirmed) {
    await delSelect()
  }
}

const confirmDelete = async (data) => {
  const confirmed = await confirmDialog(t('common.delMessage'))
  if (confirmed) {
    await del(data)
  }
}
const delLoading = ref(false)
// 未勾选计划任务时，批量删除禁用
const tableSelectedCount = ref(0)
const handleTableSelectionChange = (rows: unknown[]) => {
  tableSelectedCount.value = rows?.length ?? 0
}
const del = async (data) => {
  delLoading.value = true
  try {
    await scheduledDeleteTaskApi([data.id])
    ElMessage.success(t('common.success'))
    delLoading.value = false
    getList()
  } catch (error: any) {
    // 之前只 console.error，失败时界面毫无反应
    ElMessage.error(error?.message || t('common.operateFailed'))
    delLoading.value = false
    getList()
  }
}
// 批量启用/停用：与 MCP set_scheduled_task_state(ids=...) 同一个接口，
// 后端逐条走 SetScheduledTaskState（重挂/摘掉调度 job），不是 UpdateMany。
const stateLoading = ref(false)
const setSelectState = async (enabled: boolean) => {
  const elTableExpose = await getElTableExpose()
  const selectedRows = elTableExpose?.getSelectionRows() || []
  const ids = selectedRows.map((row) => row.id)
  if (!ids.length) return
  stateLoading.value = true
  try {
    const res: any = await setScheduledTaskStateApi(ids, enabled)
    const updated = Number(res?.data?.updated ?? 0)
    const notFound: string[] = res?.data?.notFound || []
    ElMessage.success(
      notFound.length
        ? t('task.stateBatchPartial', { n: updated, miss: notFound.length })
        : t('task.stateBatchDone', { n: updated })
    )
    stateLoading.value = false
    getList()
  } catch (error: any) {
    ElMessage.error(error?.message || t('common.operateFailed'))
    stateLoading.value = false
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
    await scheduledDeleteTaskApi(ids.value)
    ElMessage.success(t('common.success'))
    delLoading.value = false
    getList()
  } catch (error: any) {
    ElMessage.error(error?.message || t('common.operateFailed'))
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
  maxHeight.value = screenHeight * 0.75
}
const projectDialogVisible = ref(false)
const closeProjectDialog = () => {
  projectDialogVisible.value = false
}
const pageMontDialogVisible = ref(false)
const ConfigPageMonitSaveLoading = ref(false)
const pageMontForm = reactive({
  hour: 24,
  allNode: true,
  node: [] as string[],
  scheduledTasks: true
})
const submitConfigPageMonitForm = async () => {
  ConfigPageMonitSaveLoading.value = true
  try {
    await updateScheduledTaskPageMonitApi(
      pageMontForm.hour,
      pageMontForm.node,
      pageMontForm.allNode,
      pageMontForm.scheduledTasks
    )
    // 保存成功原来没有任何反馈：弹窗不关、列表那行数字没变化，用户无法判断存没存
    ElMessage.success(t('common.success'))
    getList()
  } catch (error: any) {
    ElMessage.error(error?.message || t('common.operateFailed'))
  } finally {
    ConfigPageMonitSaveLoading.value = false
  }
}
const getPageMonitContent = async (data) => {
  pageMontForm.hour = data.hour
  pageMontForm.allNode = data.allNode
  pageMontForm.node = data.node
  pageMontForm.scheduledTasks = data.scheduledTasks
  pageMontDialogVisible.value = true
}
const nodeOptions = reactive<{ value: string; label: string }[]>([])
const indeterminate = ref(false)
const isCheckboxDisabledNode = ref(false)
const handleCheckAll = (val: CheckboxValueType) => {
  indeterminate.value = false
  if (val) {
    pageMontForm.allNode = true
    pageMontForm.node = []
    nodeOptions.forEach((option) => {
      return pageMontForm.node.push(option.value)
    })
  } else {
    pageMontForm.allNode = false
    pageMontForm.node = []
  }
}
const getNodeList = async () => {
  const res = await getNodeDataOnlineApi()
  if (res.data.list.length > 0) {
    isCheckboxDisabledNode.value = false
    res.data.list.forEach((item) => {
      nodeOptions.push({ value: item, label: item })
    })
  } else {
    isCheckboxDisabledNode.value = true
    ElMessage.warning(t('node.onlineNodeMsg'))
  }
}
getNodeList()
const addTask = async () => {
  DialogTitle = t('task.addScheduled')
  Create.value = true
  dialogVisible.value = true
}
</script>

<template>
  <ContentWrap>
    <ElRow>
      <ElCol :span="1">
        <ElText class="mx-1" style="position: relative; top: 8px">{{ t('task.taskName') }}:</ElText>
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
          <BaseButton type="primary" @click="addTask">{{ t('task.addScheduled') }}</BaseButton>
          <!-- 批量启用/停用：此前只能一条条点状态开关，一批周任务要停用就是几十次点击 -->
          <BaseButton
            type="success"
            :loading="stateLoading"
            :disabled="tableSelectedCount === 0"
            :title="tableSelectedCount === 0 ? t('common.disabledNeedTask') : ''"
            @click="setSelectState(true)"
          >
            {{ t('task.enableSelected') }}
          </BaseButton>
          <BaseButton
            type="warning"
            :loading="stateLoading"
            :disabled="tableSelectedCount === 0"
            :title="tableSelectedCount === 0 ? t('common.disabledNeedTask') : ''"
            @click="setSelectState(false)"
          >
            {{ t('task.disableSelected') }}
          </BaseButton>
          <BaseButton
            type="danger"
            :loading="delLoading"
            :disabled="tableSelectedCount === 0"
            :title="tableSelectedCount === 0 ? t('common.disabledNeedTask') : ''"
            @click="confirmDeleteSelect"
          >
            {{ t('task.delTask') }}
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
    <Dialog
      v-model="dialogVisible"
      :title="DialogTitle"
      center
      style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    >
      <AddTask
        :closeDialog="closeDialog"
        :getList="getList"
        :create="Create"
        :taskid="TaskId"
        :schedule="true"
        tp="scan"
        :target-ids="[]"
      />
    </Dialog>
    <Dialog
      v-model="projectDialogVisible"
      :title="t('common.edit')"
      center
      style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    >
      <AddProject
        :closeDialog="closeProjectDialog"
        :projectid="ProjectId"
        :getProjectData="getList"
        :schedule="false"
      />
    </Dialog>
    <Dialog
      v-model="pageMontDialogVisible"
      :title="t('common.edit')"
      center
      style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    >
      <ElTabs type="card">
        <ElTabPane :label="t('router.configuration')">
          <ElForm :model="pageMontForm" label-width="100px" status-icon ref="ruleFormRef">
            <ElTooltip :content="t('task.selectNodeMsg')" placement="top">
              <ElFormItem :label="t('task.nodeSelect')" prop="node">
                <ElSelectV2
                  v-model="pageMontForm.node"
                  filterable
                  :options="nodeOptions"
                  :placeholder="t('task.nodeMsg')"
                  style="width: 80%"
                  multiple
                  tag-type="success"
                  collapse-tags
                  collapse-tags-tooltip
                  :max-collapse-tags="7"
                >
                  <template #header>
                    <ElCheckbox
                      v-model="pageMontForm.allNode"
                      :disabled="isCheckboxDisabledNode"
                      :indeterminate="indeterminate"
                      @change="handleCheckAll"
                    >
                      {{ t('common.all') }}
                    </ElCheckbox>
                  </template>
                </ElSelectV2>
              </ElFormItem>
            </ElTooltip>
            <ElFormItem :label="t('project.cycle')" prop="type">
              <ElInputNumber
                v-model="pageMontForm.hour"
                :min="1"
                controls-position="right"
                size="small"
              /><ElText style="position: relative; left: 16px">{{ t('task.hour') }}</ElText>
            </ElFormItem>
            <ElFormItem :label="t('common.state')">
              <ElSwitch
                v-model="pageMontForm.scheduledTasks"
                inline-prompt
                :active-text="t('common.switchAction')"
                :inactive-text="t('common.switchInactive')"
              />
            </ElFormItem>
            <ElRow>
              <ElCol :span="2" :offset="8">
                <ElFormItem>
                  <ElButton
                    type="primary"
                    @click="submitConfigPageMonitForm()"
                    :loading="ConfigPageMonitSaveLoading"
                    >{{ t('task.save') }}</ElButton
                  >
                </ElFormItem>
              </ElCol>
            </ElRow>
          </ElForm>
        </ElTabPane>
        <ElTabPane :label="t('task.data')"><PageMonit /></ElTabPane>
      </ElTabs>
    </Dialog>
  </ContentWrap>
</template>
