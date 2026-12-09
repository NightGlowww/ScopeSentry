<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import {
  ElAvatar,
  ElButton,
  ElCheckbox,
  ElDropdown,
  ElDropdownItem,
  ElDropdownMenu,
  ElEmpty,
  ElMessage,
  ElMessageBox,
  ElPagination,
  ElSwitch,
  ElTable,
  ElTableColumn,
  ElTag,
  ElTooltip
} from 'element-plus'
import { MoreFilled, VideoPlay } from '@element-plus/icons-vue'
import { useI18n } from '@/hooks/web/useI18n'
import { Dialog } from '@/components/Dialog'
import { deleteProjectApi } from '@/api/project'
import AddProject from './AddProject.vue'
import AddTask from '../../Task/components/AddTask.vue'
import { useIcon } from '@/hooks/web/useIcon'
import { useRouter } from 'vue-router'
import { tagColorType } from '@/utils/tagColor'
import { sortProjectItems, type ProjectSortKey } from '@/utils/projectTask'

const { t } = useI18n()
const { push } = useRouter()

interface Recordable {
  id: string
  name: string
  logo: string
  AssetCount: number
  taskCount?: number
  runningTasks?: number
  lastTaskAt?: string
  lastTaskStatus?: number
  tag: string
}

const props = withDefaults(
  defineProps<{
    tableDataList?: Recordable[]
    getProjectTag: (pageIndex: number, pageSize: number) => Promise<void>
    total?: number
    currentPage?: number
    pageSize?: number
    loading?: boolean
    viewMode?: 'card' | 'table'
    sortBy?: ProjectSortKey
    showTag?: boolean
    multipleSelection?: boolean
    selectedRows?: (string | number)[]
  }>(),
  {
    tableDataList: () => [],
    total: 0,
    currentPage: 1,
    pageSize: 50,
    loading: false,
    viewMode: 'card',
    sortBy: 'asset_desc',
    showTag: true,
    multipleSelection: false,
    selectedRows: () => []
  }
)

const emit = defineEmits<{
  (event: 'update:selectedRows', value: (string | number)[]): void
  (event: 'page-change', pageIndex: number, pageSize: number): void
}>()

const ProjectId = ref('')
const dialogVisible = ref(false)
const scanDialogVisible = ref(false)
const scanProjectId = ref('')
const scanProjectName = ref('')

const closeDialog = () => {
  dialogVisible.value = false
}

const edit = (id: string) => {
  ProjectId.value = id
  dialogVisible.value = true
}

const openScan = (id: string, name: string) => {
  scanProjectId.value = id
  scanProjectName.value = name
  scanDialogVisible.value = true
}
const closeScanDialog = () => {
  scanDialogVisible.value = false
}
const onScanCreated = async () => {
  await props.getProjectTag(props.currentPage, props.pageSize)
}

const del = (id: string) => {
  const deleteAsset = ref<boolean>(false)
  ElMessageBox({
    showCancelButton: true,
    cancelButtonText: t('common.cancel'),
    title: t('common.delete'),
    draggable: true,
    message: () =>
      h('div', { style: { display: 'flex', alignItems: 'center' } }, [
        h('p', { style: { margin: '0 10px 0 0' } }, t('task.delAsset')),
        h(ElSwitch, {
          modelValue: deleteAsset.value,
          'onUpdate:modelValue': (val: boolean) => {
            deleteAsset.value = val
          }
        })
      ])
  })
    .then(async () => {
      await deleteProjectApi([id], deleteAsset.value)
      ElMessage.success(t('common.success'))
      await props.getProjectTag(props.currentPage, props.pageSize)
    })
    .catch(() => {
      // cancelled
    })
}

const action = (id: string) => {
  push(`/project-management/project-detail?id=${id}`)
}

const editIcon = useIcon({ icon: 'uil:edit' })
const delIcon = useIcon({ icon: 'material-symbols:delete-outline' })
const dataIcon = useIcon({ icon: 'carbon:data-vis-1' })

const handleCommand = (command: any) => {
  if (command?.type === 'edit') {
    edit(command.id)
  } else if (command?.type === 'del') {
    del(command.id)
  } else if (command?.type === 'scan') {
    openScan(command.id, command.name || '')
  } else if (command?.id) {
    action(command.id)
  }
}

const sortedItems = computed(() => sortProjectItems(props.tableDataList, props.sortBy))

const localPage = ref(props.currentPage)
const localPageSize = ref(props.pageSize)
watch(
  () => props.currentPage,
  (v) => {
    localPage.value = v
  }
)
watch(
  () => props.pageSize,
  (v) => {
    localPageSize.value = v
  }
)

