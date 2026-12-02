<script setup lang="tsx">
import { useI18n } from '@/hooks/web/useI18n'
import { useEmptyHint } from '@/hooks/web/useEmptyHint'
import { h, nextTick, reactive, Ref, ref, computed } from 'vue'
import { onMounted } from 'vue'
import { useTable } from '@/hooks/web/useTable'
import TimeRangeFilter from './TimeRangeFilter.vue'
import {
  ElCard,
  ElPagination,
  ElCol,
  ElRow,
  ElText,
  ElButton,
  ElInput,
  ElTag,
  InputInstance,
  ElLink,
  ElTooltip
} from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { CrudSchema, useCrudSchemas } from '@/hooks/web/useCrudSchemas'
import { addTagApi, deleteTagApi, getURLApi, totalDataApi } from '@/api/asset'
import Csearch from '../search/Csearch.vue'
import { Icon } from '@/components/Icon'
import { copyText } from '@/utils/clipboard'
import { formatBytes } from '@/utils/format'
import { RowState } from '@/api/asset/types'
const { t } = useI18n()
interface Project {
  value: string
  label: string
  children?: Project[]
}
defineProps<{
  projectList: Project[]
  taskList: { id: string; name: string }[]
}>()
const searchKeywordsData = [
  {
    keyword: 'url',
    example: 'url="http://example.com"',
    explain: t('searchHelp.url')
  },
  {
    keyword: 'input',
    example: 'input="example.com"',
    explain: t('searchHelp.inpur')
  },
  {
    keyword: 'source',
    example: 'source="exapmle.com/example.js"',
    explain: t('searchHelp.source')
  },
  {
    keyword: 'type',
    example: 'type="linkfinder"',
    explain: t('searchHelp.urlType')
  },
  {
    keyword: 'project',
    example: 'project="Hackerone"',
    explain: t('searchHelp.project')
  }
]
const SEARCH_KEY = 'asset:url:search'
const searchParams = ref(sessionStorage.getItem(SEARCH_KEY) || '')
const emptyHint = useEmptyHint(searchParams, () => !!fetchError.value)
const handleSearch = (data: any) => {
  searchParams.value = data
  sessionStorage.setItem(SEARCH_KEY, data || '')
  // 搜索等于换结果集：不回第 1 页的话，停在第 N 页搜一个小结果会看到空表（2026-11-27）
  if (currentPage.value !== 1) {
    currentPage.value = 1
    return
  }
  getList()
}
const rowStateMap = reactive<Record<string, RowState>>({})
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
    minWidth: 55
  },
  {
    field: 'url',
    label: t('dashboard.URL'),
    minWidth: 250,
    formatter: (_, __: TableColumn, url: string) => {
      return (
        <div class="url-cell">
          <ElLink href={url} underline={false} target="_blank">
            {url}
          </ElLink>
          <ElTooltip content={t('asset.copyUrl')} placement="top">
            <Icon
              aria-label={t('asset.copyUrl')}
              role="button"
              tabindex="0"
              icon="ep:copy-document"
              size={13}
              color="var(--el-text-color-placeholder)"
              class="ml-4px cursor-pointer"
              onClick={() => copyText(url)}
            />
          </ElTooltip>
        </div>
      )
    }
  },
  {
    field: 'status',
    label: t('dirScan.status'),
    columnKey: 'status',
    minWidth: 120,
    formatter: (_: Recordable, __: TableColumn, statusValue: number) => {
      if (statusValue == null) {
        return <div>-</div>
      }
      let color = ''
      if (statusValue < 300) {
        color = '#2eb98a'
      } else if (statusValue < 400) {
        color = '#ff5252'
      } else {
        color = '#ff5252'
      }
      return (
        <ElRow gutter={20}>
          <ElCol span={1}>
            <Icon
              icon="clarity:circle-solid"
              color={color}
              size={10}
              style={'transform: translateY(8%)'}
            />
          </ElCol>
          <ElCol span={2}>
            <ElText>{statusValue}</ElText>
          </ElCol>
        </ElRow>
      )
    },
    filters: [
      { text: '200', value: 200 },
      { text: '201', value: 201 },
      { text: '204', value: 204 },
      { text: '301', value: 301 },
      { text: '302', value: 302 },
      { text: '304', value: 304 },
      { text: '400', value: 400 },
      { text: '401', value: 401 },
      { text: '403', value: 403 },
      { text: '404', value: 404 },
      { text: '405', value: 405 },
      { text: '500', value: 500 },
      { text: '502', value: 502 },
      { text: '503', value: 503 },
      { text: '504', value: 504 }
    ]
  },
  {
    field: 'length',
    label: t('dirScan.length'),
    minWidth: 120,
    sortable: 'custom',
    formatter: (_: Recordable, __: TableColumn, length: number) => (
      <span title={String(length ?? '')}>{formatBytes(length)}</span>
    )
  },
  {
    field: 'source',
    label: t('URL.source'),
    minWidth: 100
  },
  {
    field: 'type',
    label: t('URL.type'),
    minWidth: 100
  },
  {
    field: 'input',
    label: t('URL.input'),
    minWidth: 200
  },
  {
    field: 'tags',
    label: t('localization.tag'),
    fit: 'true',
    showOverflowTooltip: false,
    formatter: (row: Recordable, __: TableColumn, tags: string[]) => {
      if (tags == null) {
        tags = []
      }
      // 初始化状态
      if (!rowStateMap[row.id]) {
        rowStateMap[row.id] = {
          inputVisible: false,
          inputValue: '',
          inputRef: ref(null) as Ref<InputInstance | null>
        }
      }
      const rowState = rowStateMap[row.id]
      const handleInputConfirm = async () => {
        if (rowState.inputValue) {
          tags.push(rowState.inputValue) // 将输入值添加到 tags 中
          addTagApi(row.id, index, rowState.inputValue)
        }
        rowState.inputVisible = false // 隐藏输入框
        rowState.inputValue = '' // 清空输入框的值
      }
      const deleteTag = async (row: Recordable, tag: string) => {
        if (!row.tags) {
          row.tags = []
        }
        const indexT = row.tags.indexOf(tag)
        if (indexT > -1) {
          row.tags.splice(indexT, 1) // 从数组中移除指定的元素
        }
        await deleteTagApi(row.id, index, tag)
        // 如需强制刷新表格数据，可取消下行注释
        // await getList()
      }
      const showInput = () => {
        rowState.inputVisible = true
        nextTick(() => {
          // console.log('inputRef:', rowState.inputRef)
          // if (rowState.inputRef.value?.input) {
          //   rowState.inputRef.value.input.focus()
          // }
        })
      }
      // 标签点击处理函数
      const handleTagClick = (event: MouseEvent, tag: string) => {
        if ((event.target as HTMLElement).classList.contains('el-tag__close')) {
          // 点击关闭按钮时不处理
          return
        }
        // 这里可以添加处理点击事件的逻辑
        console.log('Tag clicked:', tag)
        changeTags('tags', tag)
      }

      return h(ElRow, {}, () => [
        // 渲染标签
        ...tags.map((tag) =>
          h(ElCol, { span: 24, key: tag }, () => [
            h('div', { onClick: (event: MouseEvent) => handleTagClick(event, tag) }, [
              h(ElTag, { closable: true, onClose: () => deleteTag(row, tag) }, () => tag)
            ])
          ])
        ),

        // 输入框或按钮
        h(
          ElCol,
          { span: 24 },
          rowState.inputVisible
            ? () =>
                h(ElInput, {
                  ref: rowState.inputRef,
                  modelValue: rowState.inputValue, // 双向绑定输入框值
                  'onUpdate:modelValue': (value: string) => (rowState.inputValue = value),
                  class: 'w-20',
                  size: 'small',
                  onKeyup: (event: KeyboardEvent) => {
                    if (event.key === 'Enter') {
                      handleInputConfirm() // 只在回车键被按下时触发
                    }
                  },
                  onBlur: handleInputConfirm // 失去焦点时调用 handleInputConfirm
                })
            : () =>
                h(
                  ElButton,
                  { class: 'button-new-tag', size: 'small', onClick: () => showInput() },
                  () => '+ New Tag'
                )
        )
      ])
    },
    minWidth: 130
  },
  {
    field: 'time',
    label: t('asset.time'),
    minWidth: 200
  }
])
let index = 'UrlScan'
crudSchemas.forEach((schema) => {
  schema.hidden = schema.hidden ?? false // 如果没有 hidden 属性，添加并设置为 false
})
let statisticsHidden = ref(false)
// 从localStorage读取配置并更新列的显示状态
const loadColumnConfig = () => {
  const savedConfig = JSON.parse(localStorage.getItem(`columnConfig_${index}`) || '{}')
  console.log(savedConfig)
  crudSchemas.forEach((col) => {
    if (savedConfig[col.field] !== undefined && col.field != 'select') {
      col.hidden = savedConfig[col.field] // 恢复列的显示状态
    }
  })
  statisticsHidden.value = savedConfig['statisticsHidden']
}

