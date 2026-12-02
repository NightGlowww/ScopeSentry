<script setup lang="tsx">
import { useI18n } from '@/hooks/web/useI18n'
import { Ref, computed, h, nextTick, onMounted, reactive, ref } from 'vue'
import { useWindowSize } from '@vueuse/core'
import { useTable } from '@/hooks/web/useTable'
import TimeRangeFilter from './TimeRangeFilter.vue'
import { Dialog } from '@/components/Dialog'
import {
  ElRow,
  ElCol,
  ElCard,
  ElScrollbar,
  ElTag,
  ElTooltip,
  ElCollapse,
  ElCollapseItem,
  ElBadge,
  ElPagination,
  ElText,
  ElButton,
  InputInstance,
  ElInput,
  ElMessage
} from 'element-plus'
import { Table, TableColumn } from '@/components/Table'
import { CrudSchema, useCrudSchemas } from '@/hooks/web/useCrudSchemas'
import {
  addTagApi,
  deleteTagApi,
  getTagColorsApi,
  getAssetApi,
  getAssetCardApi,
  getAssetStatisticsPortApi,
  getAssetStatisticsTypeApi,
  getAssetStatisticsappApi,
  getAssetStatisticsiconApi,
  setRemarkApi,
  totalDataApi,
} from '@/api/asset'
import { Icon } from '@/components/Icon'
import { HostValueCell } from '@/components/HostValueCell'
import { BaseButton } from '@/components/Button'
import { useRouter } from 'vue-router'
import { tagColorProps } from '@/utils/tagColor'
import Csearch from '../search/Csearch.vue'
import TagColorSetting from './TagColorSetting.vue'
import AssetAddDialog from './AssetAddDialog.vue'
import { createImageViewer } from '@/components/ImageViewer'
import { AssetData, RowState } from '@/api/asset/types'
import { buildHref, normalizeHttpUrl, resolveAssetHref, splitHostValues } from '@/utils/hostLink'
import AssetDetail2 from '../detail/AssetDetail2.vue'
const { t } = useI18n()

// 资产列表里频繁要复制域名/IP，逐个手选太麻烦，单元格的复制按钮由
// HostValueCell 统一提供（多值时复制全量）。

// 详情看板的站点卡片：旧实现把 site.host 直接当 href（相对路径，点了只会在
// 当前页拼出 /asset-information/s3.etoro.com）。只有合法 http(s) 才给链接。
const siteHref = (site: { type?: string; url?: string; host?: string }): string | null => {
  const direct = normalizeHttpUrl(site?.url)
  if (direct) return direct
  return site?.type === 'http' ? buildHref(site?.host) : null
}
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
    keyword: 'app',
    example: 'app="Nginx"',
    explain: t('searchHelp.app')
  },
  {
    keyword: 'body',
    example: 'body="bootstrap.min.css"',
    explain: t('searchHelp.body')
  },
  {
    keyword: 'header',
    example: 'header="rememberMe"',
    explain: t('searchHelp.header')
  },
  {
    keyword: 'title',
    example: 'title="admin console"',
    explain: t('searchHelp.title')
  },
  {
    keyword: 'statuscode',
    example: 'statuscode=="403"',
    explain: t('searchHelp.statuscode')
  },
  {
    keyword: 'icon',
    example: 'icon="54256234"',
    explain: t('searchHelp.icon')
  },
  {
    keyword: 'ip',
    example: 'ip="192.168.2.1"',
    explain: t('searchHelp.ip')
  },
  {
    keyword: 'port',
    example: 'port="3306"',
    explain: t('searchHelp.port')
  },
  {
    keyword: 'domain',
    example: 'domain="example.com"',
    explain: t('searchHelp.domain')
  },
  {
    keyword: 'service',
    example: 'service="ssh"',
    explain: t('searchHelp.protocol')
  },
  {
    keyword: 'banner',
    example: 'banner="SSH-2.0-OpenSSH"',
    explain: t('searchHelp.banner')
  },
  {
    keyword: 'project',
    example: 'project="Hackerone"',
    explain: t('searchHelp.project')
  },
  {
    keyword: 'type',
    example: 'type="http"',
    explain: t('searchHelp.protocol')
  }
]
const staticLoading = ref(true)
// 空状态说人话（同 Subdomain）：把搜索表达式翻译成原因
const emptyHint = computed(() => {
  if (fetchError.value) return t('common.loadFailed')
  const s = (searchParams.value || '').trim()
  const task = /task\s*==\s*"([^"]+)"/.exec(s)
  const domain = /domain\s*==\s*"([^"]+)"/.exec(s)
  if (task) return t('smartEmpty.task', { v: task[1] })
  if (domain) return t('smartEmpty.domain', { v: domain[1] })
  if (s) return t('smartEmpty.filtered')
  return t('common.noData')
})

const SEARCH_KEY = 'asset:assetinfo2:search'
const searchParams = ref(sessionStorage.getItem(SEARCH_KEY) || '')
const handleSearch = (data: any) => {
  searchParams.value = data
  sessionStorage.setItem(SEARCH_KEY, data || '')
  if (activeSegment.value == 'cardSegment') {
    getAssetCardData()
    return
  }
  staticLoading.value = true
  AssetstatisticsData.value.Icon = []
  getList()
  staticLoading.value = false
}

let AssetstatisticsData: Ref<{
  Port: { value: number; number: number }[]
  Service: { value: string; number: number }[]
  Product: { value: string; number: number }[]
  Icon: { value: string; number: number; icon_hash: string }[]
}> = ref({
  Port: [],
  Service: [],
  Product: [],
  Icon: []
})
let iconPage = 1 // 当前页
let iconPageSize = 50 // 每次加载的数据量

