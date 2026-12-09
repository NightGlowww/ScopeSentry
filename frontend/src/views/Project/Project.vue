<script setup lang="tsx">
import { ContentWrap } from '@/components/ContentWrap'
import {
  ElButton,
  ElButtonGroup,
  ElDropdown,
  ElDropdownItem,
  ElDropdownMenu,
  ElIcon,
  ElInput,
  ElMessage,
  ElMessageBox,
  ElOption,
  ElSelect,
  ElSwitch,
  ElTabPane,
  ElTabs,
  ElTooltip
} from 'element-plus'
import { ArrowDown, Delete, Grid, List, Plus, Search } from '@element-plus/icons-vue'
import ProjectList from './components/ProjectList.vue'
import AddProject from './components/AddProject.vue'
import { useI18n } from '@/hooks/web/useI18n'
import { computed, h, ref, watch } from 'vue'
import { Dialog } from '@/components/Dialog'
import { deleteProjectApi, getProjectDataApi } from '@/api/project'
import { sortedProjectTags, type ProjectSortKey } from '@/utils/projectTask'

const { t } = useI18n()
const VIEW_MODE_KEY = 'ss_project_view_mode'
const storedView = typeof localStorage !== 'undefined' ? localStorage.getItem(VIEW_MODE_KEY) : null

const allProjectData = ref<Record<string, any[]>>({})
const tagNum = ref<Record<string, number>>({})
const activeTag = ref('All')
const projectListLoading = ref(false)
const loading = ref(false)
const search = ref('')
const currentPage = ref(1)
const currentpageSize = ref(50)
const viewMode = ref<'card' | 'table'>(storedView === 'table' ? 'table' : 'card')
const sortBy = ref<ProjectSortKey>('asset_desc')
const multipleSelection = ref(false)
const selectedRowIds = ref<(string | number)[]>([])
const dialogVisible = ref(false)

watch(viewMode, (mode) => {
  try {
    localStorage.setItem(VIEW_MODE_KEY, mode)
  } catch {
    // ignore storage quota errors
  }
})

watch(multipleSelection, (enabled) => {
  if (!enabled) {
    selectedRowIds.value = []
  }
})

const tabNames = computed(() => sortedProjectTags(tagNum.value))
const activeProjects = computed(() => allProjectData.value[activeTag.value] || [])
const activeTotal = computed(() => tagNum.value[activeTag.value] ?? 0)

const getProjectTag = async (pageIndex: number, pageSize: number) => {
  if (pageIndex === 0) {
    pageIndex = currentPage.value
    pageSize = currentpageSize.value
  } else {
    currentPage.value = pageIndex
    currentpageSize.value = pageSize
  }
  projectListLoading.value = true
  try {
    const res = await getProjectDataApi(search.value.trim(), pageIndex, pageSize)
    allProjectData.value = res.data?.result || {}
    tagNum.value = res.data?.tag || {}
    if (activeTag.value !== 'All' && tagNum.value[activeTag.value] === undefined) {
      activeTag.value = 'All'
    }
  } catch (error) {
    console.error('An error occurred:', error)
  } finally {
    projectListLoading.value = false
  }
}

const handleSearch = async () => {
  loading.value = true
  try {
    selectedRowIds.value = []
    await getProjectTag(1, currentpageSize.value)
  } finally {
    loading.value = false
  }
}
handleSearch()

const onTabChange = () => {
  selectedRowIds.value = []
  if (currentPage.value !== 1) {
    getProjectTag(1, currentpageSize.value)
  }
}

const onPageChange = (pageIndex: number, pageSize: number) => {
  selectedRowIds.value = []
  getProjectTag(pageIndex, pageSize)
}

const addProject = () => {
  dialogVisible.value = true
}
const closeDialog = () => {
  dialogVisible.value = false
}

const delSelect = async () => {
  if (selectedRowIds.value.length === 0) {
    ElMessage.warning(t('project.selectFirst'))
    return
  }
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
      await deleteProjectApi(
        selectedRowIds.value.map((x) => String(x)),
        deleteAsset.value
      )
      selectedRowIds.value = []
      ElMessage.success(t('common.success'))
      await getProjectTag(currentPage.value, currentpageSize.value)
    })
    .catch(() => {
      // cancelled by user
    })
}
</script>

