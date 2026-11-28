import { dateUtil } from '@/utils/dateUtil'
import { reactive, toRefs } from 'vue'
import { tryOnMounted, tryOnUnmounted } from '@vueuse/core'
import { i18n } from '@/plugins/vueI18n'

export const useNow = (immediate = true) => {
  let timer: IntervalHandle

  const state = reactive({
    year: 0,
    month: 0,
    week: '',
    day: 0,
    hour: '',
    minute: '',
    second: 0,
    meridiem: ''
  })

  const update = () => {
    const now = dateUtil()

    const h = now.format('HH')
    const m = now.format('mm')
    const s = now.get('s')

    state.year = now.get('y')
    state.month = now.get('M') + 1
    // 星期几也要按语言渲染：锁屏页在英文界面里原来显示「星期三」。
    // 用 7 个具名 key 而不是数组：vue-i18n 的 tm() 返回的是 message 对象，
    // 直接 String() 会得到函数源码；数字段路径（weekday.0）也不稳。
    const idx = now.day()
    // i18n.global.t 在类型上是 Composer 与 Legacy 的联合，直接调会报「不可调用」；
    // 这里只用到 (key) => string 这一种签名
    const gt = i18n.global.t as unknown as (key: string) => string
    // 七个 key 写成字面量而不是拼字符串：i18n_keys 门禁只认「字面量 key 的 t 调用」，
    // 拼接出来的 key 它看不见，写错也不会有人报（这里以前就是这么漏的）
    const names = [
      gt('common.weekday.sun'),
      gt('common.weekday.mon'),
      gt('common.weekday.tue'),
      gt('common.weekday.wed'),
      gt('common.weekday.thu'),
      gt('common.weekday.fri'),
      gt('common.weekday.sat')
    ]
    state.week = gt('common.weekdayPrefix') + (names[idx] || '')
    state.day = now.get('date')
    state.hour = h
    state.minute = m
    state.second = s

    state.meridiem = now.format('A')
  }

  function start() {
    update()
    clearInterval(timer)
    timer = setInterval(() => update(), 1000)
  }

  function stop() {
    clearInterval(timer)
  }

  tryOnMounted(() => {
    immediate && start()
  })

  tryOnUnmounted(() => {
    stop()
  })

  return {
    ...toRefs(state),
    start,
    stop
  }
}
