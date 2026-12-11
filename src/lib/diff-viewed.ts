export type ViewedDiffType = 'uncommitted' | 'branch'

/** GitHub `FileViewedState` for one PR file. */
export interface GithubFileViewedState {
  path: string
  state: 'VIEWED' | 'UNVIEWED' | 'DISMISSED'
}

export interface DiffViewedFiles {
  /** path -> DiffFile.hash at the time the file was marked viewed */
  local: Record<string, string>
  github: GithubFileViewedState[] | null
}

/**
 * A file is viewed when its local mark matches the current patch, or (branch
 * diffs only) GitHub reports it VIEWED.
 */
export function computeViewedPaths(
  files: readonly { path: string; hash: string }[],
  data: DiffViewedFiles | undefined,
  diffType: ViewedDiffType
): Set<string> {
  const viewed = new Set<string>()
  if (!data) return viewed
  const githubViewed = new Set(
    diffType === 'branch'
      ? (data.github ?? [])
          .filter(file => file.state === 'VIEWED')
          .map(file => file.path)
      : []
  )
  for (const { path, hash } of files) {
    if (data.local[path] === hash || githubViewed.has(path)) viewed.add(path)
  }
  return viewed
}

/** Optimistic cache update for a toggle. Unchecking clears both sources. */
export function applyViewedToggle(
  data: DiffViewedFiles | undefined,
  path: string,
  hash: string,
  viewed: boolean
): DiffViewedFiles {
  const { [path]: _previous, ...rest } = data?.local ?? {}
  const local = viewed ? { ...rest, [path]: hash } : rest
  const github =
    data?.github?.map(file =>
      file.path === path
        ? {
            ...file,
            state: viewed ? ('VIEWED' as const) : ('UNVIEWED' as const),
          }
        : file
    ) ?? null
  return { local, github }
}
