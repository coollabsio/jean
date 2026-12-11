import type { DirEntry } from '@/types/projects'

export type FolderSort = 'repos' | 'az' | 'za'

export const FOLDER_SORT_LABELS: Record<FolderSort, string> = {
  repos: 'Git repos first',
  az: 'Name A–Z',
  za: 'Name Z–A',
}

const byName = (a: DirEntry, b: DirEntry) =>
  a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })

/** Folders to show in the picker: hidden filter, name filter, then sort. */
export function visibleFolderEntries(
  entries: readonly DirEntry[],
  {
    query,
    sort,
    showHidden,
  }: { query: string; sort: FolderSort; showHidden: boolean }
): DirEntry[] {
  const needle = query.trim().toLowerCase()
  const rows = entries.filter(
    entry =>
      (showHidden || !entry.is_hidden) &&
      (!needle || entry.name.toLowerCase().includes(needle))
  )
  if (sort === 'za') return rows.sort((a, b) => byName(b, a))
  if (sort === 'az') return rows.sort(byName)
  return rows.sort(
    (a, b) => Number(b.is_git_repo) - Number(a.is_git_repo) || byName(a, b)
  )
}
