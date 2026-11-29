// 漏洞隔离区（vulnerabilityQuarantine）的读写结构。
// 字段与后端 services/vulnverify/quarantine.go 及库里实际存的列一一对应。
export interface VulnQuarantineRow {
  id: string
  url: string
  vulname: string
  matched: string
  level: string
  reason: string
  time: string
  quarantinedAt?: string
  taskName: string
  rootdomain?: string
  hash?: string
  status: number
  rejectedBy?: string
  rejectedAt?: string
}

export interface VulnQuarantineListQuery {
  keyword?: string
  reason?: string
  level?: string
  taskName?: string
  status?: number
  pageIndex: number
  pageSize: number
}

export interface VulnQuarantineListResult {
  list: VulnQuarantineRow[]
  total: number
  pageIndex: number
  pageSize: number
  pageSizeCapped?: number
}

export type VulnQuarantineAction = 'confirm' | 'reject' | 'reopen'

export interface VulnQuarantineTriageResult {
  action: string
  requested: number
  confirmed: number
  rejected: number
  reopened: number
  missing?: string[]
}
