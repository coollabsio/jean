import { useMemo } from 'react'
import {
  useLoadedAdvisoryContexts,
  useLoadedIssueContexts,
  useLoadedPRContexts,
  useLoadedSecurityContexts,
} from '@/services/github'
import { useWorktree } from '@/services/projects'
import { useChatStore } from '@/store/chat-store'
import {
  repoFromGitHubUrl,
  type GitHubItemRef,
} from '@/store/github-item-panel-store'

/**
 * Issues, PRs, alerts, and advisories attached to a worktree: the ones linked
 * to the worktree, then the ones loaded as context in its active session.
 */
export function useAttachedGitHubItems(
  worktreeId: string | null
): GitHubItemRef[] {
  const { data: worktree } = useWorktree(worktreeId)
  const sessionId = useChatStore(state =>
    worktreeId ? (state.activeSessionIds[worktreeId] ?? null) : null
  )
  const { data: prs } = useLoadedPRContexts(sessionId, worktreeId)
  const { data: issues } = useLoadedIssueContexts(sessionId, worktreeId)
  const { data: alerts } = useLoadedSecurityContexts(sessionId, worktreeId)
  const { data: advisories } = useLoadedAdvisoryContexts(sessionId, worktreeId)

  return useMemo(() => {
    if (!worktree) return []
    const base = { projectPath: worktree.path, projectId: worktree.project_id }
    const items: GitHubItemRef[] = []
    const seen = new Set<string>()
    const add = (item: Omit<GitHubItemRef, 'projectPath' | 'projectId'>) => {
      // The worktree's own link has no repo, so match on type and id only
      const key = `${item.type}:${item.ghsaId ?? item.number}`
      if (seen.has(key)) return
      seen.add(key)
      items.push({ ...base, ...item })
    }

    if (worktree.pr_number)
      add({
        type: 'pr',
        number: worktree.pr_number,
        repo: repoFromGitHubUrl(worktree.pr_url),
      })
    if (worktree.issue_number)
      add({ type: 'issue', number: worktree.issue_number })
    if (worktree.security_alert_number)
      add({ type: 'security', number: worktree.security_alert_number })
    if (worktree.advisory_ghsa_id)
      add({ type: 'advisory', number: 0, ghsaId: worktree.advisory_ghsa_id })

    for (const pr of prs ?? [])
      add({
        type: 'pr',
        number: pr.number,
        repo: `${pr.repoOwner}/${pr.repoName}`,
      })
    for (const issue of issues ?? [])
      add({
        type: 'issue',
        number: issue.number,
        repo: `${issue.repoOwner}/${issue.repoName}`,
      })
    for (const alert of alerts ?? [])
      add({ type: 'security', number: alert.number })
    for (const advisory of advisories ?? [])
      add({ type: 'advisory', number: 0, ghsaId: advisory.ghsaId })

    return items
  }, [worktree, prs, issues, alerts, advisories])
}
