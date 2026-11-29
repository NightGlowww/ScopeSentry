import request from '@/axios'
import type {
  TaskData,
  taskRespData,
  TaskDetail,
  TaskProgessInfo,
  ScheduledTaskData,

  TemplateDetail
} from './types'
import type { commonRespData } from '../scommon/types'

interface TaskDataResponse {
  list: TaskData[]
  total: number
}
export const getTaskDataApi = (
  search: string,
  pageIndex: number,
  pageSize: number,
  status?: number,
  node?: string,
  bindProject?: string,
  sort?: string,
  assetYield?: string,
  assetTypes?: string[]
): Promise<IResponse<TaskDataResponse>> => {
  // bindProject：项目详情页用它列出「为这个项目跑过的任务」。
  // 注意与 task.project（资产归属数组）不同，bindProject 才是任务→项目的归属。
  // sort："<字段>:<asc|desc>"，服务端白名单校验。
  return request.post({
    url: '/api/task/',
    // assetYield/assetTypes：产出口径（对齐 ARL-Next 1.5.2），只按终态冻结的 stats 快照筛选
    data: { search, pageIndex, pageSize, status, node, bindProject, sort, assetYield, assetTypes }
  })
}

// 项目优先接入：往项目里加一批目标并建任务（项目不存在则由服务端按名字新建）。
// 这是 HuntDeck 之外的人也能用的入口——界面上不再需要「先建任务再同步到项目」。
export const ingestToProjectApi = (payload: {
  projectId?: string
  projectName?: string
  tag?: string
  targets: string
  template?: string
  node?: string[]
  autoStart?: boolean
}): Promise<IResponse<any>> => {
  return request.post({ url: '/api/task/ingest', data: payload })
}

// 任务归属补录：把已有任务挂到项目下（projectId 传空 = 解除归属）
export const assignTaskProjectApi = (ids: string[], projectId: string) => {
  return request.post({ url: '/api/task/assignProject', data: { ids, projectId } })
}

export const stopTaskApi = (ids: string[]): Promise<IResponse<TaskDataResponse>> => {
  return request.post({ url: '/api/task/stop', data: { ids } })
}

export const starTaskApi = (ids: string[]): Promise<IResponse<TaskDataResponse>> => {
  return request.post({ url: '/api/task/start', data: { ids } })
}

export const addTaskApi = (
  name: string,
  target: string,
  ignore: string,
  node: string[],
  allNode: boolean,
  duplicates: string,
  scheduledTasks: boolean,
  hour: number,
  template: string,
  targetTp: string,
  search: string,
  filter: Record<string, any>,
  targetNumber: number,
  targetIds: string[],
  project: string[],
  targetSource: string,
  day: number,
  minute: number,
  week: number,
  bindProject: string | null,
  cycleType: string,
  // 扫描策略：建任务时选中的策略 id（可空 = 不套用策略）。
  // 后端把它存进 task.policyId，建扫描载荷时按策略的插件清单收窄模板（docs/audit/SCAN_POLICY.md）。
  policyId?: string,
  // 扫描档位：空 = 按模板完整扫描；recon = 只做资产测绘（跳过 nuclei 与目录扫描）。
  // 后端 scanprofile.Apply 会把它翻译成「剔除哪些模块」，实测 nuclei 占单任务耗时的九成，
  // 所以排队紧的时候用 recon 档位几分钟就能出结果。
  scanProfile?: string,
  // 结果集当目标：与 target 互斥，服务端把 items 拼成 target（2026-11-30）
  resultSetId?: string
): Promise<IResponse<taskRespData>> => {
  return request.post({
    url: '/api/task/add',
    data: {
      resultSetId,
      name,
      target,
      ignore,
      node,
      allNode,
      duplicates,
      scheduledTasks,
      hour,
      template,
      targetTp,
      search,
      filter,
      targetNumber,
      targetIds,
      project,
      targetSource,
      day,
      minute,
      week,
      bindProject,
      cycleType,
      policyId: policyId || undefined,
      scanProfile: scanProfile || undefined
    }
  })
}