const handlePageChange = () => {
  emit('page-change', localPage.value, localPageSize.value)
}

const localSelectedRows = ref<(string | number)[]>([...props.selectedRows])
const isAllSelected = ref(false)

watch(localSelectedRows, (newVal) => {
  if (JSON.stringify(newVal) !== JSON.stringify(props.selectedRows)) {
    emit('update:selectedRows', newVal)
  }
  isAllSelected.value =
    props.tableDataList.length > 0 && newVal.length === props.tableDataList.length
})

watch(
  () => props.selectedRows,
  (newVal) => {
    localSelectedRows.value = [...newVal]
  }
)

watch(
  () => props.tableDataList,
  (newVal) => {
    isAllSelected.value = newVal.length > 0 && localSelectedRows.value.length === newVal.length
  }
)

const toggleAllSelection = () => {
  if (isAllSelected.value) {
    localSelectedRows.value = props.tableDataList.map((item) => item.id)
  } else {
    localSelectedRows.value = []
  }
}

const toggleRowSelection = (id: string, checked: boolean) => {
  if (checked) {
    if (!localSelectedRows.value.includes(id)) {
      localSelectedRows.value = [...localSelectedRows.value, id]
    }
  } else {
    localSelectedRows.value = localSelectedRows.value.filter((item) => item !== id)
  }
}

const onTableSelectionChange = (rows: Recordable[]) => {
  localSelectedRows.value = rows.map((r) => r.id)
}

const fmtNum = (n?: number) => (n ?? 0).toLocaleString()
const monogramChar = (name?: string) => (name || '?').trim().charAt(0).toUpperCase() || '?'
const toneClass = (tag?: string, name?: string) => `tone-${tagColorType(tag || name)}`

// 0 待开始 1 运行中 2 暂停 3 完成 4 失败
const statusText = (s?: number) => {
  const map: Record<number, string> = {
    0: t('task.waitStart'),
    1: t('task.running'),
    2: t('task.stop'),
    3: t('task.finish'),
    4: t('task.failed')
  }
  return map[Number(s)] ?? '-'
}
const statusType = (s?: number): any => {
  const map: Record<number, string> = {
    0: 'info',
    1: 'primary',
    2: 'warning',
    3: 'success',
    4: 'danger'
  }
  return map[Number(s)] ?? 'info'
}
</script>

