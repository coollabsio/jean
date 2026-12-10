import type { Project } from '@/types/projects'

/** One repository in the palette: all its copies on the Jean servers. */
export interface ProjectCopies {
  /** Copy the palette opens. */
  primary: Project
  /** Every copy, `primary` first. */
  copies: Project[]
  repoKey: string | null
}

/**
 * Group copies of one repository (same repo key) into one entry. The entry
 * opens the online copy that was used last. Projects without a repo key stay
 * alone.
 */
export function groupProjectCopies(
  projects: Project[],
  repoKeys: ReadonlyMap<string, string>,
  accessedAt: Readonly<Record<string, number>>
): ProjectCopies[] {
  const groups = new Map<string, Project[]>()
  for (const project of projects) {
    const key = repoKeys.get(project.id) ?? `project:${project.id}`
    const group = groups.get(key)
    if (group) group.push(project)
    else groups.set(key, [project])
  }
  return [...groups.values()].map(group => {
    const copies = [...group].sort(
      (a, b) =>
        Number(!!a.offline) - Number(!!b.offline) ||
        (accessedAt[b.id] ?? 0) - (accessedAt[a.id] ?? 0)
    )
    const primary = copies[0] as Project
    return { primary, copies, repoKey: repoKeys.get(primary.id) ?? null }
  })
}
