import { describe, expect, it } from 'vitest'
import { portsTruncatedTotal, shouldShowPortsTruncated } from './ipRowHint'

describe('shouldShowPortsTruncated', () => {
  it('只在明确标记时提示', () => {
    expect(shouldShowPortsTruncated({ portsTruncated: true })).toBe(true)
    expect(shouldShowPortsTruncated({ portsTruncated: false })).toBe(false)
    expect(shouldShowPortsTruncated({})).toBe(false)
    expect(shouldShowPortsTruncated(null)).toBe(false)
    expect(shouldShowPortsTruncated(undefined)).toBe(false)
  })
})

describe('portsTruncatedTotal', () => {
  it('数字直接用，浮点向下取整', () => {
    expect(portsTruncatedTotal({ portsTotal: 1814 })).toBe(1814)
    expect(portsTruncatedTotal({ portsTotal: 12.7 })).toBe(12)
  })
  it('字符串数字也能解析（Mongo/JSON 往返后常见）', () => {
    expect(portsTruncatedTotal({ portsTotal: '1814' })).toBe(1814)
  })
  it('缺失或非法回 0，不产生 NaN', () => {
    expect(portsTruncatedTotal({})).toBe(0)
    expect(portsTruncatedTotal({ portsTotal: null })).toBe(0)
    expect(portsTruncatedTotal({ portsTotal: 'abc' })).toBe(0)
    expect(portsTruncatedTotal({ portsTotal: -5 })).toBe(0)
    expect(portsTruncatedTotal({ portsTotal: 'Infinity' })).toBe(0)
  })
})