<template>
  <div v-loading="loading" class="project-list-wrap">
    <div v-if="multipleSelection && viewMode === 'card'" class="project-select-all">
      <ElCheckbox v-model="isAllSelected" @change="toggleAllSelection">
        {{ t('common.selectAll') }}
      </ElCheckbox>
    </div>

    <ElEmpty v-if="!loading && sortedItems.length === 0" :description="t('common.noData')" />

    <div v-else-if="viewMode === 'card'" class="project-grid">
      <div
        v-for="row in sortedItems"
        :key="row.id"
        class="project-card"
        :class="{ 'is-selected': multipleSelection && localSelectedRows.includes(row.id) }"
        @click="action(row.id)"
      >
        <div class="project-card__head">
          <ElCheckbox
            v-if="multipleSelection"
            :model-value="localSelectedRows.includes(row.id)"
            class="project-card__check"
            @change="(val) => toggleRowSelection(row.id, Boolean(val))"
            @click.stop
          />
          <ElAvatar v-if="row.logo" :src="row.logo" :size="36" shape="square" fit="cover" />
          <div v-else class="proj-monogram" :class="toneClass(row.tag, row.name)">
            {{ monogramChar(row.name) }}
          </div>
          <div class="project-card__title-wrap">
            <div class="project-card__name" :title="row.name">{{ row.name }}</div>
            <ElTag v-if="showTag && row.tag" size="small" effect="plain" class="project-card__tag">
              {{ row.tag }}
            </ElTag>
          </div>
          <div class="project-card__ops" @click.stop>
            <ElTooltip :content="t('project.newScan')" placement="top">
              <ElButton
                link
                type="primary"
                size="small"
                :icon="VideoPlay"
                @click="openScan(row.id, row.name)"
              />
            </ElTooltip>
            <ElDropdown trigger="click" @command="handleCommand">
              <ElButton link size="small" :icon="MoreFilled" class="project-card__more" />
              <template #dropdown>
                <ElDropdownMenu>
                  <ElDropdownItem :command="{ type: 'scan', id: row.id, name: row.name }">
                    {{ t('project.newScan') }}
                  </ElDropdownItem>
                  <ElDropdownItem :icon="editIcon" :command="{ type: 'edit', id: row.id }">
                    {{ t('common.edit') }}
                  </ElDropdownItem>
                  <ElDropdownItem :icon="dataIcon" :command="{ type: 'aggregation', id: row.id }">
                    {{ t('project.aggregation') }}
                  </ElDropdownItem>
                  <ElDropdownItem divided :icon="delIcon" :command="{ type: 'del', id: row.id }">
                    {{ t('common.delete') }}
                  </ElDropdownItem>
                </ElDropdownMenu>
              </template>
            </ElDropdown>
          </div>
        </div>

        <div class="project-card__kpis">
          <div class="project-kpi">
            <span class="project-kpi__label">{{ t('project.totalAssets') }}</span>
            <span class="project-kpi__val">{{ fmtNum(row.AssetCount) }}</span>
          </div>
          <div class="project-kpi">
            <span class="project-kpi__label">{{ t('project.taskCount') }}</span>
            <span class="project-kpi__val">
              {{ fmtNum(row.taskCount) }}
              <span v-if="(row.runningTasks ?? 0) > 0" class="project-kpi__run">
                · {{ t('task.running') }} {{ row.runningTasks }}
              </span>
            </span>
          </div>
        </div>

        <div class="project-card__foot">
          <template v-if="row.lastTaskAt">
            <span class="project-card__time">
              {{ t('project.lastScan') }} {{ String(row.lastTaskAt).slice(5, 16) }}
            </span>
            <ElTag size="small" effect="light" round :type="statusType(row.lastTaskStatus)">
              {{ statusText(row.lastTaskStatus) }}
            </ElTag>
          </template>
          <span v-else class="project-card__empty">{{ t('project.noScanYet') }}</span>
        </div>
      </div>
    </div>

    <ElTable
      v-else
      :data="sortedItems"
      border
      stripe
      row-key="id"
      @selection-change="onTableSelectionChange"
    >
      <ElTableColumn v-if="multipleSelection" type="selection" width="48" />
      <ElTableColumn :label="t('project.projectName')" min-width="260">
        <template #default="{ row }">
          <div class="proj-table-name" @click="action(row.id)">
            <span class="proj-monogram is-sm" :class="toneClass(row.tag, row.name)">
              {{ monogramChar(row.name) }}
            </span>
            <span class="proj-table-link" :title="row.name">{{ row.name }}</span>
          </div>
        </template>
      </ElTableColumn>
      <ElTableColumn label="TAG" width="130">
        <template #default="{ row }">
          <ElTag v-if="row.tag" size="small" effect="plain">{{ row.tag }}</ElTag>
          <span v-else class="muted-dash">—</span>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('project.totalAssets')" width="120" align="right">
        <template #default="{ row }">
          <span class="num-cell">{{ fmtNum(row.AssetCount) }}</span>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('project.taskCount')" width="105" align="right">
        <template #default="{ row }">
          <span class="num-cell">{{ fmtNum(row.taskCount) }}</span>
          <ElTag
            v-if="(row.runningTasks ?? 0) > 0"
            size="small"
            type="primary"
            effect="light"
            class="ml-6px"
          >
            {{ row.runningTasks }}
          </ElTag>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('project.lastScan')" width="195">
        <template #default="{ row }">
          <div v-if="row.lastTaskAt" class="last-scan-cell">
            <span class="num-cell">{{ String(row.lastTaskAt).slice(5, 16) }}</span>
            <ElTag size="small" effect="light" round :type="statusType(row.lastTaskStatus)">
              {{ statusText(row.lastTaskStatus) }}
            </ElTag>
          </div>
          <span v-else class="muted-dash">{{ t('project.noScanYet') }}</span>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('projectDetail.action')" width="250" fixed="right">
        <template #default="{ row }">
          <div class="proj-table-ops">
            <ElButton link type="primary" size="small" @click="openScan(row.id, row.name)">
              {{ t('project.newScan') }}
            </ElButton>
            <ElButton link type="primary" size="small" @click="action(row.id)">
              {{ t('common.view') }}
            </ElButton>
            <ElButton link size="small" @click="edit(row.id)">
              {{ t('common.edit') }}
            </ElButton>
            <ElButton link type="danger" size="small" @click="del(row.id)">
              {{ t('common.delete') }}
            </ElButton>
          </div>
        </template>
      </ElTableColumn>
    </ElTable>

    <div class="project-pagination">
      <ElPagination
        v-if="total > 0"
        v-model:current-page="localPage"
        v-model:page-size="localPageSize"
        :page-sizes="[50, 70, 100, 200, 400]"
        background
        layout="total, sizes, prev, pager, next, jumper"
        :total="total"
        @size-change="handlePageChange"
        @current-change="handlePageChange"
      />
    </div>
  </div>

  <Dialog
    v-model="dialogVisible"
    :title="t('common.edit')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
  >
    <AddProject
      v-if="dialogVisible"
      :closeDialog="closeDialog"
      :projectid="ProjectId"
      :getProjectData="props.getProjectTag"
      :schedule="false"
    />
  </Dialog>
  <Dialog
    v-model="scanDialogVisible"
    :title="t('project.newScan')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
  >
    <AddTask
      v-if="scanDialogVisible"
      :closeDialog="closeScanDialog"
      :getList="onScanCreated"
      :create="true"
      :schedule="false"
      taskid=""
      tp="scan"
      :targetIds="[]"
      :initialProjectId="scanProjectId"
      :initialProjectName="scanProjectName"
    />
  </Dialog>
