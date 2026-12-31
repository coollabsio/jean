import { useCallback, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  runBulkInvestigation,
  trackWorktreeCreations,
} from '@/components/worktree/bulkInvestigateUtils'
import { openProjectMatch } from '@/components/worktree/hooks/useNewWorktreeHandlers'
import {
  contextLinkMatchLabel,
  contextLinkUsageQueryKey,
  type ContextLinkMatch,
} from '@/hooks/useContextLinkUsage'
import {
  fetchAdvisoryContext,
  fetchIssueContext,
  fetchPullRequestContext,
  fetchSecurityAlertContext,
  getGitHubDiscussion,
} from '@/services/github'
import { invoke } from '@/lib/transport'
import { getOrbitTask } from '@/services/orbit'
import { getPlaneWorkItem } from '@/services/plane'
import { useCreateWorktree } from '@/services/projects'
import { useUIStore, type InvestigationOverride } from '@/store/ui-store'
import type { LinearIssueDetail } from '@/types/linear'
import type { Worktree } from '@/types/projects'
import type { SentryIssueContext } from '@/types/sentry'
import { itemLabel, type GitHubViewEntry } from './github-view-items'

/**
 * start: a worktree with the item as context. investigate: also run the
 * investigate prompt. stack: a new worktree on top of a PR branch.
 */
export type StartAction = 'start' | 'investigate' | 'stack'

type CreateArgs = Parameters<
  ReturnType<typeof useCreateWorktree>['mutateAsync']
>[0]

async function createArgs(
  { project, item }: GitHubViewEntry,
  action: StartAction
): Promise<Partial<CreateArgs>> {
  const { id, path } = project
  switch (item.kind) {
    case 'issue':
      return { issueContext: await fetchIssueContext(path, id, item.data) }
    case 'pr': {
      const { remote, headRefName } = item.data
      if (action === 'stack')
        return {
          baseBranch:
            remote && remote !== 'origin'
              ? `${remote}/${headRefName}`
              : headRefName,
        }
      return { prContext: await fetchPullRequestContext(path, id, item.data) }
    }
    case 'discussion': {
      const { number, title, content } = await getGitHubDiscussion(
        path,
        id,
        item.data.number
      )
      return { discussionContext: { number, title, content } }
    }
    case 'security':
      return {
        securityContext: await fetchSecurityAlertContext(
          path,
          id,
          item.data.number
        ),
      }
    case 'advisory':
      return {
        advisoryContext: await fetchAdvisoryContext(path, id, item.data.ghsaId),
      }
    case 'linear': {
      const detail = await invoke<LinearIssueDetail>('get_linear_issue', {
        projectId: id,
        issueId: item.data.id,
      })
      return {
        linearContext: {
          id: detail.id,
          identifier: detail.identifier,
          title: detail.title,
          description: detail.description,
          comments: detail.comments ?? [],
        },
      }
    }
    case 'sentry':
      return {
        sentryContext: await invoke<SentryIssueContext>('get_sentry_issue', {
          projectId: id,
          issueId: item.data.id,
        }),
      }
    case 'plane':
      return { planeContext: await getPlaneWorkItem(id, item.data.identifier) }
    case 'orbit':
      return { orbitContext: await getOrbitTask(id, item.data.id) }
  }
}

function markForInvestigation(
  kind: GitHubViewEntry['item']['kind'],
  worktreeId: string,
  override: InvestigationOverride | undefined
) {
  const ui = useUIStore.getState()
  switch (kind) {
    case 'issue':
      return ui.markWorktreeForAutoInvestigate(worktreeId, override)
    case 'pr':
      return ui.markWorktreeForAutoInvestigatePR(worktreeId, override)
    case 'security':
      return ui.markWorktreeForAutoInvestigateSecurityAlert(worktreeId)
    case 'advisory':
      return ui.markWorktreeForAutoInvestigateAdvisory(worktreeId)
    case 'linear':
      return ui.markWorktreeForAutoInvestigateLinearIssue(worktreeId)
    case 'sentry':
      return ui.markWorktreeForAutoInvestigateSentryIssue(worktreeId)
    case 'orbit':
      return ui.markWorktreeForAutoInvestigateOrbitTask(worktreeId)
    case 'discussion':
    case 'plane':
      return
  }
}