export const addScheduledTaskApi = (
  name: string,
  target: string,
  ignore: string,
  node: string[],
  allNode: boolean,
  duplicates: string,
  scheduledTasks: boolean,
  hour: number,
  template: string,
  targetTp: string,
  search: string,
  filter: Record<string, any>,
  targetNumber: number,
  targetIds: string[],
  project: string[],
  targetSource: string,
  day: number,
  minute: number,
  week: number,
  bindProject: string | null,
  cycleType: string,
  // 计划任务同样存 policyId（ScheduledTasks 里存的就是 models.Task，定时轮次会原样回读）
  policyId?: string,
  // 周期任务也能选档位：日常跑 recon、需要漏洞面时再手动完整跑一遍，是很常见的用法
  scanProfile?: string,
  // 结果集当目标：计划任务把 id 落库，每轮重新读（不是创建时冻结）
  resultSetId?: string
): Promise<IResponse<taskRespData>> => {
  return request.post({
    url: '/api/task/scheduled/add',
    data: {
      resultSetId,
      name,
      target,
      ignore,
      node,
      allNode,
      duplicates,
      scheduledTasks,
      hour,
      template,
      targetTp,
      search,
      filter,
      targetNumber,
      targetIds,
      project,
      targetSource,
      day,
      minute,
      week,
      bindProject,
      cycleType,
      policyId: policyId || undefined,
      scanProfile: scanProfile || undefined
    }
  })
}

export const updateScheduleApi = (
  id: string,
  name: string,
  target: string,
  ignore: string,
  node: string[],
  allNode: boolean,
  duplicates: string,
  scheduledTasks: boolean,
  hour: number,
  template: string,
  targetTp: string,
  search: string,
  filter: Record<string, any>,
  targetNumber: number,
  targetIds: string[],
  project: string[],
  targetSource: string,
  day: number,
  minute: number,
  week: number,
  bindProject: string | null,
  cycleType: string
): Promise<IResponse<taskRespData>> => {
  return request.post({
    url: '/api/task/scheduled/update',
    data: {
      id,
      name,
      target,
      ignore,
      node,
      allNode,
      duplicates,
      scheduledTasks,
      hour,
      template,
      targetTp,
      search,
      filter,
      targetNumber,
      targetIds,
      project,
      targetSource,
      day,
      minute,
      week,
      bindProject,
      cycleType
    }
  })
}

export const getTaskDetailApi = (id: string): Promise<IResponse<TaskDetail>> => {
  return request.post({ url: '/api/task/detail', data: { id } })
}

export const getScheduleDetailApi = (id: string): Promise<IResponse<TaskDetail>> => {
  return request.post({ url: '/api/task/scheduled/detail', data: { id } })
}

export const deleteTaskApi = (ids: string[], delA: boolean): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/delete', data: { ids, delA } })
}

export const retestTaskApi = (id: string): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/retest', data: { id } })
}

interface TaskProgessInforesp {
  list: TaskProgessInfo[]
  total: number
}
// 目标级暂停/恢复（issue #277）
export const pauseTaskTargetApi = (taskId: string, target: string): Promise<IResponse<null>> => {
  return request.post({ url: '/api/task/target/pause', data: { taskId, target } })
}

export const resumeTaskTargetApi = (taskId: string, target: string): Promise<IResponse<null>> => {
  return request.post({ url: '/api/task/target/resume', data: { taskId, target } })
}

export const getTaskProgressApi = (
  id: string,
  pageIndex: number,
  pageSize: number
): Promise<IResponse<TaskProgessInforesp>> => {
  return request.post({ url: '/api/task/progress/info', data: { id, pageIndex, pageSize } })
}

interface ScheduledTaskDataResponse {
  list: ScheduledTaskData[]
  total: number
}

export const getScheduledTaskDataApi = (
  search: string,
  pageIndex: number,
  pageSize: number
): Promise<IResponse<ScheduledTaskDataResponse>> => {
  return request.post({ url: '/api/task/scheduled', data: { search, pageIndex, pageSize } })
}