const getAssetstatistics = async () => {
  if (statisticsHidden.value) {
    return
  }
  AssetstatisticsData.value.Port = []
  AssetstatisticsData.value.Service = []
  AssetstatisticsData.value.Product = []
  staticLoading.value = true
  AssetstatisticsData.value.Icon = []
  try {
    const [portRes, serviceRes, productRes] = await Promise.all([
      getAssetStatisticsPortApi(searchParams.value, filter),
      getAssetStatisticsTypeApi(searchParams.value, filter),
      getAssetStatisticsappApi(searchParams.value, filter)
    ])

    AssetstatisticsData.value.Port = portRes.data.Port
    AssetstatisticsData.value.Service = serviceRes.data.Service
    AssetstatisticsData.value.Product = productRes.data.Product
  } catch (error) {
    // 三个统计接口任一失败：错误提示由拦截器统一弹，这里只保证 loading 一定收掉
  } finally {
    staticLoading.value = false
  }
  iconPage = 1
  iconPageSize = 50
  let iconRes = await getAssetStatisticsiconApi(searchParams.value, filter, iconPage, iconPageSize)
  AssetstatisticsData.value.Icon = iconRes.data.Icon
}

const rowStateMap = reactive<Record<string, RowState>>({})

let crudSchemas = reactive<CrudSchema[]>([
  {
    field: 'selection',
    type: 'selection',
    minWidth: 55
  },
  {
    field: 'index',
    label: t('tableDemo.index'),
    type: 'index',
    minWidth: 60,
    align: 'center'
  },
  {
    field: 'domain',
    label: t('asset.domain'),
    minWidth: 200,
    formatter: (row, __: TableColumn, domainValue: string | string[]) => {
      // 只有数据能证明协议（row.url 或 service=http/https）才给链接；
      // service=unknown 的历史脏值（unknown://host）改为纯文本，不做协议猜测。
      const values = splitHostValues(domainValue)
      return (
        <HostValueCell
          value={values}
          href={resolveAssetHref(row, values)}
          icon="material-symbols-light:bring-your-own-ip"
          iconColor="#409eff"
          iconSize={16}
          copyLabel={t('asset.copyDomain')}
        />
      )
    }
  },
  {
    field: 'ip',
    label: t('asset.IP'),
    minWidth: 130,
    formatter: (row, __: TableColumn, ipValue: string | string[]) => {
      // 旧实现把 row.url 直接当 href，url 为空时渲染 href=""（点击等于刷新当前页）；
      // 这里只认合法的 http(s) url，其余渲染纯文本。
      return (
        <HostValueCell
          value={ipValue}
          href={normalizeHttpUrl(row.url)}
          icon="arcticons:ip-tools"
          iconColor="var(--el-text-color-secondary)"
          iconSize={14}
          copyLabel={t('asset.copyIp')}
        />
      )
    }
  },
  {
    field: 'port',
    label: t('asset.port') + '/' + t('asset.service'),
    minWidth: 110,
    formatter: (raw, __: TableColumn, statusValue: number) => {
      if (raw.service == '') {
        return <div>{statusValue}</div>
      } else {
        const tag = (
          <ElTag
            type="info"
            effect="dark"
            round
            size="small"
            style={'top: 2px; left:6px; position:relative'}
          >
            {raw.service}
          </ElTag>
        )
        // unknown 不是"扫描失败"，而是端口指纹没识别出服务；给个解释，别让人误以为数据丢了
        return (
          <div class="flex">
            <div>{statusValue}</div>
            {raw.service === 'unknown' ? (
              <ElTooltip content={t('asset.noPortFingerprint')} placement="top" effect="light">
                {tag}
              </ElTooltip>
            ) : (
              tag
            )}
          </div>
        )
      }
    }
  },
  {
    field: 'status',
    label: t('asset.status'),
    minWidth: 85,
    columnKey: 'statuscode',
    formatter: (row: Recordable, __: TableColumn, statusValue: number) => {
      // 空值不是渲染问题：要么这条资产只有端口/指纹（type=other），要么 HTTP 探测没拿到响应。
      // 给个解释，避免被误读成"状态码丢了"。
      if (row.type == 'other' || statusValue == null) {
        return (
          <ElTooltip content={t('asset.noHttpProbe')} placement="top" effect="light">
            <span>-</span>
          </ElTooltip>
        )
      }
      // 颜色语义：2xx 成功=绿，3xx 重定向=蓝（302 不是错误），
      // 4xx 客户端错误=橙（401/403/404 在资产测绘里是常态，不该满屏红），5xx=红。
      // 原实现把 3xx 和 4xx/5xx 一起涂成红色，导致整列 302 都是红的（2026-11-27 反馈）。
      const color = statusColor(statusValue)
      return (
        <span style={'display:inline-flex;align-items:center;gap:6px;line-height:1'}>
          <Icon icon="clarity:circle-solid" color={color} size={6} />
          <span>{statusValue}</span>
        </span>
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
      { text: '500', value: 500 },
      { text: '502', value: 502 },
      { text: '503', value: 503 },
      { text: '504', value: 504 }
    ]
  },
  {
    field: 'title',
    label: t('asset.title'),
    minWidth: 150,
    formatter: (row: Recordable, __: TableColumn, title: string) => {
      if (title == null || title == '') {
        title = ''
      }
      if (row.faviconmmh3 == '' || row.faviconmmh3 == null) {
        return (
          <ElRow gutter={10}>
            <ElCol span={24}>
              <ElText size="small" class="w-200px mb-2" truncated>
                {title}
              </ElText>
            </ElCol>
          </ElRow>
        )
      }
      const st = '/images/icon/' + row.faviconmmh3 + '.png'
      return (
        <ElRow gutter={20}>
          <ElCol span={2}>
            <img
              src={st}
              alt="Icon"
              style="width: 20px; height: 20px"
              // 图标文件是按 favicon 哈希缓存到 /images/icon/ 的，没抓到时就是 404；
              // 浏览器原生会把 404 渲染成破图（2026-11-24 截图：标题列一列破图）。
              // 抓不到就隐藏，标题本身仍然可读。
              onError={(e: Event) => {
                const img = e.target as HTMLImageElement | null
                if (img) img.style.display = 'none'
              }}
            />
          </ElCol>
          <ElCol span={18}>
            <ElText size="small" class="w-200px mb-2" truncated>
              {title}
            </ElText>
          </ElCol>
        </ElRow>
      )
    }
  },
  {
    field: 'remark',
    label: t('asset.remark'),
    minWidth: 160,
    formatter: (row: Recordable) => {
      // 行内编辑：失焦或回车保存，失败回滚到上一次保存成功的内容（issue #335）
      const saved = row.remark ?? ''
      const save = async () => {
        const value = (row.remark ?? '').toString().trim()
        if (value === saved) return
        try {
          await setRemarkApi(row.id, value)
          row.remark = value
          ElMessage.success(t('asset.remarkSaved'))
        } catch {
          row.remark = saved
          ElMessage.error(t('asset.remarkSaveFailed'))
        }
      }
      return h(ElInput, {
        class: 'remark-cell-input',
        modelValue: row.remark,
        'onUpdate:modelValue': (value: string) => (row.remark = value),
        size: 'small',
        maxlength: 500,
        placeholder: t('asset.remarkPlaceholder'),
        onBlur: save,
        onKeyup: (event: KeyboardEvent) => {
          if (event.key === 'Enter') {
            ;(event.target as HTMLInputElement).blur()
          }
        }
      })
    }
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
              h(
                ElTag,
                {
                  ...tagColorProps(tag, tagColors.value),
                  closable: true,
                  effect: 'light',
                  onClose: () => deleteTag(row, tag)
                },
                () => tag
              )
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
                  () => t('common.newTag')
                )
        )
      ])
    },
    minWidth: 130
  },
  {
    field: 'banner',
    label: t('asset.banner'),
    fit: 'true',
    formatter: (row: Recordable, __: TableColumn, bannerValue: string) => {
      // 之前用 150px 的 ElScrollbar，每行都被撑到 150px+，整张表又高又乱。
      // 改成 3 行截断 + tooltip 看全文。
      const content = row.type == 'other' ? row.metadata : bannerValue
      if (!content) return '-'
      const text = String(content).trim()
      if (!text) return '-'
      return (
        <ElTooltip
          placement="top-start"
          v-slots={{ content: () => <pre class="banner-tooltip">{text}</pre> }}
        >
          <div class="banner-clamp">{text}</div>
        </ElTooltip>
      )
    },
    minWidth: 190
  },
  {
    field: 'products',
    label: t('asset.products'),
    minWidth: 110,
    formatter: (_: Recordable, __: TableColumn, ProductsValue: string[] | null) => {
      if (!ProductsValue || ProductsValue.length === 0) return
      if (ProductsValue.length != 0) {
        return (
          <ElRow style={{ flexWrap: 'wrap' }}>
            {ProductsValue.map((product) => (
              <ElCol span={24} key={product}>
                <div
                  onClick={() => changeTags('app', product)}
                  style={'display: inline-block; cursor: pointer; max-width: 100%'}
                >
                  <ElTooltip content={product} placement="top">
                    <ElTag
                      type={'success'}
                      style={{
                        maxWidth: '96px',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap'
                      }}
                    >
                      {product}
                    </ElTag>
                  </ElTooltip>
                </div>
              </ElCol>
            ))}
          </ElRow>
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
    field: 'screenshot',
    label: t('asset.screenshot'),
    minWidth: 170,
    formatter: (row) => {
      if (row.ResponseBodyHash == undefined) {
        return
      }
      if (row.ResponseBodyHash == '') {
        return
      }
      if (row.ResponseBodyHash != '') {
        const imageSrc = `/images/screenshots/${row.ResponseBodyHash}.png`
        return (
          <img
            key={`${row.id}-${row.ResponseBodyHash}`}
            src={imageSrc}
            alt="screenshot"
            /* 缩略图：固定高度，避免整行被撑到 150px+ */
            style={{
              height: '48px',
              width: 'auto',
              maxWidth: '120px',
              objectFit: 'cover',
              borderRadius: '4px',
              cursor: 'zoom-in'
            }}
            onError={(e) => {
              // 404 或其他错误时，隐藏图片（不显示裂开的图片）
              ;(e.target as HTMLImageElement).style.display = 'none'
            }}
            onClick={() => handleImageClick(imageSrc)}
          />
        )
      }
    }
  },
  {
    field: 'time',
    label: t('asset.time'),
    minWidth: 170
  },
  {
    field: 'action',
    label: t('tableDemo.action'),
    fixed: 'right',
    formatter: (row, __: TableColumn, _: number) => {
      return (
        <>
          <BaseButton
            type="primary"
            onClick={() => openDetail(row.id, row.service + '://' + row.domain, row.ip, row.port)}
          >
            {t('asset.detail')}
          </BaseButton>
          <BaseButton type="warning" plain onClick={() => goHostVulns(row)}>
            {t('asset.viewHostVulns')}
          </BaseButton>
        </>
      )
    },
    // 原来是 100px：两个按钮（详情 + 查看该主机漏洞）放不下，
    // 第二个按钮被裁成「详情 …」，看着像多出来一个不知道含义的省略号（2026-11-27 反馈）
    minWidth: 210
  }
])

// 跳到漏洞结果页并按该主机过滤（闭环：资产 → 它的漏洞）
const router = useRouter()
const goHostVulns = (row: any) => {
  const host = (Array.isArray(row.domain) ? row.domain[0] : row.domain) || row.ip || ''
  if (!host) return
  router.push({ path: '/asset-information/nuclei-result', query: { host: String(host) } })
}

const filterChange = async (newFilters: any) => {
  Object.assign(filter, newFilters)
  persistFilter()
  getList()
}
const handleImageClick = (screenshot: string) => {
  createImageViewer({
    urlList: [screenshot]
  })
}
let index = 'asset'
crudSchemas.forEach((schema) => {
  schema.hidden = schema.hidden ?? false // 如果没有 hidden 属性，添加并设置为 false
})
let statisticsHidden = ref(false)

// 标签颜色覆盖（issue #217）：加载失败就退回默认确定性配色，不影响列表渲染
const tagColors = ref<Record<string, string>>({})
const tagColorDialogVisible = ref(false)
const openTagColorSetting = () => {
  tagColorDialogVisible.value = true
}
const addAssetDialogVisible = ref(false)
const openAddAsset = () => {
  addAssetDialogVisible.value = true
}
const loadTagColors = async () => {
  try {
    const res = await getTagColorsApi()
    tagColors.value = res.data?.colors ?? {}
  } catch {
    tagColors.value = {}
  }
}
onMounted(loadTagColors)
// 从localStorage读取配置并更新列的显示状态
const loadColumnConfig = () => {
  const savedConfig = JSON.parse(localStorage.getItem(`columnConfig_${index}`) || '{}')
  console.log(savedConfig)
  crudSchemas.forEach((col) => {
    if (savedConfig[col.field] !== undefined && col.field != 'select') {
      col.hidden = savedConfig[col.field] // 复列的显示状态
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
  console.log('statisticsHidden.value', statisticsHidden.value)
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

// 筛选条件记忆：切页返回后下拉框选择不丢
const FILTER_KEY = 'asset:assetinfo2:filter'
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

const lastSearchParams = ref('')
let lastFilter = reactive<{ [key: string]: any }>({})

const { allSchemas } = useCrudSchemas(crudSchemas)
const { tableRegister, tableState, tableMethods } = useTable({
  fetchDataApi: async () => {
    if (activeSegment.value == 'cardSegment') {
      await getAssetCardData()
      return {
        list: [],
        flag: true
      }
    }
    const searchParamsChanged = searchParams.value !== lastSearchParams.value
    const filterChanged = JSON.stringify(filter) !== JSON.stringify(lastFilter)
    const { currentPage, pageSize } = tableState

    if (searchParamsChanged || filterChanged) {
      currentPage.value = 1
      getAssetstatistics()
      lastSearchParams.value = searchParams.value
      lastFilter = { ...filter }
    }
    const res = await getAssetApi(
      searchParams.value,
      currentPage.value,
      pageSize.value,
      filter,
      timeFrom.value,
      timeSort.value
    )
    // 列表现在自带 total（和筛选条件同口径），不用再单独打一次 /api/assets/common/total：
    // 少一次往返，也修掉「时间筛选变了但 total 不刷新」的旧口径问题。
    // 拿不到 total（后端版本旧 / 统计失败）时才回落到那个接口，行为和以前一致。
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
  // 时间范围变了等于换了结果集，必须回第 1 页：
  // handleSearch 内部只在「搜索表达式/筛选」变化时才重置页码，时间不在那个判断里，
  // 于是停在第 300 页切「近 7 天」会直接看到空表格（2026-11-27）
  currentPage.value = 1
  handleSearch(searchParams.value || '')
}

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
function tableHeaderColor() {
  return { background: 'var(--app-surface-2)' }
}

// 表格高度跟随窗口：表头固定、内容区内部滚动，避免整页滚动把表头带走
const { height: windowHeight } = useWindowSize()
const tableMaxHeight = computed(() => Math.max(420, windowHeight.value - 340))
const activeNames = ref(['1', '2', '3', '4', '5'])

// 侧栏筛选：有数据时才给固定滚动高度，空数据收成一行提示，
// 避免三个空列表把整条侧栏拉成一长条空白
const filterListHeight = (list: unknown[] | undefined, maxRem: number) =>
  list && list.length ? `${maxRem}rem` : '2.75rem'
// 当前生效的任务/项目筛选（下拉渲染成空白时，这是唯一能看出来「有筛选」的地方）
const activeFilterText = ref('')
const csearchRef = ref<any>(null)
const handleFilterSearch = (data: any, newFilters: any) => {
  Object.assign(filter, newFilters)
  {
    const parts: string[] = []
    if (Array.isArray(newFilters?.task) && newFilters.task.length)
      parts.push(t('asset.filterTask', { list: newFilters.task.join(', ') }))
    if (Array.isArray(newFilters?.project) && newFilters.project.length)
      parts.push(t('asset.filterProject', { n: newFilters.project.length }))
    activeFilterText.value = parts.join(' · ')
  }
  persistFilter()
  searchParams.value = data
  sessionStorage.setItem(SEARCH_KEY, data || '')
  if (activeSegment.value == 'cardSegment') {
    getAssetCardData()
    return
  }
  getList()
}
const dynamicTags = ref<string[]>([])
const changeTags = (type, value) => {
  const key = `${type}=${value}`
  dynamicTags.value = [...dynamicTags.value, key]
}
const handleClose = (tag: string) => {
  if (tag == 'close') {
    dynamicTags.value = []
  } else {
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
}
const changeStatisticsHidden = (value: boolean) => {
  statisticsHidden.value = value
  saveColumnConfig()
}
const detailVisible = ref(false)
const detailId = ref('')
const detailhost = ref('')
const detailip = ref('')
const detailport = ref()
const openDetail = (id: string, host: string, ip: string, port: number) => {
  detailhost.value = ''
  detailip.value = ''
  detailport.value = null
  detailId.value = id
  detailhost.value = host
  detailip.value = ip
  detailport.value = port
  detailVisible.value = true
}

const isLoading = ref(false)
// 滚动监听，触发加载更多
const scrollbarRef = ref<InstanceType<typeof ElScrollbar>>()

const handleScroll = ({ scrollTop }: { scrollTop: number }) => {
  const wrap = scrollbarRef.value?.wrapRef
  if (!wrap || isLoading.value) return
  const { scrollHeight, clientHeight } = wrap
  // 当滚动到距离底部 20px 时触发加载
  if (scrollHeight - (scrollTop + clientHeight) < 20) {
    loadMoreIcons()
  }
}

const loadMoreIcons = async () => {
  try {
    isLoading.value = true
    iconPage++
    const iconRes = await getAssetStatisticsiconApi(
      searchParams.value,
      filter,
      iconPage,
      iconPageSize
    )
    if (iconRes.data.Icon?.length) {
      AssetstatisticsData.value.Icon.push(...iconRes.data.Icon)
    }
  } finally {
    isLoading.value = false
  }
}
const activeSegment = ref<'tableSegment' | 'cardSegment'>('tableSegment')

const setActiveSegment = (segment: 'tableSegment' | 'cardSegment', flag: boolean) => {
  activeSegment.value = segment
  // 将配置存储到 localStorage
  localStorage.setItem(`assetActiveSegment`, JSON.stringify({ activeSegment: segment }))
  if (flag) {
    getList()
  }
}
const websites = ref<AssetData[]>([])
// 跟踪每个图片的加载状态：'loading' | 'loaded' | 'error'
const imageLoadStates = ref<Record<string, 'loading' | 'loaded' | 'error'>>({})
const handleImageLoad = (hash: string) => {
  if (imageLoadStates.value[hash] !== 'loaded') {
    imageLoadStates.value[hash] = 'loaded'
  }
}
const handleImageError = (hash: string) => {
  if (imageLoadStates.value[hash] !== 'error') {
    imageLoadStates.value[hash] = 'error'
  }
}
const getAssetCardData = async () => {
  websites.value = []
  // 重置图片加载状态
  imageLoadStates.value = {}
  getTotal(searchParams.value, currentPage.value, pageSize.value, filter)
  const res = await getAssetCardApi(searchParams.value, currentPage.value, pageSize.value, filter)
  websites.value = res.data.list
  // 初始化所有图片为加载中状态
  res.data.list.forEach((site) => {
    if (site.ResponseBodyHash) {
      imageLoadStates.value[site.ResponseBodyHash] = 'loading'
    }
  })
}
// 状态码配色（表格与卡片共用，避免两处各写一套而语义不一致）
// 2xx 绿 / 3xx 蓝 / 4xx 橙 / 5xx 红
const statusColor = (statusValue: any): string => {
  const n = Number(statusValue)
  if (!Number.isFinite(n)) return '#909399' // 无效值用中性灰，不要伪装成错误
  if (n >= 500) return '#f56c6c'
  if (n >= 400) return '#e6a23c'
  if (n >= 300) return '#409eff'
  if (n >= 200) return '#2eb98a'
  return '#909399'
}
const getStatusColor = (statusValue: any) => statusColor(statusValue)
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
const selectedIcons = ref<{ value: string; number: number; icon_hash: string }[]>([])

const toggleSelectIcon = (iconItem: { value: string; number: number; icon_hash: string }) => {
  const idx = selectedIcons.value.findIndex((i) => i.icon_hash === iconItem.icon_hash)
  if (idx > -1) {
    selectedIcons.value.splice(idx, 1) // 已选再点取消
  } else {
    selectedIcons.value.push(iconItem)
  }
}

const confirmSelectedIcons = () => {
  dynamicTags.value = [
    ...dynamicTags.value,
    ...selectedIcons.value.map((i) => `icon=${i.icon_hash}`)
  ]
  selectedIcons.value = []
}
</script>

<template>
  <Csearch
    :timeFrom="timeFrom"
    ref="csearchRef"
    :getList="getList"
    :handleSearch="handleSearch"
    :initialSearch="searchParams"
    :searchKeywordsData="searchKeywordsData"
    :index="index"
    :getElTableExpose="getElTableExpose"
    :projectList="$props.projectList"
    :taskList="$props.taskList"
    :handleFilterSearch="handleFilterSearch"
    :dynamicTags="dynamicTags"
    :handleClose="handleClose"
    :crudSchemas="crudSchemas"
    @update-column-visibility="handleColumnVisibilityChange"
    :statisticsHidden="statisticsHidden"
    :changeStatisticsHidden="changeStatisticsHidden"
    :searchResultCount="total"
    :activeSegment="activeSegment"
    :setActiveSegment="setActiveSegment"
    :getFilter="getFilter"
    :onClearFilters="clearAllFilters"
    :iconData="AssetstatisticsData.Icon"
    :openTagColorSetting="openTagColorSetting"
    :openAddAsset="openAddAsset"
  />
  <TagColorSetting v-model="tagColorDialogVisible" @saved="loadTagColors" />
  <AssetAddDialog
    v-model="addAssetDialogVisible"
    :projectList="$props.projectList"
    @saved="getList"
  />
  <TimeRangeFilter
    v-if="activeSegment == 'tableSegment'"
    v-model="timeRange"
    v-model:sort="timeSort"
    @change="onTimeFilterChange"
  />
  <ElRow :gutter="3" v-if="activeSegment == 'tableSegment'">
    <ElCol
      :xs="statisticsHidden ? 0 : 24"
      :sm="statisticsHidden ? 0 : 12"
      :md="statisticsHidden ? 0 : 8"
      :lg="statisticsHidden ? 0 : 5"
      :xl="statisticsHidden ? 0 : 4"
    >
      <ElCard v-loading="staticLoading">
        <div>
          <ElRow>
            <ElCol :span="12">
              <ElText tag="b" size="small">{{ t('asset.assetTotalNum') }}:</ElText>
            </ElCol>
            <ElCol :span="12" style="text-align: end">
              <ElText size="small">{{ total }}</ElText>
            </ElCol>
          </ElRow>
        </div>
        <ElCollapse v-model="activeNames" style="position: relative">
          <!-- <ElCollapseItem name="1">
            <template #title>
              <ElText tag="b" size="small">{{ t('asset.assetTotalNum') }}</ElText>
            </template>
            xxxxx
          </ElCollapseItem> -->
          <ElCollapseItem name="2">
            <template #title>
              <ElText tag="b" size="small">{{ t('asset.port') }}</ElText>
            </template>
            <ElScrollbar :height="filterListHeight(AssetstatisticsData.Port, 20)">
              <ElText v-if="!AssetstatisticsData.Port?.length" size="small" class="filter-empty">
                {{ t('common.noData') }}
              </ElText>
              <ElRow v-for="portItem in AssetstatisticsData.Port" :key="portItem.value">
                <ElCol :span="12">
                  <div
                    @click="changeTags('port', portItem.value)"
                    style="display: inline-block; cursor: pointer"
                  >
                    <ElTag effect="light" round size="small">
                      {{ portItem.value }}
                    </ElTag>
                  </div>
                </ElCol>
                <ElCol :span="12" style="text-align: end">
                  <ElText size="small">{{ portItem.number }}</ElText>
                </ElCol>
              </ElRow>
            </ElScrollbar>
          </ElCollapseItem>
          <ElCollapseItem name="3">
            <template #title>
              <ElText tag="b" size="small">{{ t('asset.service') }}</ElText>
            </template>
            <ElScrollbar :height="filterListHeight(AssetstatisticsData.Service, 13)">
              <ElText v-if="!AssetstatisticsData.Service?.length" size="small" class="filter-empty">
                {{ t('common.noData') }}
              </ElText>
              <ElRow v-for="serviceItem in AssetstatisticsData.Service" :key="serviceItem.value">
                <ElCol :span="12">
                  <div
                    @click="changeTags('service', serviceItem.value)"
                    style="display: inline-block; cursor: pointer"
                  >
                    <ElTag effect="light" round size="small">
                      {{ serviceItem.value }}
                    </ElTag>
                  </div>
                </ElCol>
                <ElCol :span="12" style="text-align: end">
                  <ElText size="small">{{ serviceItem.number }}</ElText>
                </ElCol>
              </ElRow>
            </ElScrollbar>
          </ElCollapseItem>
          <ElCollapseItem name="4">
            <template #title>
              <ElText tag="b" size="small">{{ t('asset.products') }}</ElText>
            </template>
            <ElScrollbar :height="filterListHeight(AssetstatisticsData.Product, 20)">
              <ElText v-if="!AssetstatisticsData.Product?.length" size="small" class="filter-empty">
                {{ t('common.noData') }}
              </ElText>
              <ElRow v-for="productItem in AssetstatisticsData.Product" :key="productItem.value">
                <ElCol :span="12">
                  <div
                    @click="changeTags('app', productItem.value)"
                    style="display: inline-block; cursor: pointer"
                  >
                    <ElTag effect="light" round size="small">
                      {{ productItem.value }}
                    </ElTag>
                  </div>
                </ElCol>
                <ElCol :span="12" style="text-align: end">
                  <ElText size="small">{{ productItem.number }}</ElText>
                </ElCol>
              </ElRow>
            </ElScrollbar>
          </ElCollapseItem>
          <!-- 吸附于icon块上方的浮层 -->
          <template v-if="activeNames.includes('5') && selectedIcons.length">
            <div class="icon-selection-float-abs">
              <div class="float-header">
                <span>{{ t('asset.iconSelected') }}</span>
                <span class="icon-selection-close" @click="selectedIcons = []">×</span>
              </div>
              <div class="float-body">
                <span
                  v-for="icon in selectedIcons"
                  :key="icon.icon_hash"
                  class="icon-selection-img"
                >
                  <img :src="'/images/icon/' + icon.icon_hash + '.png'" />
                </span>
                <ElButton
                  class="float-confirm"
                  type="primary"
                  size="small"
                  @click="confirmSelectedIcons"
                >
                  {{ t('asset.confirm') }}
                </ElButton>
              </div>
            </div>
          </template>

          <ElCollapseItem name="5">
            <template #title>
              <div
                class="icon-collapse-title"
                ref="iconTitleRef"
                style="display: inline-block; position: relative"
              >
                <ElText tag="b" size="small">{{ t('iconDemo.icon') }}</ElText>
              </div>
            </template>
            <div class="collapse-item-icon-area">
              <ElScrollbar
                ref="scrollbarRef"
                :height="filterListHeight(AssetstatisticsData.Icon, 25)"
                @scroll="handleScroll"
              >
                <ElText v-if="!AssetstatisticsData.Icon?.length" size="small" class="filter-empty">
                  {{ t('common.noData') }}
                </ElText>
                <ElRow style="margin-top: 10px; margin-left: 10px">
                  <ElCol
                    :span="8"
                    v-for="iconItem in AssetstatisticsData.Icon"
                    :key="iconItem.value"
                  >
                    <ElBadge :value="iconItem.number" :max="99" style="font-size: 8px">
                      <ElTooltip :content="iconItem.icon_hash" placement="top-start">
                        <img
                          :src="'/images/icon/' + iconItem.icon_hash + '.png'"
                          alt="Icon"
                          style="width: 30px; height: 30px"
                          :class="{
                            'selected-icon': selectedIcons.some(
                              (i) => i.icon_hash === iconItem.icon_hash
                            )
                          }"
                          @click="toggleSelectIcon(iconItem)"
                        />
                      </ElTooltip>
                    </ElBadge>
                  </ElCol>
                </ElRow>
              </ElScrollbar>
            </div>
          </ElCollapseItem>
        </ElCollapse>
      </ElCard>
    </ElCol>
    <ElCol
      :xs="24"
      :sm="statisticsHidden ? 24 : 12"
      :md="statisticsHidden ? 24 : 16"
      :lg="statisticsHidden ? 24 : 19"
      :xl="statisticsHidden ? 24 : 20"
    >
      <ElRow>
        <ElCol :span="24">
          <ElCard>
            <Table
              :columns="allSchemas.tableColumns"
              :data="dataList"
              :empty-text="emptyHint"
              stripe
              :border="true"
              :loading="loading"
              size="small"
              :max-height="tableMaxHeight"
              @filter-change="filterChange"
              :resizable="true"
              @register="tableRegister"
              :headerCellStyle="tableHeaderColor"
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
              :style="{
                fontFamily:
                  '-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,Helvetica Neue,Arial,Noto Sans,sans-serif,Apple Color Emoji,Segoe UI Emoji,Segoe UI Symbol,Noto Color Emoji'
              }"
              class="asset-table"
            />
          </ElCard>
        </ElCol>
        <ElCol :span="24">
          <ElCard>
            <ElPagination
              v-if="total > 0"
              v-model:pageSize="pageSize"
              v-model:currentPage="currentPage"
              :page-sizes="[10, 20, 50, 100, 200, 500, 1000]"
              layout="total, sizes, prev, pager, next, jumper"
              :total="total"
            />
          </ElCard>
        </ElCol>
      </ElRow>
    </ElCol>
  </ElRow>
  <div v-if="activeSegment != 'tableSegment'" v-loading="loading">
    <ElRow :gutter="20" type="flex" justify="start" wrap>
      <ElCol
        :span="6"
        v-for="(site, idx) in websites"
        :key="idx"
        style="margin-bottom: 20px; display: flex; flex-direction: column; height: 350px"
      >
        <ElCard
          :body-style="{ padding: '0px', height: '100%', width: '100%' }"
          style="display: flex; flex-direction: column; height: 100%"
        >
          <!-- 占位符，在图片未加载成功时显示 -->
          <div
            v-if="imageLoadStates[site.ResponseBodyHash] !== 'loaded'"
            style="
              width: 100%;
              height: 100%;
              max-height: 270px;
              background-color: #f0f0f0;
              display: flex;
              justify-content: center;
              align-items: center;
              color: #ccc;
            "
          >
            <span v-if="site.type == 'http'">{{ t('localization.noPictures') }}</span>
            <span v-else>{{ site.service }}</span>
          </div>
          <!-- 图片元素，先隐藏，加载成功后再显示 -->
          <img
            v-show="imageLoadStates[site.ResponseBodyHash] === 'loaded'"
            :src="`/images/screenshots/${site.ResponseBodyHash}.png`"
            alt="screenshot"
            style="width: 100%; height: 100%; max-height: 270px"
            @click="handleImageClick(`/images/screenshots/${site.ResponseBodyHash}.png`)"
            @load="handleImageLoad(site.ResponseBodyHash)"
            @error="handleImageError(site.ResponseBodyHash)"
          />
          <!-- 隐藏的预加载图片，用于在不显示时也能触发加载事件 -->
          <img
            v-if="imageLoadStates[site.ResponseBodyHash] !== 'loaded'"
            v-show="false"
            :src="`/images/screenshots/${site.ResponseBodyHash}.png`"
            @load="handleImageLoad(site.ResponseBodyHash)"
            @error="handleImageError(site.ResponseBodyHash)"
          />
          <template #footer>
            <ElRow>
              <ElCol
                style="overflow: hidden; text-overflow: ellipsis; white-space: nowrap"
                :span="20"
              >
                <ElText>
                  {{ site.type == 'http' ? site.title : site.service }}
                </ElText>
              </ElCol>
              <ElCol :span="4" v-if="site.type == 'http'">
                <Icon
                  icon="clarity:circle-solid"
                  :color="getStatusColor(site.statuscode)"
                  :size="6"
                  style="transform: translateY(-30%)"
                />
                <ElText style="margin-left: 5px">{{ site.statuscode }}</ElText>
              </ElCol>
            </ElRow>
            <ElRow>
              <ElCol
                :span="20"
                style="overflow: hidden; text-overflow: ellipsis; white-space: nowrap"
              >
                <a
                  v-if="siteHref(site)"
                  :href="siteHref(site) || undefined"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="site-link"
                >
                  <Icon
                    icon="carbon:link"
                    :size="16"
                    style="margin-right: 5px"
                    v-if="site.type == 'http'"
                  />
                  {{ site.type == 'http' ? site.url : site.host }}
                </a>
                <ElText v-else style="font-weight: bold">
                  {{ site.type == 'http' ? site.url : site.host }}
                </ElText>
              </ElCol>
              <ElCol :span="4">
                <ElTag>{{ site.port }}</ElTag>
              </ElCol>
            </ElRow>
          </template>
        </ElCard>
      </ElCol>
      <ElCol :span="24">
        <ElCard>
          <ElPagination
            v-if="total > 0"
            :loading="loading"
            v-model:pageSize="pageSize"
            v-model:currentPage="currentPage"
            :page-sizes="[20, 40, 60, 100, 200, 400, 600, 1000]"
            layout="total, sizes, prev, pager, next, jumper"
            :total="total"
          />
        </ElCard>
      </ElCol>
    </ElRow>
  </div>

  <Dialog
    v-model="detailVisible"
    :title="t('asset.detail')"
    center
    style="border-radius: 15px; box-shadow: 5px 5px 10px rgba(0, 0, 0, 0.3)"
    width="50%"
  >
    <AssetDetail2 :id="detailId" :host="detailhost" :ip="detailip" :port="detailport" />
  </Dialog>
</template>

<style lang="less">
.el-popper.is-dark.tagtooltip {
  max-width: 50% !important;
  line-height: 24px;
}
</style>
<style lang="less" scoped>
.site-link {
  font-weight: bold;
  color: #60a0ef;
  text-decoration: none;
}
.site-link:hover {
  text-decoration: underline;
}
.icon-selection-float-abs {
  left: 0; // 靠左对齐icon块
  bottom: 100%; // 下边界紧贴icon块上边界
  margin-bottom: 4px; // 微小间隔
  z-index: 220;
  background: var(--app-surface);
  border-radius: 10px;
  box-shadow: 0 2px 8px #aaa;
  padding: 8px 14px 10px 14px;
  min-width: 120px;
  border: 1px solid #e3e4e6;
}
.icon-collapse-title {
  position: relative;
  z-index: 10;
}
.selected-icon {
  border: 2px solid #409eff;
  box-shadow: 0 0 4px #409eff;
  border-radius: 5px;
}
.icon-selection-float {
  position: absolute;
  right: 8px;
  top: 2px;
  z-index: 100;
  background: var(--app-surface);
  border-radius: 10px;
  box-shadow: 0 2px 8px #aaa;
  padding: 8px 14px 10px 14px;
  min-width: 120px;
  border: 1px solid #e3e4e6;
  /* 可根据实际位置微调 */
}
.float-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  color: #555;
  font-size: 12px;
  margin-bottom: 4px;
}
.icon-selection-close {
  color: #bbb;
  font-size: 18px;
  cursor: pointer;
  margin-left: 12px;
  transition: color 0.2s;
}
.icon-selection-close:hover {
  color: #ff4949;
}
.float-body {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
}
.icon-selection-img {
  margin: 0 2px 2px 0;
}
.icon-selection-img img {
  width: 22px;
  height: 22px;
  border-radius: 4px;
  border: 1px solid #e3e3e3;
  margin-right: 2px;
  background: #fafafa;
}
.float-confirm {
  margin-left: 10px;
}

// 优化表格滚动性能
:deep(.asset-table) {
  .el-table__body-wrapper {
    // 启用硬件加速
    transform: translateZ(0);
    -webkit-transform: translateZ(0);
    will-change: scroll-position;
    // 优化滚动性能
    -webkit-overflow-scrolling: touch;
    overflow-anchor: none;

    // 防止滚动时重排
    .el-table__body {
      transform: translateZ(0);
      -webkit-transform: translateZ(0);
    }
  }

  // 优化单元格滚动条性能
  .el-scrollbar {
    .el-scrollbar__wrap {
      // 启用硬件加速
      transform: translateZ(0);
      -webkit-transform: translateZ(0);
      will-change: scroll-position;
      -webkit-overflow-scrolling: touch;
    }
  }

  // 优化滚动条
  .el-scrollbar__bar {
    // 启用硬件加速
    transform: translateZ(0);
    -webkit-transform: translateZ(0);
  }
}

// 优化表格单元格内容
:deep(.asset-table .el-table__cell) {
  // 防止内容变化导致重排
  contain: layout style paint;

  .scrollbar-demo-item {
    // 启用硬件加速
    transform: translateZ(0);
    -webkit-transform: translateZ(0);
  }
}
/* 侧栏筛选区块：紧凑折叠头 + 空态提示，避免空列表撑出长条空白 */
.filter-empty {
  display: block;
  padding: 6px 2px;
  color: var(--el-text-color-placeholder);
}

:deep(.el-collapse) {
  border-top: none;
  border-bottom: none;
}

:deep(.el-collapse-item__header) {
  height: 40px;
  padding: 0 2px;
  font-weight: 600;
  color: var(--el-text-color-primary);
  border-bottom: 1px solid var(--app-border);
}

:deep(.el-collapse-item__wrap) {
  border-bottom: none;
}

:deep(.el-collapse-item__content) {
  padding: 8px 2px 12px;
}

:deep(.el-card__body) {
  padding: 16px 16px 8px;
}

// 行内备注：默认无边框，hover/聚焦才显示边框——避免每行放一个输入框把行高撑起来
:deep(.remark-cell-input) {
  .el-input__wrapper {
    box-shadow: none;
    background: transparent;
    padding: 0 6px;
  }

  &:hover .el-input__wrapper,
  &.is-focus .el-input__wrapper {
    box-shadow: 0 0 0 1px var(--el-border-color) inset;
    background: var(--el-fill-color-blank);
  }

  .el-input__inner {
    height: 26px;
  }
}
</style>
