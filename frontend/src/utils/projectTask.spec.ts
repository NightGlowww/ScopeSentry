import { describe, expect, it } from 'vitest'
import {
  buildInitialProjectState,
  buildProjectNameMap,
  flattenProjectOptions,
  formatTaskTimestamp,
  type ProjectTreeNode
} from './projectTask'

describe('projectTask helpers', () => {
  const tree: ProjectTreeNode[] = [
    {
      label: 'hackerone',
      value: 'parent-hackerone',
      children: [
        { label: 'acme-corp', value: '6b1000000000000000000001' },
        { label: 'beta-inc', value: '6b1000000000000000000002' }
      ]
    },
    {
      label: 'internal',
      value: '',
      children: [{ label: 'own-infra', value: '6b1000000000000000000003' }]
    }
  ]

  it('formats YYYYMMDD-HHmm timestamp', () => {
    const d = new Date(2026, 11, 9, 2, 5, 42)
    expect(formatTaskTimestamp(d)).toBe('20261209-0205')
  })

  it('flattens tag-grouped tree into project options and skips parent placeholders', () => {
    expect(flattenProjectOptions(tree)).toEqual([
      { label: 'acme-corp', value: '6b1000000000000000000001', tag: 'hackerone' },
      { label: 'beta-inc', value: '6b1000000000000000000002', tag: 'hackerone' },
      { label: 'own-infra', value: '6b1000000000000000000003', tag: 'internal' }
    ])
  })

  it('builds id -> name map from tree', () => {
    expect(buildProjectNameMap(tree)).toEqual({
      '6b1000000000000000000001': 'acme-corp',
      '6b1000000000000000000002': 'beta-inc',
      '6b1000000000000000000003': 'own-infra'
    })
  })

  it('builds initial project scan state with default timestamped task name', () => {
    const d = new Date(2026, 0, 2, 14, 7)
    expect(buildInitialProjectState('6b1000000000000000000001', 'acme-corp', d)).toEqual({
      targetSource: 'project',
      project: ['6b1000000000000000000001'],
      bindProject: '6b1000000000000000000001',
      name: 'acme-corp-20260102-1407'
    })
    expect(buildInitialProjectState('6b1000000000000000000001', '', d).name).toBe('')
  })
})
