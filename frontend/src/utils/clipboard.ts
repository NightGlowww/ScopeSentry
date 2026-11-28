import { ElMessage } from 'element-plus'
import { useI18n } from '@/hooks/web/useI18n'

/**
 * 统一的复制到剪贴板：成功/失败都给 toast，避免各页面各写一遍。
 *
 * 默认文案走 i18n：以前把「已复制 / 复制失败」写成默认参数，英文界面点复制弹的还是中文。
 * 用 ?? 而不是默认参数值，是为了在调用时（而不是模块求值时）取当前语言。
 */
export const copyText = async (text?: string, okMsg?: string, failMsg?: string): Promise<void> => {
  if (!text) return
  const { t } = useI18n()
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(okMsg ?? t('common.copySuccess'))
  } catch {
    ElMessage.error(failMsg ?? t('common.copyFailed'))
  }
}
