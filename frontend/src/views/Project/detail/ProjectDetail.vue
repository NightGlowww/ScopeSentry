<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from '@/hooks/web/useI18n'
import {
  ElButton,
  ElDialog,
  ElMessage,
  ElMessageBox,
  ElPopover,
  ElTabPane,
  ElTabs,
  ElTag
} from 'element-plus'
import { ArrowLeft, Delete, Edit, VideoPlay } from '@element-plus/icons-vue'
import { useRoute, useRouter } from 'vue-router'
import AddProject from '../components/AddProject.vue'
import AddTask from '../../Task/components/AddTask.vue'
import { deleteProjectApi } from '@/api/project'
import { getTaskDataApi } from '@/api/task'
import { getProjectAssetCountApi, getProjectInfoApi } from '@/api/ProjectAggregation'
import { tagColorType } from '@/utils/tagColor'
import Dashboard from './components/Dashboard.vue'
import Subdomain from './components/Subdomain.vue'
import Port from './components/Port.vue'
import Service from './components/Service.vue'
import Tasks from './components/Tasks.vue'
import Vulns from './components/Vulns.vue'

const { t } = useI18n()
const { t: tp } = useI18n('projectDetail')
const { query } = useRoute()
const projectId = String(query.id || '')

const info = ref<any>(null)
const counts = ref<any>(null)
const taskTotal = ref<number>(0)
const activeTab = ref('overview')
const fmtNum = (n?: number) => (n ?? 0).toLocaleString()
const router = useRouter()
const editVisible = ref(false)
const scanVisible = ref(false)
const tasksRef = ref<InstanceType<typeof Tasks> | null>(null)

const monogram = computed(() => (info.value?.name || '?').trim().charAt(0).toUpperCase() || '?')
const toneClass = computed(() => `tone-${tagColorType(info.value?.tag || info.value?.name)}`)

const refresh = async () => {
  if (!projectId) return
  try {
    const [i, c, tk] = await Promise.allSettled([
      getProjectInfoApi(projectId),
      getProjectAssetCountApi(projectId),
      getTaskDataApi('', 1, 1, undefined, undefined, projectId)
    ])
    if (i.status === 'fulfilled') info.value = i.value.data
    if (c.status === 'fulfilled') counts.value = c.value.data
    if (tk.status === 'fulfilled') taskTotal.value = tk.value.data?.total ?? 0
  } catch {
    // non-fatal header load
  }
}

