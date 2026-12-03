import request from '@/axios'

export interface ConsoleDependency {
  connected: boolean
  latencyMs: number
  error?: string
}

export interface HostStats {
  cpus: number
  load1: number
  diskFreeBytes: number
  diskTotalBytes: number
  diskFreePercent: number
  memAvailablePercent: number
}

export interface ConsoleInfo {
  hostStats?: HostStats
  hostWarnings?: string[]
  version: string
  startTime: string
  uptimeSeconds: number
  uptimeHuman: string
  timezone: string
  nodeCount: number
  nodeOnline: number
  taskCount: number
  taskRunning: number
  mongo: ConsoleDependency
  redis: ConsoleDependency
  collectedAt: string
}

export const getConsoleInfoApi = (): Promise<IResponse<ConsoleInfo>> =>
  request.get({ url: '/api/console/info' })

export interface DashboardStats {
  /** 所有候选记录，包含已确认与已忽略。 */
  vulnerability: number
  vulnPending: number
  vulnIgnored: number
  vulnConfirmed: number
}

export const getDashboardStatsApi = (): Promise<IResponse<DashboardStats>> =>
  request.post({ url: '/api/dashboard/stats', data: {} })
export interface DashboardTrend {
  days: number
  timezone: string
  start: string
  end: string
  labels: string[]
  assets: number[]
  vulns: number[]
}

// 按天趋势：仪表盘只调过 /stats，这个接口一直没人用（ui_api_closure 里挂着例外）。
// 资产与漏洞两条序列一起返回，画图不必再聚合。
export const getDashboardTrendApi = (days = 7): Promise<IResponse<DashboardTrend>> =>
  request.post({ url: '/api/dashboard/trend', data: { days } })

// 测绘容量（2026-12-02）：界面要能看到「还有多少没扫、还要多久」，而不是只能靠人问。
// 与 MCP 的 get_mapping_status 同源（services/mapping.StatusOf）。
export interface MappingStatus {
  roots: {
    inLibrary: number
    registrable: number
    scanned: number
    neverScanned: number
    dirty: number
  }
  rate: { finished24h: number; tasksPerHour: number; etaDays: number }
  // lowYieldPct 是**最近 24 小时**窗口的低产率；历史全量在 lowYieldAll。
  quality: {
    windowHours: number
    finishedWindow: number
    lowYieldWindow: number
    lowYieldPct: number
    finishedAll: number
    lowYieldAll: number
  }
  queue: { pending: number; running: number }
  samples: string[]
}

export const getMappingStatusApi = () =>
  request.get<MappingStatus>({ url: '/api/system/mapping-status' })
