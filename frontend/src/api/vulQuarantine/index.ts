import request from '@/axios'
import type {
  VulnQuarantineAction,
  VulnQuarantineListQuery,
  VulnQuarantineListResult,
  VulnQuarantineTriageResult
} from './types'

// 漏洞隔离区：自动核验挡下的候选先落在这里，等人（或 Agent）复核。
// 此前只有写入方没有读入口，界面只能看到一个总数——这条链路是断的。
export const listVulnQuarantineApi = (
  payload: VulnQuarantineListQuery
): Promise<IResponse<VulnQuarantineListResult>> => {
  return request.post({ url: '/api/assets/vulnerability/quarantine/list', data: payload })
}

// 处置：confirm 放回看板 / reject 标记已处理 / reopen 回到待复核。
// 回执给的是真实改到的数量，不是请求条数。
export const triageVulnQuarantineApi = (payload: {
  ids: string[]
  action: VulnQuarantineAction
  operator?: string
}): Promise<IResponse<VulnQuarantineTriageResult>> => {
  return request.post({ url: '/api/assets/vulnerability/quarantine/triage', data: payload })
}
