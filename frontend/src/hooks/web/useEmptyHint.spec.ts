import { describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'

// useEmptyHint 只依赖 t()，把它换成直译，测试关注「错误态优先于筛选态」这一条优先级
vi.mock('@/hooks/web/useI18n', () => ({
  useI18n: () => ({ t: (key: string, args?: Record<string, unknown>) => (args ? key + ':' + JSON.stringify(args) : key) })
}))

import { useEmptyHint } from './useEmptyHint'

describe('useEmptyHint', () => {
  it('加载失败时优先提示加载失败，而不是「暂无数据」', () => {
    const search = ref('')
    const hint = useEmptyHint(search, () => true)
    expect(hint.value).toBe('common.loadFailed')
  })

  it('筛选条件优先级：任务 > 主机 > 通用筛选 > 默认', () => {
    expect(useEmptyHint(ref('task=="t1"')).value).toContain('smartEmpty.task')
    expect(useEmptyHint(ref('domain=="h1"')).value).toContain('smartEmpty.domain')
    expect(useEmptyHint(ref('port==443')).value).toBe('smartEmpty.filtered')
    expect(useEmptyHint(ref('')).value).toBe('common.noData')
  })

  it('没有传错误取值函数时不会误报加载失败', () => {
    expect(useEmptyHint(ref('')).value).toBe('common.noData')
  })
})