export interface ProjectTreeNode {
  value: string
  label: string
  children?: ProjectTreeNode[]
}

export interface ProjectSelectOption {
  label: string
  value: string
  tag?: string
}

/**
 * Formats a Date into `<YYYYMMDD-HHmm>` local time for default project scan task names.
 */
export function formatTaskTimestamp(d: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}`
}

/**
 * Flattens the tag-grouped project tree returned by `/api/project/all` into selectable project options.
 */
export function flattenProjectOptions(nodes: ProjectTreeNode[]): ProjectSelectOption[] {
  const out: ProjectSelectOption[] = []
  const walk = (items: ProjectTreeNode[], tag = '') => {
    for (const n of items || []) {
      if (!n) continue
      if (n.children && n.children.length) {
        walk(n.children, n.label || tag)
      } else if (n.value && !String(n.value).startsWith('parent-')) {
        out.push({ label: n.label, value: String(n.value), tag })
      }
    }
  }
  walk(nodes)
  return out
}

/**
 * Builds a project ID -> project name lookup map from the project tree.
 */
export function buildProjectNameMap(nodes: ProjectTreeNode[]): Record<string, string> {
  const map: Record<string, string> = {}
  for (const item of flattenProjectOptions(nodes)) {
    map[item.value] = item.label
  }
  return map
}

/**
 * Computes initial `AddTask` fields when launching a scan pre-bound to a project.
 */
export function buildInitialProjectState(
  projectId: string,
  projectName?: string,
  now: Date = new Date()
) {
  return {
    targetSource: 'project',
    project: [projectId],
    bindProject: projectId,
    name: projectName ? `${projectName}-${formatTaskTimestamp(now)}` : ''
  }
}

export type ProjectSortKey = 'asset_desc' | 'task_desc' | 'recent_desc' | 'name_asc'

export interface ProjectListItem {
  id: string
  name: string
  AssetCount?: number
  taskCount?: number
  lastTaskAt?: string
  [key: string]: any
}

/**
 * Sorts a slice of project cards/rows for client-side display without mutating the source array.
 */
export function sortProjectItems<T extends ProjectListItem>(
  items: T[],
  sortKey: ProjectSortKey
): T[] {
  const copy = [...(items || [])]
  switch (sortKey) {
    case 'task_desc':
      return copy.sort(
        (a, b) =>
          (b.taskCount ?? 0) - (a.taskCount ?? 0) || (b.AssetCount ?? 0) - (a.AssetCount ?? 0)
      )
    case 'recent_desc':
      return copy.sort((a, b) =>
        String(b.lastTaskAt || '').localeCompare(String(a.lastTaskAt || ''))
      )
    case 'name_asc':
      return copy.sort((a, b) => String(a.name || '').localeCompare(String(b.name || '')))
    case 'asset_desc':
    default:
      return copy.sort(
        (a, b) =>
          (b.AssetCount ?? 0) - (a.AssetCount ?? 0) || (b.taskCount ?? 0) - (a.taskCount ?? 0)
      )
  }
}

/**
 * Orders non-`All` project tag tabs by project count descending, then alphabetically.
 */
export function sortedProjectTags(tagCounts: Record<string, number> | null | undefined): string[] {
  if (!tagCounts) return []
  return Object.keys(tagCounts)
    .filter((k) => k !== 'All')
    .sort((a, b) => (tagCounts[b] ?? 0) - (tagCounts[a] ?? 0) || a.localeCompare(b))
}