// 保存配置到localStorage
const saveColumnConfig = () => {
  const config = crudSchemas.reduce((acc, col) => {
    acc[col.field] = col.hidden // 保存每列的显示状态
    return acc
  }, {})
  config['statisticsHidden'] = statisticsHidden.value
  localStorage.setItem(`columnConfig_${index}`, JSON.stringify(config)) // 按index保存配置
}

// 处理列显示状态变化
const handleColumnVisibilityChange = ({ field, hidden }) => {
  console.log(field, hidden)
  const columnIndex = crudSchemas.findIndex((col) => col.field === field)
  if (columnIndex !== -1) {
    // 使用对象的展开运算符来创建一个新的对象，并更新隐藏属性
    crudSchemas[columnIndex].hidden = hidden
  }
  saveColumnConfig()
}
loadColumnConfig()

const lastSearchParams = ref('')
let lastFilter = reactive<{ [key: string]: any }>({})

const { allSchemas } = useCrudSchemas(crudSchemas)
const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    const searchParamsChanged = searchParams.value !== lastSearchParams.value
    const filterChanged = JSON.stringify(filter) !== JSON.stringify(lastFilter)
    const { currentPage, pageSize } = tableState

    if (searchParamsChanged || filterChanged) {
      currentPage.value = 1
      lastSearchParams.value = searchParams.value
      lastFilter = { ...filter }
    }

    const res = await getURLApi(
      searchParams.value,
      currentPage.value,
      pageSize.value,
      filter,
      // 时间排序总是显式带上：默认新→旧，切到「旧→新」时传 asc
      { ...sortBy, time: timeSort.value === 'asc' ? 'asc' : 'desc' },
      timeFrom.value
    )
    // 列表现在自带 total（与筛选同口径）。拿不到时才回落到总数接口——
    // 那个接口只在「搜索/筛选变化」时触发，时间筛选变了 total 会停在旧值。
    if (typeof res.data?.total === 'number') {
      total.value = res.data.total
    } else if (searchParamsChanged || filterChanged) {
      getTotal(searchParams.value, currentPage.value, pageSize.value, filter)
    }
    return {
      list: res.data.list,
      flag: true
    }
  },
  immediate: false
})
const { loading, dataList, total, currentPage, pageSize, fetchError } = tableState
const { getList, getElTableExpose } = tableMethods

