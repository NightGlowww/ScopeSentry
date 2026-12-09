import { describe, expect, it } from 'vitest'
import {
  buildInitialProjectState,
  buildProjectNameMap,
  flattenProjectOptions,
  formatTaskTimestamp,
  sortedProjectTags,
  sortProjectItems,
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

  it('sorts projects by assets, tasks, recent scan, or name without mutating input', () => {
    const items = [
      { id: '1', name: 'zeta', AssetCount: 10, taskCount: 2, lastTaskAt: '2026-12-01 10:00:00' },
      { id: '2', name: 'alpha', AssetCount: 50, taskCount: 1, lastTaskAt: '2026-12-03 08:00:00' },
      { id: '3', name: 'beta', AssetCount: 5, taskCount: 9, lastTaskAt: '' }
    ]
    expect(sortProjectItems(items, 'asset_desc').map((x) => x.id)).toEqual(['2', '1', '3'])
    expect(sortProjectItems(items, 'task_desc').map((x) => x.id)).toEqual(['3', '1', '2'])
    expect(sortProjectItems(items, 'recent_desc').map((x) => x.id)).toEqual(['2', '1', '3'])
    expect(sortProjectItems(items, 'name_asc').map((x) => x.id)).toEqual(['2', '3', '1'])
    expect(items[0].id).toBe('1')
  })

  it('orders non-All tag tabs by count descending then alphabetically', () => {
    const tags = sortedProjectTags({
      All: 432,
      artex: 2,
      bugcrowd: 130,
      hackerone: 160,
      vulbox: 4,
      extra: 4
    })
    expect(tags).toEqual(['hackerone', 'bugcrowd', 'extra', 'vulbox', 'artex'])
  })
})