const closeEdit = () => {
  editVisible.value = false
  refresh()
}
const closeScan = () => {
  scanVisible.value = false
}
const onScanCreated = async () => {
  await refresh()
  await tasksRef.value?.load()
}
const goBack = () => {
  router.push('/project-management/index')
}
const onDelete = async () => {
  try {
    await ElMessageBox.confirm(
      tp('deleteConfirm', { name: info.value?.name || projectId }),
      tp('deleteTitle'),
      { type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await deleteProjectApi([projectId], false)
    ElMessage.success(tp('deleteSuccess'))
    router.push('/project-management/index')
  } catch (e: any) {
    ElMessage.error(e?.message || tp('deleteFailed'))
  }
}
onMounted(refresh)
</script>

<template>
  <div class="project-detail-page">
    <div v-if="info" class="project-head">
      <div class="head-top">
        <div class="head-title">
          <ElButton link :icon="ArrowLeft" class="btn-back" @click="goBack">
            {{ tp('backToProjects') }}
          </ElButton>
          <span class="head-sep" aria-hidden="true">/</span>
          <span class="head-monogram" :class="toneClass">{{ monogram }}</span>
          <span class="pname" :title="info.name">{{ info.name }}</span>
          <ElTag v-if="info.tag" size="small" effect="plain" class="tag-src">{{ info.tag }}</ElTag>
          <ElTag v-if="info.scheduledTasks" size="small" type="success" effect="plain">
            {{ tp('scheduledTag', { hour: info.hour }) }}
          </ElTag>
          <ElTag v-else size="small" type="info" effect="plain">{{ tp('manual') }}</ElTag>
          <span v-if="info.scheduledTasks && info.next_time" class="next-time">
            {{ tp('nextRun', { time: info.next_time }) }}
          </span>
        </div>
        <div class="head-actions">
          <ElButton type="primary" size="small" :icon="VideoPlay" @click="scanVisible = true">
            {{ tp('scanProject') }}
          </ElButton>
          <ElButton size="small" :icon="Edit" @click="editVisible = true">
            {{ tp('editProject') }}
          </ElButton>
          <ElButton
            size="small"
            type="danger"
            text
            :icon="Delete"
            class="btn-del"
            @click="onDelete"
          >
            {{ tp('deleteProject') }}
          </ElButton>
        </div>
      </div>

      <div class="head-scope">
        <span class="scope-label">{{ tp('scopeLabel') }}</span>
        <span class="scope-count">{{
          tp('rootDomainCount', { n: (info.root_domains || []).length })
        }}</span>
        <template v-if="(info.root_domains || []).length">
          <ElTag
            v-for="d in (info.root_domains || []).slice(0, 5)"
            :key="d"
            size="small"
            effect="plain"
            class="scope-tag"
          >
            {{ d }}
          </ElTag>
          <ElPopover
            v-if="(info.root_domains || []).length > 5"
            placement="bottom-start"
            :width="460"
            trigger="click"
          >
            <template #reference>
              <ElButton link type="primary" size="small" class="scope-more">
                {{ tp('moreCount', { n: (info.root_domains || []).length - 5 }) }}
              </ElButton>
            </template>
            <div class="scope-pop">
              <div v-for="d in info.root_domains" :key="d">{{ d }}</div>
            </div>
          </ElPopover>
        </template>
        <span v-else class="muted">{{ tp('scopeEmpty') }}</span>
      </div>

      <div v-if="counts" class="head-stats">
        <button type="button" class="stat-tile" @click="activeTab = 'overview'">
          <span class="stat-tile__label">{{ tp('statAsset') }}</span>
          <b class="stat-tile__val">{{ fmtNum(counts.assetCount) }}</b>
        </button>
        <button type="button" class="stat-tile" @click="activeTab = 'subdomain'">
          <span class="stat-tile__label">{{ tp('statSubdomain') }}</span>
          <b class="stat-tile__val">{{ fmtNum(counts.subdomainCount) }}</b>
        </button>
        <button type="button" class="stat-tile" @click="activeTab = 'overview'">
          <span class="stat-tile__label">{{ tp('statUrl') }}</span>
          <b class="stat-tile__val">{{ fmtNum(counts.urlCount) }}</b>
        </button>
        <button type="button" class="stat-tile" @click="activeTab = 'vulns'">
          <span class="stat-tile__label">{{ tp('statVuln') }}</span>
          <b class="stat-tile__val" :class="{ hot: (counts.vulCount ?? 0) > 0 }">
            {{ fmtNum(counts.vulCount) }}
          </b>
        </button>
        <button type="button" class="stat-tile" @click="activeTab = 'overview'">
          <span class="stat-tile__label">{{ tp('statSensitive') }}</span>
          <b class="stat-tile__val">{{ fmtNum(counts.sensitiveCount) }}</b>
        </button>
        <button type="button" class="stat-tile" @click="activeTab = 'tasks'">
          <span class="stat-tile__label">{{ tp('statTasks') }}</span>
          <b class="stat-tile__val">{{ fmtNum(taskTotal) }}</b>
        </button>
      </div>
    </div>

    <ElDialog v-model="editVisible" :title="tp('editProject')" width="640px">
      <AddProject
        v-if="editVisible"
        :closeDialog="closeEdit"
        :projectid="projectId"
        :getProjectData="() => {}"
        :schedule="true"
      />
    </ElDialog>
    <ElDialog v-model="scanVisible" :title="tp('scanProject')" width="820px">
      <AddTask
        v-if="scanVisible"
        :closeDialog="closeScan"
        :getList="onScanCreated"
        :create="true"
        :schedule="false"
        taskid=""
        tp="scan"
        :targetIds="[]"
        :initialProjectId="projectId"
        :initialProjectName="info?.name || ''"
      />
    </ElDialog>

    <div class="detail-body">
      <ElTabs v-model="activeTab" class="detail-tabs">
        <ElTabPane name="overview" :label="t('project.overview')">
          <Dashboard />
        </ElTabPane>
        <ElTabPane
          name="subdomain"
          :label="
            counts
              ? `${t('subdomain.subdomainName')} (${fmtNum(counts.subdomainCount)})`
              : t('subdomain.subdomainName')
          "
        >
          <Subdomain />
        </ElTabPane>
        <ElTabPane name="port" :label="t('asset.port')">
          <Port />
        </ElTabPane>
        <ElTabPane name="service" :label="t('asset.service')">
          <Service />
        </ElTabPane>
        <ElTabPane
          name="vulns"
          :label="
            counts
              ? `${t('assetOverview.vulnerability')} (${fmtNum(counts.vulCount)})`
              : t('assetOverview.vulnerability')
          "
        >
          <Vulns />
        </ElTabPane>
        <ElTabPane name="tasks" :label="`${tp('tasksTab')} (${fmtNum(taskTotal)})`">
          <Tasks ref="tasksRef" @updated="refresh" />
        </ElTabPane>
      </ElTabs>
    </div>
  </div>
</template>

<style scoped>
.project-detail-page {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.project-head {
  padding: 16px 20px;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
}
.head-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
}
.head-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}
.btn-back {
  padding: 2px 4px;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}
.btn-back:hover {
  color: var(--el-color-primary);
}
.head-sep {
  color: var(--el-border-color);
  font-size: 13px;
}
.head-monogram {
  width: 28px;
  height: 28px;
  border-radius: 7px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 13px;
  font-weight: 700;
  flex: none;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
  border: 1px solid var(--el-color-primary-light-7);
}
.head-monogram.tone-success {
  background: var(--el-color-success-light-9);
  color: var(--el-color-success);
  border-color: var(--el-color-success-light-7);
}
.head-monogram.tone-warning {
  background: var(--el-color-warning-light-9);
  color: var(--el-color-warning);
  border-color: var(--el-color-warning-light-7);
}
.head-monogram.tone-danger {
  background: var(--el-color-danger-light-9);
  color: var(--el-color-danger);
  border-color: var(--el-color-danger-light-7);
}
.head-monogram.tone-info {
  background: var(--el-fill-color-light);
  color: var(--el-text-color-regular);
  border-color: var(--el-border-color);
}
.pname {
  font-size: 18px;
  font-weight: 700;
  letter-spacing: 0.1px;
  max-width: 520px;
  color: var(--el-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tag-src {
  font-weight: 500;
}
.next-time {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  font-variant-numeric: tabular-nums;
}
.head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}
.btn-del {
  padding: 5px 8px;
}
.btn-del:hover {
  background: var(--el-color-danger-light-9);
}

.head-scope {
  margin-top: 10px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.scope-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--el-text-color-regular);
}
.scope-count {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-right: 2px;
}
.scope-tag {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
}
.scope-more {
  font-size: 12px;
  height: auto;
}
.scope-pop {
  max-height: 260px;
  overflow: auto;
  font-size: 12px;
  line-height: 1.9;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.muted {
  font-size: 12px;
  color: var(--el-text-color-placeholder);
}

.head-stats {
  margin-top: 14px;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
  gap: 8px;
}
.stat-tile {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  padding: 8px 12px;
  border-radius: 8px;
  background: var(--el-fill-color-lighter);
  border: 1px solid transparent;
  cursor: pointer;
  text-align: left;
  transition:
    background-color 0.15s ease,
    border-color 0.15s ease;
}
.stat-tile:hover {
  background: var(--el-fill-color-light);
  border-color: var(--el-border-color);
}
.stat-tile__label {
  font-size: 11px;
  color: var(--el-text-color-secondary);
}
.stat-tile__val {
  font-size: 18px;
  font-weight: 700;
  color: var(--el-text-color-primary);
  font-variant-numeric: tabular-nums;
  line-height: 1.25;
}
.stat-tile__val.hot {
  color: var(--el-color-danger);
}

.detail-body {
  padding: 8px 20px 18px;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
}
.detail-tabs :deep(.el-tabs__header) {
  margin-bottom: 14px;
}
.detail-tabs :deep(.el-tabs__item) {
  font-size: 13.5px;
}
</style>
