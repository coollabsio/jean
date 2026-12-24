import { useCallback, useState } from 'react'
import { toast } from 'sonner'
import { invoke } from '@/lib/transport'
import type {
  AttachedSavedContext,
  LoadedIssueContext,
  LoadedPullRequestContext,
  LoadedSecurityAlertContext,
  LoadedAdvisoryContext,
  LoadedDiscussionContext,
} from '@/types/github'
import type { LoadedLinearIssueContext } from '@/types/linear'
import type { LoadedPlaneWorkItemContext } from '@/types/plane'
import type {
  LoadedOrbitTaskContext,
  OrbitTaskContextContent,
} from '@/types/orbit'
import type { SentryIssueContext } from '@/types/sentry'
import {
  getSavedContextContent,
  getDiscussionContextContent,
} from '@/services/github'
import {
  useGitHubItemPanelStore,
  type GitHubItemRef,
} from '@/store/github-item-panel-store'
import type { ViewingContext } from '@/components/chat/toolbar/types'

interface LinearIssueContextContent {
  identifier: string
  title: string
  content: string
}

interface UseContextViewerArgs {
  activeSessionId: string | null | undefined
  activeWorktreePath: string | undefined
  worktreeId: string | null | undefined
  projectId: string | undefined
}

export function useContextViewer({
  activeSessionId,
  activeWorktreePath,
  worktreeId,
  projectId,
}: UseContextViewerArgs) {
  const [viewingContext, setViewingContext] = useState<ViewingContext | null>(
    null
  )

  // GitHub items open in the right panel's GitHub tab, like the Open In menu
  const openPanelItem = useCallback(
    (item: Pick<GitHubItemRef, 'type' | 'number' | 'ghsaId' | 'repo'>) => {
      if (!worktreeId || !activeWorktreePath) return
      useGitHubItemPanelStore.getState().openItem(worktreeId, {
        projectPath: activeWorktreePath,
        projectId,
        ...item,
      })
    },
    [worktreeId, activeWorktreePath, projectId]
  )

  const handleViewIssue = useCallback(
    (ctx: LoadedIssueContext) =>
      openPanelItem({
        type: 'issue',
        number: ctx.number,
        repo: `${ctx.repoOwner}/${ctx.repoName}`,
      }),
    [openPanelItem]
  )

  const handleViewPR = useCallback(
    (ctx: LoadedPullRequestContext) =>
      openPanelItem({
        type: 'pr',
        number: ctx.number,
        repo: `${ctx.repoOwner}/${ctx.repoName}`,
      }),
    [openPanelItem]
  )

  const handleViewDiscussion = useCallback(
    async (ctx: LoadedDiscussionContext) => {
      if (!activeSessionId || !activeWorktreePath) return
      try {
        const content = await getDiscussionContextContent(
          activeSessionId,
          ctx.number,
          activeWorktreePath
        )
        setViewingContext({
          type: 'discussion',
          number: ctx.number,
          title: ctx.title,
          content,
        })
      } catch (error) {
        toast.error(`Failed to load context: ${error}`)
      }
    },
    [activeSessionId, activeWorktreePath]
  )

  const handleViewSavedContext = useCallback(
    async (ctx: AttachedSavedContext) => {
      if (!activeSessionId) return
      try {
        const content = await getSavedContextContent(activeSessionId, ctx.slug)
        setViewingContext({
          type: 'saved',
          slug: ctx.slug,
          title: ctx.name || ctx.slug,
          content,
        })
      } catch (error) {
        toast.error(`Failed to load context: ${error}`)
      }
    },
    [activeSessionId]
  )

  const handleViewSecurityAlert = useCallback(
    (ctx: LoadedSecurityAlertContext) =>
      openPanelItem({ type: 'security', number: ctx.number }),
    [openPanelItem]
  )

  const handleViewAdvisory = useCallback(
    (ctx: LoadedAdvisoryContext) =>
      openPanelItem({ type: 'advisory', number: 0, ghsaId: ctx.ghsaId }),
    [openPanelItem]
  )

  const handleViewLinear = useCallback(
    async (ctx: LoadedLinearIssueContext) => {
      if (!activeSessionId || !projectId) return
      try {
        const contents = await invoke<LinearIssueContextContent[]>(
          'get_linear_issue_context_contents',
          {
            sessionId: activeSessionId,
            worktreeId: worktreeId ?? undefined,
            projectId,
          }
        )
        const match = contents.find(c => c.identifier === ctx.identifier)
        setViewingContext({
          type: 'linear',
          identifier: ctx.identifier,
          title: `${ctx.identifier}: ${ctx.title}`,
          content: match?.content ?? '',
        })
      } catch (error) {
        toast.error(`Failed to load context: ${error}`)
      }
    },
    [activeSessionId, worktreeId, projectId]
  )

  const handleViewPlane = useCallback(
    async (ctx: LoadedPlaneWorkItemContext) => {
      if (!activeSessionId || !projectId) return
      try {
        const contents = await invoke<LinearIssueContextContent[]>(
          'get_plane_work_item_context_contents',
          {
            sessionId: activeSessionId,
            worktreeId: worktreeId ?? undefined,
            projectId,
          }
        )
        const match = contents.find(c => c.identifier === ctx.identifier)
        setViewingContext({
          type: 'plane',
          identifier: ctx.identifier,
          title: `${ctx.identifier}: ${ctx.title}`,
          content: match?.content ?? '',
        })
      } catch (error) {
        toast.error(`Failed to load context: ${error}`)
      }
    },
    [activeSessionId, worktreeId, projectId]
  )

  const handleViewOrbit = useCallback(
    async (ctx: LoadedOrbitTaskContext) => {
      if (!activeSessionId || !projectId) return
      try {
        const contents = await invoke<OrbitTaskContextContent[]>(
          'get_orbit_task_context_contents',
          {
            sessionId: activeSessionId,
            worktreeId: worktreeId ?? undefined,
            projectId,
          }
        )
        const match = contents.find(
          c =>
            c.taskId === ctx.taskId &&
            c.workspaceId === ctx.workspaceId &&
            c.instanceUrl === ctx.instanceUrl
        )
        setViewingContext({
          type: 'orbit',
          identifier: ctx.identifier,
          title: `${ctx.identifier}: ${ctx.title}`,
          content: match?.content ?? '',
        })
      } catch (error) {
        toast.error(`Failed to load context: ${error}`)
      }
    },
    [activeSessionId, worktreeId, projectId]
  )

  const handleViewSentry = useCallback((ctx: SentryIssueContext) => {
    setViewingContext({
      type: 'sentry',
      title: `${ctx.shortId}: ${ctx.title}`,
      content: ctx.content,
    })
  }, [])

  return {
    viewingContext,
    setViewingContext,
    handleViewIssue,
    handleViewPR,
    handleViewDiscussion,
    handleViewSavedContext,
    handleViewSecurityAlert,
    handleViewAdvisory,
    handleViewLinear,
    handleViewPlane,
    handleViewOrbit,
    handleViewSentry,
  }
}