const getTotal = async (
  search: string,
  pageIndex: number,
  pageSize: number,
  filter: Record<string, any>
) => {
  let res = await totalDataApi(search, pageIndex, pageSize, filter, index, timeFrom.value)
  total.value = res.data.total
}

pageSize.value = 20
function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}
onMounted(() => {
  setMaxHeight()
  window.addEventListener('resize', setMaxHeight)
})
const sortBy = reactive<{ [key: string]: any }>({})
// 发现时间筛选（对齐 ARL-Next v1.5.1）
const timeRange = ref<string>('all')
const timeSort = ref<string>('desc')
const timeFrom = computed(() => {
  if (timeRange.value === 'all') return ''
  const n = Number(timeRange.value)
  if (!n) return ''
  const d = new Date(Date.now() - (n - 1) * 24 * 3600 * 1000) // 「今天」= 今天 00:00，不是昨天
  const pad = (x: number) => String(x).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} 00:00:00`
})

// 时间筛选变化：保留当前搜索表达式，只重新取数（handleSearch 需要参数，直接绑会清空搜索）
const onTimeFilterChange = (v?: string) => {
  // 直接用事件带过来的值，避免 v-model 尚未落定时读到旧值
  if (v) timeRange.value = v
  handleSearch(searchParams.value || '')
  // 「共 N 条」由独立的 getTotal 维护，时间变化时也要刷新（否则总数停在旧值）
  if (typeof getTotal === 'function') {
    getTotal(searchParams.value || '', currentPage.value, pageSize.value, filter)
  }
}
const sortChange = async (column: any) => {
  const key = column.prop
  const value = column.order
  sortBy[key] = value
  getList()
}
const maxHeight = ref(0)

const setMaxHeight = () => {
  const screenHeight = window.innerHeight || document.documentElement.clientHeight
  maxHeight.value = screenHeight * 0.7
}
// 筛选条件记忆：切页返回后下拉框选择不丢
const FILTER_KEY = 'asset:url:filter'
const savedFilter = (() => {
  try {
    return JSON.parse(sessionStorage.getItem(FILTER_KEY) || '{}')
  } catch {
    return {}
  }
})()
const filter = reactive<{ [key: string]: any }>(savedFilter)
const persistFilter = () => {
  try {
    sessionStorage.setItem(FILTER_KEY, JSON.stringify({ ...filter }))
  } catch {
    // 忽略
  }
}
const handleFilterSearch = (data: any, newFilters: any) => {
  Object.assign(filter, newFilters)
  persistFilter()
  searchParams.value = data
  sessionStorage.setItem(SEARCH_KEY, data || '')
  getList()
}
const filterChange = async (newFilters: any) => {
  Object.assign(filter, newFilters)
  persistFilter()
  getList()
}
const dynamicTags = ref<string[]>([])
const changeTags = (type, value) => {
  const key = `${type}=${value}`
  console.log(key)
  dynamicTags.value = [...dynamicTags.value, key]
}
const handleClose = (tag: string) => {
  if (dynamicTags.value) {
    const [key, value] = tag.split('=')
    if (key in filter && Array.isArray(filter[key])) {
      filter[key] = filter[key].filter((item: string) => item !== value)
      if (filter[key].length === 0) {
        delete filter[key]
      }
    }
    dynamicTags.value = dynamicTags.value.filter((item) => item !== tag)
  }
}
const getFilter = () => {
  return filter
}
// 清空筛选的唯一出口：父组件自己知道它有哪些状态（filter、dynamicTags、sessionStorage 的 key、分页），
// 让子组件替它清只会清一半。以前 Csearch 里点「清空」走的是 handleClose('close')，父组件按
// key='close' 去删，什么也删不到 —— 标签没了、数据却还是筛过的（2026-12-02 反馈）。
const clearAllFilters = () => {
  Object.keys(filter).forEach((k) => delete (filter as any)[k])
  dynamicTags.value = []
  try {
    sessionStorage.removeItem(FILTER_KEY)
    sessionStorage.removeItem(SEARCH_KEY)
  } catch {
    // 忽略
  }
  searchParams.value = ''
  currentPage.value = 1
  getList()
}
</script>

<template>
  <Csearch
    :timeFrom="timeFrom"
    :initialSearch="searchParams"
    :getList="getList"
    :handleSearch="handleSearch"
    :searchKeywordsData="searchKeywordsData"
    :index="index"
    :getElTableExpose="getElTableExpose"
    :projectList="$props.projectList"
    :taskList="$props.taskList"
    :handleFilterSearch="handleFilterSearch"
    :crudSchemas="crudSchemas"
    :dynamicTags="dynamicTags"
    :handleClose="handleClose"
    @update-column-visibility="handleColumnVisibilityChange"
    :searchResultCount="total"
    :getFilter="getFilter"
    :onClearFilters="clearAllFilters"
  />
  <TimeRangeFilter v-model="timeRange" v-model:sort="timeSort" @change="onTimeFilterChange" />
  <ElRow>
    <ElCol>
      <ElCard>
        <Table
          :empty-text="emptyHint"
          v-model:pageSize="pageSize"
          v-model:currentPage="currentPage"
          :columns="allSchemas.tableColumns"
          :data="dataList"
          :max-height="maxHeight"
          stripe
          :border="true"
          :loading="loading"
          :resizable="true"
          @sort-change="sortChange"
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
    <ElCol :span="24">
      <ElCard>
        <ElPagination
          v-if="total > 0"
          v-model:pageSize="pageSize"
          v-model:currentPage="currentPage"
          :page-sizes="[20, 50, 100, 200, 500, 1000]"
          layout="total, sizes, prev, pager, next, jumper"
          :total="total"
        />
      </ElCard>
    </ElCol>
  </ElRow>
</template>

<style lang="less" scoped>
.el-button {
  margin-top: 10px;
}

/* URL 很长时，复制图标会被单元格式的 overflow 裁掉；
   让链接负责省略号，图标固定不收缩 */
.url-cell {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.url-cell :deep(.el-link) {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.url-cell :deep(.el-icon) {
  flex: 0 0 auto;
}
</style>
