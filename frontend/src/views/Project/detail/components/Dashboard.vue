<script setup lang="tsx">
import { useI18n } from '@/hooks/web/useI18n'
import { reactive, ref } from 'vue'
import type { Ref } from 'vue'
import { Echart } from '@/components/Echart'
import {
  ElAlert,
  ElCard,
  ElSkeleton,
  ElSpace,
  ElTable,
  ElTableColumn,
  ElTag,
  ElText
} from 'element-plus'
import { useRoute } from 'vue-router'
import { getProjectVulDataApi, getProjectVulLevelCountApi } from '@/api/ProjectAggregation'
import type { EChartsOption } from 'echarts'
import {
  getAssetStatisticsappApi,
  getAssetStatisticsPortApi,
  getAssetStatisticsTitleApi,
  getAssetStatisticsTypeApi
} from '@/api/asset'

const { t } = useI18n()
const { query } = useRoute()
const overviewError = ref(false)

const levelMap: Record<string, { color: string; flag: string }> = {
  critical: { color: '#E74C3C', flag: t('poc.critical') },
  high: { color: '#F39C12', flag: t('poc.high') },
  medium: { color: '#F1C40F', flag: t('poc.medium') },
  low: { color: '#3498DB', flag: t('poc.low') },
  info: { color: '#2ECC71', flag: t('poc.info') },
  unknown: { color: '#95A5A6', flag: t('poc.unknown') }
}

const getVulTagType = (level: string): any => {
  switch (level) {
    case 'critical':
      return 'danger'
    case 'high':
      return 'warning'
    case 'medium':
      return 'primary'
    case 'low':
      return 'success'
    default:
      return 'info'
  }
}

const getVulLevelName = (level: string) => levelMap[level]?.flag ?? level ?? ''

const vulLevelloading = ref(false)
const vulLevelEmpty = ref(true)
const chartOptions: EChartsOption = reactive({
  tooltip: {
    trigger: 'item'
  },
  legend: {
    orient: 'horizontal',
    bottom: '8%',
    textStyle: {
      fontSize: 11,
      fontWeight: 'bold',
      color: '#8c939d'
    }
  },
  series: [
    {
      name: 'Vulnerability',
      type: 'pie',
      center: ['50%', '38%'],
      radius: ['36%', '66%'],
      avoidLabelOverlap: false,
      padAngle: 4,
      itemStyle: {
        borderRadius: 8
      },
      label: {
        show: false,
        position: 'center'
      },
      emphasis: {
        label: {
          show: true,
          fontSize: 11,
          fontWeight: 'bold'
        }
      },
      labelLine: {
        show: false
      },
      data: []
    }
  ]
})

const getProjectVulLevelInfo = async () => {
  vulLevelloading.value = true
  try {
    const res = await getProjectVulLevelCountApi(query.id as string)
    const list = Array.isArray(res.data) ? res.data : []
    const chartData = list
      .map((item: any) => {
        if (item._id && item.count && levelMap[item._id]) {
          const { color, flag } = levelMap[item._id]
          return {
            value: item.count,
            name: flag,
            itemStyle: { color }
          }
        }
        return null
      })
      .filter(Boolean)
    ;(chartOptions.series as any)[0].data = chartData
    vulLevelEmpty.value = chartData.length === 0
  } catch {
    ;(chartOptions.series as any)[0].data = []
    vulLevelEmpty.value = true
    overviewError.value = true
  } finally {
    vulLevelloading.value = false
  }
}

interface VulData {
  time: string
  level: string
  vulname: string
  url: string
  matched: string
}
const projectVulDataLoading = ref(false)
const vulTableData = ref<VulData[]>([])
const getProjectVulData = async () => {
  projectVulDataLoading.value = true
  try {
    const res = await getProjectVulDataApi(query.id as string, { pageIndex: 1, pageSize: 50 })
    vulTableData.value = Array.isArray(res.data?.list) ? res.data.list : []
  } catch {
    vulTableData.value = []
    overviewError.value = true
  } finally {
    projectVulDataLoading.value = false
  }
}

const AssetstatisticsData: Ref<{
  Port: { value: number; number: number }[]
  Service: { value: string; number: number }[]
  Product: { value: string; number: number }[]
  Title: { value: string; number: number }[]
}> = ref({
  Port: [],
  Service: [],
  Product: [],
  Title: []
})
const projectStatisLoading = ref(false)
const filter = reactive<{ [key: string]: any }>({})

