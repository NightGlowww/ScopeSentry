/**
 * IP 列表「端口被截断」提示的判定与参数。
 *
 * 为什么单独抽出来（2026-11-30）：服务端把单 IP 的展开行截到 200 行并回 portsTruncated / portsTotal，
 * 列表页必须把这件事显示出来，否则用户会以为这个 IP 就只有这些端口。
 * 这段判断原本内联在 IP.vue 的 columns 里，既没法单测、也没法在浏览器自动化之外验证，
 * 抽成纯函数后用 src/utils/ipRowHint.spec.ts 钉住边界（portsTotal 可能缺失或是字符串）。
 */

export interface IpRowLike {
  portsTruncated?: boolean | null
  portsTotal?: number | string | null
}

/** 只有明确标了 portsTruncated 才提示；缺字段(false/null/undefined)一律不提示。 */
export function shouldShowPortsTruncated(row?: IpRowLike | null): boolean {
  return row?.portsTruncated === true
}

/** tooltip 里的总数：缺失或非法时回 0，绝不让 NaN 进文案。 */
export function portsTruncatedTotal(row?: IpRowLike | null): number {
  const raw = row?.portsTotal
  if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
    return Math.trunc(raw)
  }
  if (typeof raw === 'string') {
    const n = Number(raw)
    if (Number.isFinite(n) && n > 0) {
      return Math.trunc(n)
    }
  }
  return 0
}