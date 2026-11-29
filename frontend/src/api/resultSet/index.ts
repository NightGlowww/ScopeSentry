import request from '@/axios'

// 结果集：把选中项存下来，之后取回或直接当任务目标（对标 ARL-Next save_result_set）。
// 只有 MCP 的话结果集只有 agent 能用，界面这里补的是人走的那条路。

export interface ResultSetMeta {
  id: string
  type: string
  total: number
  note: string
  createdBy: string
  createdAt: string
}

export interface ResultSetDetail extends ResultSetMeta {
  items: string[]
}

export interface CreateResultSetPayload {
  items?: string[]
  assetType?: string
  ids?: string[]
  type?: string
  note?: string
}

export const createResultSetApi = (data: CreateResultSetPayload) => {
  return request.post({ url: '/api/result-set', data })
}

export const listResultSetApi = () => {
  return request.get({ url: '/api/result-set/list' })
}

export const getResultSetApi = (id: string) => {
  return request.get({ url: '/api/result-set/' + id })
}

export const deleteResultSetApi = (ids: string[]) => {
  return request.post({ url: '/api/result-set/delete', data: { ids, confirm: true } })
}