const loadAssetStatistics = async () => {
  filter.project = [query.id as string]
  const [portRes, serviceRes, productRes, titleRes] = await Promise.allSettled([
    getAssetStatisticsPortApi('', filter),
    getAssetStatisticsTypeApi('', filter),
    getAssetStatisticsappApi('', filter),
    getAssetStatisticsTitleApi('', filter)
  ])
  const pick = (res: any, key: string) =>
    res.status === 'fulfilled' && Array.isArray(res.value?.data?.[key]) ? res.value.data[key] : []

  AssetstatisticsData.value.Port = pick(portRes, 'Port')
  AssetstatisticsData.value.Service = pick(serviceRes, 'Service')
  AssetstatisticsData.value.Product = pick(productRes, 'Product')
  AssetstatisticsData.value.Title = pick(titleRes, 'Title')
}

const getAssetstatistics = async () => {
  projectStatisLoading.value = true
  try {
    await loadAssetStatistics()
  } finally {
    projectStatisLoading.value = false
  }
}

const maxBarCount = (rows: { number: number }[]) =>
  rows.reduce((m, r) => Math.max(m, r.number || 0), 1)
const barWidthPct = (val: number, max: number) => `${Math.max(4, Math.round((val / max) * 100))}%`
const fmtNum = (n?: number) => (n ?? 0).toLocaleString()

const getAllApi = async () => {
  await Promise.allSettled([getProjectVulLevelInfo(), getProjectVulData(), getAssetstatistics()])
}
getAllApi()
</script>

<template>
  <div class="proj-overview">
    <ElAlert
      v-if="overviewError"
      type="error"
      :title="t('localization.requestFailed')"
      :closable="false"
      show-icon
    />

    <ElCard shadow="never" class="overview-vuln-card">
      <template #header>
        <div class="overview-card-head">
          <span class="overview-card-head__title">{{ t('assetOverview.vulnerability') }}</span>
        </div>
      </template>

      <ElSkeleton :loading="vulLevelloading || projectVulDataLoading" animated>
        <div v-if="vulLevelEmpty && vulTableData.length === 0" class="overview-empty">
          <ElText type="info">{{ t('projectDetail.noVulnYet') }}</ElText>
          <span class="overview-empty__hint">{{ t('projectDetail.noVulnHint') }}</span>
        </div>

        <div v-else class="vuln-split">
          <div class="vuln-split__chart">
            <Echart v-if="!vulLevelEmpty" :options="chartOptions" :height="280" :width="240" />
          </div>
          <div class="vuln-split__table">
            <ElTable
              :data="vulTableData"
              :showHeader="false"
              :scrollbarAlwaysOn="true"
              :max-height="280"
              :empty-text="t('projectDetail.noVulnYet')"
            >
              <ElTableColumn width="84">
                <template #default="scope">
                  <ElTag :type="getVulTagType(scope.row.level)" size="small">
                    {{ getVulLevelName(scope.row.level) }}
                  </ElTag>
                </template>
              </ElTableColumn>
              <ElTableColumn :showOverflowTooltip="true" min-width="280">
                <template #default="scope">
                  <ElSpace>
                    <ElText>{{ scope.row.vulname }}</ElText>
                    <ElText type="info" size="small">
                      {{ scope.row.url ? scope.row.url : scope.row.matched }}
                    </ElText>
                  </ElSpace>
                </template>
              </ElTableColumn>
              <ElTableColumn width="165">
                <template #default="scope">
                  <span class="dist-row__num">{{ scope.row.time }}</span>
                </template>
              </ElTableColumn>
            </ElTable>
          </div>
        </div>
      </ElSkeleton>
    </ElCard>

    <ElSkeleton :loading="projectStatisLoading" animated>
      <div class="dist-grid">
        <ElCard shadow="never" class="dist-card">
          <template #header>
            <span class="overview-card-head__title">{{ t('asset.port') }}</span>
          </template>
          <div v-if="AssetstatisticsData.Port.length === 0" class="dist-empty">
            {{ t('common.noData') }}
          </div>
          <div v-else class="dist-list">
            <div
              v-for="portItem in AssetstatisticsData.Port"
              :key="portItem.value"
              class="dist-row"
            >
              <div class="dist-row__main">
                <ElTag effect="light" size="small" class="dist-tag-mono">{{
                  portItem.value
                }}</ElTag>
                <span class="dist-row__num">{{ fmtNum(portItem.number) }}</span>
              </div>
              <div class="dist-bar">
                <div
                  class="dist-bar__fill"
                  :style="{
                    width: barWidthPct(portItem.number, maxBarCount(AssetstatisticsData.Port))
                  }"
                ></div>
              </div>
            </div>
          </div>
        </ElCard>

        <ElCard shadow="never" class="dist-card">
          <template #header>
            <span class="overview-card-head__title">{{ t('asset.service') }}</span>
          </template>
          <div v-if="AssetstatisticsData.Service.length === 0" class="dist-empty">
            {{ t('common.noData') }}
          </div>
          <div v-else class="dist-list">
            <div
              v-for="serviceItem in AssetstatisticsData.Service"
              :key="serviceItem.value"
              class="dist-row"
            >
              <div class="dist-row__main">
                <ElTag effect="light" type="info" size="small">{{ serviceItem.value }}</ElTag>
                <span class="dist-row__num">{{ fmtNum(serviceItem.number) }}</span>
              </div>
              <div class="dist-bar">
                <div
                  class="dist-bar__fill is-info"
                  :style="{
                    width: barWidthPct(serviceItem.number, maxBarCount(AssetstatisticsData.Service))
                  }"
                ></div>
              </div>
            </div>
          </div>
        </ElCard>

        <ElCard shadow="never" class="dist-card">
          <template #header>
            <span class="overview-card-head__title">{{ t('asset.products') }}</span>
          </template>
          <div v-if="AssetstatisticsData.Product.length === 0" class="dist-empty">
            {{ t('common.noData') }}
          </div>
          <div v-else class="dist-list">
            <div
              v-for="productItem in AssetstatisticsData.Product"
              :key="productItem.value"
              class="dist-row"
            >
              <div class="dist-row__main">
                <ElTag effect="light" type="success" size="small" class="dist-tag-trunc">
                  {{ productItem.value }}
                </ElTag>
                <span class="dist-row__num">{{ fmtNum(productItem.number) }}</span>
              </div>
              <div class="dist-bar">
                <div
                  class="dist-bar__fill is-success"
                  :style="{
                    width: barWidthPct(productItem.number, maxBarCount(AssetstatisticsData.Product))
                  }"
                ></div>
              </div>
            </div>
          </div>
        </ElCard>

        <ElCard shadow="never" class="dist-card">
          <template #header>
            <div class="overview-card-head">
              <span class="overview-card-head__title">{{ t('asset.title') }}</span>
              <span class="overview-card-head__hint">
                {{ t('projectDetail.assetTopHint', { n: 50 }) }}
              </span>
            </div>
          </template>
          <div v-if="AssetstatisticsData.Title.length === 0" class="dist-empty">
            {{ t('common.noData') }}
          </div>
          <div v-else class="dist-list">
            <div
              v-for="titleItem in AssetstatisticsData.Title"
              :key="titleItem.value"
              class="dist-row"
            >
              <div class="dist-row__main">
                <ElTag effect="light" type="warning" size="small" class="dist-tag-trunc">
                  {{ titleItem.value }}
                </ElTag>
                <span class="dist-row__num">{{ fmtNum(titleItem.number) }}</span>
              </div>
              <div class="dist-bar">
                <div
                  class="dist-bar__fill is-warning"
                  :style="{
                    width: barWidthPct(titleItem.number, maxBarCount(AssetstatisticsData.Title))
                  }"
                ></div>
              </div>
            </div>
          </div>
        </ElCard>
      </div>
    </ElSkeleton>
  </div>
