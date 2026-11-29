import { computed, type Ref } from 'vue'
import { useI18n } from '@/hooks/web/useI18n'

/**
 * 把资产页的搜索表达式翻译成人话，用于空状态提示。
 * 例：task=="x" → 当前筛选（任务：x）没有结果
 *      domain=="x" → 当前筛选（主机：x）没有结果
 * 无筛选时回退到默认文案（"暂无数据"）。
 *
 * 第二个参数是「这次加载是否失败」的取值函数：传了并且为 true 时优先显示「加载失败，请重试」，
 * 因为「请求失败」和「确实没数据」在界面上长得一模一样，用户没法区分（2026-11-30 UX 审计）。
 * 用取值函数而不是直接传 Ref，是为了让调用点不必关心声明顺序（<script setup> 里 fetchError 常在后面才解构）。
 */
export const useEmptyHint = (searchParams: Ref<string>, isLoadFailed?: () => boolean) => {
  const { t } = useI18n()
  return computed(() => {
    if (isLoadFailed && isLoadFailed()) return t('common.loadFailed')
    const s = (searchParams.value || '').trim()
    const task = /task\s*==\s*"([^"]+)"/.exec(s)
    const domain = /domain\s*==\s*"([^"]+)"/.exec(s)
    if (task) return t('smartEmpty.task', { v: task[1] })
    if (domain) return t('smartEmpty.domain', { v: domain[1] })
    if (s) return t('smartEmpty.filtered')
    return t('common.noData')
  })
}