</template>

<style scoped>
.project-select-all {
  margin-bottom: 10px;
}
.project-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 14px;
}
.project-card {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 16px;
  line-height: 1.45;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-light);
  border-radius: 10px;
  cursor: pointer;
  transition:
    border-color 0.18s ease,
    box-shadow 0.18s ease,
    transform 0.18s ease;
  min-width: 0;
}
.project-card:hover {
  border-color: var(--el-color-primary-light-5);
  box-shadow: var(--el-box-shadow-light);
  transform: translateY(-1px);
}
.project-card.is-selected {
  border-color: var(--el-color-primary);
  box-shadow: 0 0 0 1px var(--el-color-primary-light-5);
}
.project-card__head {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.project-card__check {
  margin-right: 0;
  flex: none;
}
.proj-monogram {
  width: 36px;
  height: 36px;
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: 8px;
  font-size: 15px;
  font-weight: 700;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
  border: 1px solid var(--el-color-primary-light-7);
}
.proj-monogram.is-sm {
  width: 24px;
  height: 24px;
  border-radius: 6px;
  font-size: 12px;
}
.proj-monogram.tone-success {
  background: var(--el-color-success-light-9);
  color: var(--el-color-success);
  border-color: var(--el-color-success-light-7);
}
.proj-monogram.tone-warning {
  background: var(--el-color-warning-light-9);
  color: var(--el-color-warning);
  border-color: var(--el-color-warning-light-7);
}
.proj-monogram.tone-danger {
  background: var(--el-color-danger-light-9);
  color: var(--el-color-danger);
  border-color: var(--el-color-danger-light-7);
}
.proj-monogram.tone-info {
  background: var(--el-fill-color-light);
  color: var(--el-text-color-regular);
  border-color: var(--el-border-color);
}
.project-card__title-wrap {
  flex: 1 1 0%;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
}
.project-card__name {
  width: 100%;
  font-size: 14.5px;
  font-weight: 600;
  line-height: 1.35;
  color: var(--el-text-color-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.project-card__tag {
  height: 20px;
  line-height: 18px;
  padding: 0 6px;
  font-size: 11px;
}
.project-card__ops {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex: none;
  opacity: 0.85;
  transition: opacity 0.15s ease;
}
.project-card__ops :deep(.el-button) {
  width: 26px;
  height: 26px;
  padding: 0;
  border-radius: 6px;
  font-size: 14px;
}
.project-card__ops :deep(.el-button:hover) {
  background: var(--el-fill-color-light);
}
.project-card:hover .project-card__ops {
  opacity: 1;
}
.project-card__more {
  color: var(--el-text-color-secondary);
}
.project-card__kpis {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}
.project-kpi {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 10px;
  border-radius: 7px;
  background: var(--el-fill-color-light);
}
.project-kpi__label {
  font-size: 11.5px;
  line-height: 1.3;
  color: var(--el-text-color-secondary);
}
.project-kpi__val {
  font-size: 16px;
  line-height: 1.25;
  font-weight: 700;
  color: var(--el-text-color-primary);
  font-variant-numeric: tabular-nums;
}
.project-kpi__run {
  font-size: 11px;
  line-height: 1.3;
  font-weight: 500;
  color: var(--el-color-primary);
}
.project-card__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--el-border-color-extra-light);
  min-height: 28px;
}
.project-card__time {
  font-size: 12px;
  line-height: 1.4;
  color: var(--el-text-color-secondary);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.project-card__empty {
  font-size: 12px;
  line-height: 1.4;
  color: var(--el-text-color-placeholder);
}
.proj-table-name {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  min-width: 0;
}
.proj-table-link {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
  color: var(--el-color-primary);
}
.proj-table-name:hover .proj-table-link {
  text-decoration: underline;
}
.proj-table-ops {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}
.proj-table-ops :deep(.el-button + .el-button) {
  margin-left: 0;
}
.num-cell {
  font-variant-numeric: tabular-nums;
}
.last-scan-cell {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.muted-dash {
  color: var(--el-text-color-placeholder);
}
.project-pagination {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}
</style>