</template>

<style scoped>
.proj-overview {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.overview-vuln-card,
.dist-card {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
}
.overview-card-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.overview-card-head__title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.overview-card-head__hint {
  font-size: 11px;
  color: var(--el-text-color-placeholder);
}
.overview-empty {
  min-height: 110px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
}
.overview-empty__hint {
  font-size: 12px;
  color: var(--el-text-color-placeholder);
}
.vuln-split {
  display: flex;
  align-items: center;
  gap: 16px;
}
.vuln-split__chart {
  flex: none;
}
.vuln-split__table {
  flex: 1 1 0%;
  min-width: 0;
}
.dist-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(230px, 1fr));
  gap: 14px;
}
.dist-empty {
  padding: 20px 0;
  text-align: center;
  font-size: 12px;
  color: var(--el-text-color-placeholder);
}
.dist-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 260px;
  overflow-y: auto;
}
.dist-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.dist-row__main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}
.dist-tag-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.dist-tag-trunc {
  max-width: 78%;
  overflow: hidden;
  text-overflow: ellipsis;
}
.dist-row__num {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.dist-bar {
  height: 3px;
  border-radius: 999px;
  background: var(--el-fill-color-lighter);
  overflow: hidden;
}
.dist-bar__fill {
  height: 100%;
  border-radius: 999px;
  background: var(--el-color-primary);
}
.dist-bar__fill.is-info {
  background: var(--el-color-info);
}
.dist-bar__fill.is-success {
  background: var(--el-color-success);
}
.dist-bar__fill.is-warning {
  background: var(--el-color-warning);
}
</style>