<template>
  <ContentWrap>
    <div class="project-toolbar">
      <div class="project-toolbar__search">
        <ElInput
          v-model="search"
          class="project-toolbar__input"
          :prefix-icon="Search"
          :placeholder="t('project.searchPlaceholder')"
          clearable
          @keyup.enter="handleSearch"
          @clear="handleSearch"
        />
        <ElButton :loading="loading" @click="handleSearch">
          {{ t('common.search') }}
        </ElButton>
      </div>
      <div class="project-toolbar__actions">
        <ElSelect v-model="sortBy" class="project-toolbar__sort" :aria-label="t('project.sortBy')">
          <ElOption value="asset_desc" :label="t('project.sortAssets')" />
          <ElOption value="task_desc" :label="t('project.sortTasks')" />
          <ElOption value="recent_desc" :label="t('project.sortRecent')" />
          <ElOption value="name_asc" :label="t('project.sortName')" />
        </ElSelect>

        <ElButtonGroup>
          <ElTooltip :content="t('project.viewCard')" placement="top">
            <ElButton
              :type="viewMode === 'card' ? 'primary' : 'default'"
              :plain="viewMode !== 'card'"
              :icon="Grid"
              @click="viewMode = 'card'"
            />
          </ElTooltip>
          <ElTooltip :content="t('project.viewTable')" placement="top">
            <ElButton
              :type="viewMode === 'table' ? 'primary' : 'default'"
              :plain="viewMode !== 'table'"
              :icon="List"
              @click="viewMode = 'table'"
            />
          </ElTooltip>
        </ElButtonGroup>

        <span class="project-toolbar__switch">
          <span>{{ t('common.multipleSelection') }}</span>
          <ElSwitch v-model="multipleSelection" size="small" />
        </span>

        <ElDropdown v-if="multipleSelection" trigger="click">
          <ElButton plain>
            {{ t('common.operation') }}
            <ElIcon class="el-icon--right"><ArrowDown /></ElIcon>
          </ElButton>
          <template #dropdown>
            <ElDropdownMenu>
              <ElDropdownItem :icon="Delete" @click="delSelect">
                {{ t('project.deleteSelectedCount', { n: selectedRowIds.length }) }}
              </ElDropdownItem>
            </ElDropdownMenu>
          </template>
        </ElDropdown>

        <ElButton type="primary" :icon="Plus" @click="addProject">
          {{ t('project.addProject') }}
        </ElButton>
      </div>
    </div>

    <ElTabs v-model="activeTag" class="project-tabs" @tab-change="onTabChange">
      <ElTabPane name="All" :label="`${t('common.all')} (${tagNum['All'] ?? 0})`" />
      <ElTabPane
        v-for="tagName in tabNames"
        :key="tagName"
        :name="tagName"
        :label="`${tagName} (${tagNum[tagName] ?? 0})`"
      />
    </ElTabs>

    <ProjectList
      :tableDataList="activeProjects"
      :getProjectTag="getProjectTag"
      :total="activeTotal"
      :currentPage="currentPage"
      :pageSize="currentpageSize"
      :loading="projectListLoading"
      :viewMode="viewMode"
      :sortBy="sortBy"
      :showTag="activeTag === 'All'"
      :multipleSelection="multipleSelection"
      v-model:selectedRows="selectedRowIds"
      @page-change="onPageChange"
    />
  </ContentWrap>

  <Dialog
    v-model="dialogVisible"
    :title="t('project.addProject')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
  >
    <AddProject
      :closeDialog="closeDialog"
      projectid=""
      :getProjectData="getProjectTag"
      :schedule="false"
    />
  </Dialog>
</template>

<style scoped>
.project-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}
.project-toolbar__search {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.project-toolbar__input {
  width: 280px;
}
.project-toolbar__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}
.project-toolbar__sort {
  width: 142px;
}
.project-toolbar__switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--el-text-color-regular);
  font-size: 13px;
}
.project-tabs {
  margin-bottom: 12px;
}
.project-tabs :deep(.el-tabs__header) {
  margin-bottom: 0;
}
</style>