export const taskRunApi = (id: string): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/scheduled/run', data: { id } })
}

export const scheduledDeleteTaskApi = (ids: string[]): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/scheduled/delete', data: { ids } })
}

// 批量启用/停用：只切开关，其余配置沿用库里的值（不要用 update 顶替，它会按零值覆盖）。
export const setScheduledTaskStateApi = (
  ids: string[],
  enabled: boolean
): Promise<IResponse<{ updated: number; notFound: string[]; enabled: boolean }>> => {
  return request.post({ url: '/api/task/scheduled/state', data: { ids, enabled } })
}

export const getScheduledTaskPageMonitDataApi = (
  search: string,
  pageIndex: number,
  pageSize: number
): Promise<IResponse<ScheduledTaskDataResponse>> => {
  return request.post({
    url: '/api/task/scheduled/pagemonit/data',
    data: { search, pageIndex, pageSize }
  })
}

export const deleteScheduledTaskPageMonitApi = (
  ids: string[]
): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/scheduled/pagemonit/delete', data: { ids } })
}

export const updateScheduledTaskPageMonitApi = (
  hour: number,
  node: string[],
  allNode: boolean,
  scheduledTasks: boolean
): Promise<IResponse<taskRespData>> => {
  return request.post({
    url: '/api/task/scheduled/pagemonit/update',
    data: {
      hour,
      node,
      allNode,
      scheduledTasks
    }
  })
}

export const addScheduledTaskPageMonitApi = (url: string): Promise<IResponse<taskRespData>> => {
  return request.post({
    url: '/api/task/scheduled/pagemonit/add',
    data: {
      url
    }
  })
}

interface TaskDataResponse {
  list: TaskData[]
  total: number
}
export const getTemplateDataApi = (
  search: string,
  pageIndex: number,
  pageSize: number
): Promise<IResponse<TaskDataResponse>> => {
  return request.post({ url: '/api/task/template', data: { search, pageIndex, pageSize } })
}

export const getTemplateDetailApi = (id: string): Promise<IResponse<TemplateDetail>> => {
  return request.post({ url: '/api/task/template/detail', data: { id } })
}

export const saveTemplateDetailApi = (
  result: Record<string, any>,
  id: string
): Promise<IResponse<TemplateDetail>> => {
  return request.post({ url: '/api/task/template/save', data: { result, id } })
}

export const deleteTemplateDetailApi = (ids: string[]): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/template/delete', data: { ids } })
}

export const syancProjectApi = (
  ids: string[],
  option: string,
  project: string,
  tag: string,
  name: string
): Promise<IResponse<commonRespData>> => {
  return request.post({ url: '/api/task/sync', data: { ids, option, project, tag, name } })
}

interface TaskNameData {
  id: string
  name: string
}

export const getTaskNamesApi = (): Promise<IResponse<TaskNameData[]>> => {
  return request.get({ url: '/api/task/names' })
}

// 按当前筛选批量删除任务（必须带 search 或 status）
export const deleteTaskByFilterApi = (
  search: string,
  status?: number,
  // node 必须一起发给后端：界面上的筛选条件（含节点）就是删除条件，
  // 少传一个就会「按节点筛选后删掉别的节点的任务」（2026-11-28 修）
  node?: string
): Promise<IResponse<any>> =>
  request.post({
    url: '/api/task/deleteByFilter',
    data: { search, pageIndex: 1, pageSize: 10, status, node }
  })

// 各道派发闸门的拒绝次数（进程内累计，重启归零）
export const getDispatchRejectStatsApi = (): Promise<IResponse<Record<string, number>>> =>
  request.post({ url: '/api/task/dispatch-stats', data: {} })

// 最近 N 条派发拒绝记录（持久化，跨重启可查）
export const getDispatchRecentApi = (limit = 5): Promise<IResponse<any[]>> =>
  request.post({ url: '/api/task/dispatch-recent?limit=' + limit, data: {} })