/** Starts sessions for items, each in the project the item belongs to. */
export function useStartGitHubItems(
  investigation: InvestigationOverride | undefined
) {
  const { mutateAsync: createWorktree } = useCreateWorktree()
  const queryClient = useQueryClient()
  const inFlight = useRef(new Set<string>())
  const [startingKeys, setStartingKeys] = useState<ReadonlySet<string>>(
    new Set()
  )
  const [isBulkStarting, setIsBulkStarting] = useState(false)

  const setStarting = useCallback((key: string, starting: boolean) => {
    if (starting) inFlight.current.add(key)
    else inFlight.current.delete(key)
    setStartingKeys(new Set(inFlight.current))
  }, [])

  const create = useCallback(
    async (
      entry: GitHubViewEntry,
      action: StartAction,
      background: boolean,
      args: Partial<CreateArgs>
    ): Promise<Worktree> => {
      const worktree = await createWorktree({
        ...args,
        projectId: entry.project.id,
        background,
      })
      if (action === 'investigate')
        markForInvestigation(entry.item.kind, worktree.id, investigation)
      return worktree
    },
    [createWorktree, investigation]
  )

  const refreshUsage = useCallback(
    () =>
      void queryClient.invalidateQueries({
        queryKey: contextLinkUsageQueryKey,
      }),
    [queryClient]
  )

  const start = useCallback(
    async (
      entry: GitHubViewEntry,
      action: StartAction,
      background: boolean
    ) => {
      const { key, project, item } = entry
      if (inFlight.current.has(key)) return
      const label = itemLabel(item, entry.provider)
      const open = (
        match: Pick<
          ContextLinkMatch,
          'worktreeId' | 'worktreePath' | 'sessionId' | 'projectId'
        >
      ) => {
        useUIStore.getState().setGitHubViewOpen(false)
        openProjectMatch(match.projectId ?? project.id, match)
      }

      const match = action === 'stack' ? undefined : entry.matches[0]
      if (match) {
        if (background)
          toast.info(
            `${project.name} ${label} is already in ${contextLinkMatchLabel(match)}`,
            { action: { label: 'Open', onClick: () => open(match) } }
          )
        else open(match)
        return
      }

      setStarting(key, true)
      const toastId = toast.loading(`Starting ${label} in ${project.name}…`)
      const tracker = await trackWorktreeCreations()
      try {
        let args: Partial<CreateArgs>
        try {
          args = await createArgs(entry, action)
        } catch (error) {
          toast.error(`Failed to load ${label}: ${error}`, { id: toastId })
          return
        }
        try {
          const worktree = await create(entry, action, background, args)
          if (!background) {
            toast.dismiss(toastId)
            useUIStore.getState().setGitHubViewOpen(false)
            return
          }
          await tracker.waitFor(worktree.id)
          toast.success(`Session started in ${project.name} for ${label}`, {
            id: toastId,
            action: {
              label: 'Open',
              onClick: () =>
                open({ worktreeId: worktree.id, worktreePath: worktree.path }),
            },
          })
        } catch {
          // useCreateWorktree and the worktree:error listener show the reason.
          toast.dismiss(toastId)
        }
      } finally {
        tracker.stop()
        setStarting(key, false)
        refreshUsage()
      }
    },
    [create, refreshUsage, setStarting]
  )

  /** Investigates the entries in the background, a few at the same time. */
  const investigateAll = useCallback(
    async (entries: GitHubViewEntry[]) => {
      const pending = entries.filter(
        entry => entry.matches.length === 0 && !inFlight.current.has(entry.key)
      )
      const skipped = entries.length - pending.length
      if (skipped > 0)
        toast.info(
          `Skipped ${skipped} ${skipped === 1 ? 'item that already has' : 'items that already have'} a worktree`
        )
      if (pending.length === 0) return

      setIsBulkStarting(true)
      try {
        await runBulkInvestigation(pending, 'item', 'items', async entry => {
          setStarting(entry.key, true)
          try {
            const args = await createArgs(entry, 'investigate')
            return await create(entry, 'investigate', true, args)
          } finally {
            setStarting(entry.key, false)
          }
        })
      } finally {
        setIsBulkStarting(false)
        refreshUsage()
      }
    },
    [create, refreshUsage, setStarting]
  )

  return { start, investigateAll, startingKeys, isBulkStarting }
}
