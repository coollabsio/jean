import { useCallback, useRef, useState } from 'react'
import { invoke } from '@/lib/transport'
import { toast } from 'sonner'
import { useUIStore, type InvestigationOverride } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import { useChatStore } from '@/store/chat-store'
import {
  fetchIssueContext,
  fetchPullRequestContext,
  getGitHubDiscussion,
  githubQueryKeys,
} from '@/services/github'
import { projectsQueryKeys, selectProjectWorktree } from '@/services/projects'
import type {
  GitHubIssue,
  GitHubPullRequest,
  DependabotAlert,
  RepositoryAdvisory,
  GitHubDiscussion,
  SecurityAlertContext,
  AdvisoryContext,
} from '@/types/github'
import type { LinearIssue, LinearIssueDetail } from '@/types/linear'
import type { PlaneWorkItem } from '@/types/plane'
import { getPlaneWorkItem } from '@/services/plane'
import { orbitTaskLinkKey, type OrbitTask } from '@/types/orbit'
import { getOrbitTask, orbitQueryKeys } from '@/services/orbit'
import type { SentryIssue, SentryIssueContext } from '@/types/sentry'
import type { useNewWorktreeData } from './useNewWorktreeData'
import type { TabId } from '../new-worktree-tabs'
import type { SecuritySelection } from '../SecurityAlertsTab'
import { runBulkInvestigation } from '../bulkInvestigateUtils'
import {
  contextLinkMatchLabel,
  openContextLinkMatch,
  type ContextLinkRef,
} from '@/hooks/useContextLinkUsage'
import type { GetContextLinkMatches } from '../ContextLinkBadge'
import { reusesPrimaryGitHubSource } from '@/lib/remote-worktree-sources'

type Data = ReturnType<typeof useNewWorktreeData>

function isSelectedProject(projectId: string): boolean {
  return useProjectsStore.getState().selectedProjectId === projectId
}

/**
 * Open a worktree of a project that was not selected when the modal opened
 * (a "Run on" target on another server), after `selectProjectWorktree`
 * switched to it. That project's canvas mounts and opens the worktree.
 */
function openInOtherProject(
  worktreeId: string,
  worktreePath: string,
  sessionId?: string
): void {
  const chat = useChatStore.getState()
  chat.registerWorktreePath(worktreeId, worktreePath)
  if (sessionId) chat.setActiveSession(worktreeId, sessionId)
  if (chat.activeWorktreePath) {
    chat.setActiveWorktree(worktreeId, worktreePath)
    return
  }
  useUIStore.getState().markWorktreeForAutoOpenSession(worktreeId, sessionId)
}

interface Setters {
  setActiveTab: (tab: TabId) => void
  setSearchQuery: (q: string) => void
  setSelectedItemIndex: (i: number) => void
  setIncludeClosed: (v: boolean) => void
}

/** Duplicate-guard id of an Orbit task (unique across instances and workspaces) */
function orbitTaskRefId(task: OrbitTask): string {
  return orbitTaskLinkKey({
    instanceUrl: task.instanceUrl,
    workspaceId: task.workspaceId,
    taskId: task.id,
  })
}

export function useNewWorktreeHandlers(
  data: Data,
  setters: Setters,
  investigationOverride?: InvestigationOverride,
  getMatches?: GetContextLinkMatches
) {
  const {
    queryClient,
    selectedProjectId,
    selectedProject,
    hasBaseSession,
    baseSession,
    createWorktree,
    createBaseSession,
    createWorktreeFromBranch,
    hasMultipleGitHubRemotes: hasMultipleGitHubRemotesRaw,
    primaryGitHubRemote: primaryGitHubRemoteRaw,
  } = data
  const hasMultipleGitHubRemotes = hasMultipleGitHubRemotesRaw ?? false
  const primaryGitHubRemoteName = primaryGitHubRemoteRaw ?? null

  const {
    setActiveTab,
    setSearchQuery,
    setSelectedItemIndex,
    setIncludeClosed,
  } = setters

  // In-flight state
  const [creatingFromNumber, setCreatingFromNumber] = useState<number | null>(
    null
  )
  const [creatingFromRepo, setCreatingFromRepo] = useState<string | null>(null)
  const [creatingFromLinearId, setCreatingFromLinearId] = useState<
    string | null
  >(null)
  const [creatingFromPlaneId, setCreatingFromPlaneId] = useState<string | null>(
    null
  )
  const [creatingFromOrbitId, setCreatingFromOrbitId] = useState<string | null>(
    null
  )
  const [creatingFromSentryId, setCreatingFromSentryId] = useState<
    string | null
  >(null)
  const [creatingFromBranch, setCreatingFromBranch] = useState<string | null>(
    null
  )
  // Branches whose create command has not returned yet (background clicks and
  // repeated Cmd+Enter keep the modal open).
  const branchCreationsInFlight = useRef(new Set<string>())
  const [creatingFromGhsaId, setCreatingFromGhsaId] = useState<string | null>(
    null
  )
  const [stackingFromPR, setStackingFromPR] = useState<number | null>(null)
  const [stackingFromRepo, setStackingFromRepo] = useState<string | null>(null)
  const [isBulkInvestigating, setIsBulkInvestigating] = useState(false)

  const handleOpenChange = useCallback(
    (open: boolean) => {
      setCreatingFromNumber(null)
      setCreatingFromRepo(null)
      setCreatingFromLinearId(null)
      setCreatingFromPlaneId(null)
      setCreatingFromOrbitId(null)
      setCreatingFromSentryId(null)
      setCreatingFromBranch(null)
      setCreatingFromGhsaId(null)
      setStackingFromPR(null)
      setStackingFromRepo(null)
      setIsBulkInvestigating(false)
      setSearchQuery('')
      setSelectedItemIndex(0)

      if (open) {
        const { newWorktreeModalDefaultTab, setNewWorktreeModalDefaultTab } =
          useUIStore.getState()
        setActiveTab(
          newWorktreeModalDefaultTab ?? (selectedProjectId ? 'issues' : 'quick')
        )
        setNewWorktreeModalDefaultTab(null)
        setIncludeClosed(false)

        // Invalidate caches
        const projectPath = selectedProject?.path
        if (projectPath) {
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.issues(projectPath, 'open'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.issues(projectPath, 'all'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.prs(projectPath, 'open'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.prs(projectPath, 'all'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.securityAlerts(projectPath, 'open'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.securityAlerts(projectPath, 'all'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.advisories(projectPath, 'published'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.advisories(projectPath, 'all'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.discussions(projectPath, 'open'),
          })
          queryClient.invalidateQueries({
            queryKey: githubQueryKeys.discussions(projectPath, 'all'),
          })
        }
        if (selectedProjectId) {
          queryClient.invalidateQueries({
            queryKey: [
              ...projectsQueryKeys.detail(selectedProjectId),
              'branches',
            ],
          })
          queryClient.invalidateQueries({
            queryKey: [
              ...projectsQueryKeys.detail(selectedProjectId),
              'remote-branches',
            ],
          })
          // Invalidate Linear issues cache
          queryClient.invalidateQueries({
            queryKey: ['linear', 'issues', selectedProjectId],
          })
          queryClient.invalidateQueries({
            queryKey: ['sentry', 'issues', selectedProjectId],
          })
          queryClient.invalidateQueries({
            queryKey: ['plane', 'work-items', selectedProjectId],
          })
          queryClient.invalidateQueries({
            queryKey: orbitQueryKeys.tasks(selectedProjectId),
          })
        }
      }
      useUIStore.getState().setNewWorktreeModalOpen(open)
    },
    [
      selectedProject,
      queryClient,
      selectedProjectId,
      setActiveTab,
      setSearchQuery,
      setSelectedItemIndex,
      setIncludeClosed,
    ]
  )

  /**
   * Central duplicate guard: when an item already has a worktree/session,
   * open that instead of creating another one. Returns true if handled.
   */
  const openExistingMatch = useCallback(
    (ref: ContextLinkRef, label: string): boolean => {
      const match = getMatches?.(ref)[0]
      if (!match) return false
      handleOpenChange(false)
      if (selectedProjectId && !isSelectedProject(selectedProjectId)) {
        selectProjectWorktree(selectedProjectId, match.worktreeId)
        openInOtherProject(
          match.worktreeId,
          match.worktreePath,
          match.sessionId
        )
      } else {
        openContextLinkMatch(match)
      }
      toast.info(
        `${label} already has a worktree — opened ${contextLinkMatchLabel(match)}`
      )
      return true
    },
    [getMatches, handleOpenChange, selectedProjectId]
  )

  const reusesExistingWorktree = useCallback(
    (item: { remote?: string | null }) =>
      reusesPrimaryGitHubSource(
        item,
        hasMultipleGitHubRemotes,
        primaryGitHubRemoteName
      ),
    [hasMultipleGitHubRemotes, primaryGitHubRemoteName]
  )

  /** Drop items that already have a worktree/session; toast how many were skipped. */
  const skipLinkedItems = useCallback(
    <T>(
      items: T[],
      toRef: (item: T) => ContextLinkRef,
      shouldCheck: (item: T) => boolean = () => true
    ): T[] => {
      if (!getMatches) return items
      const remaining = items.filter(item => {
        if (!shouldCheck(item)) return true
        return getMatches(toRef(item)).length === 0
      })
      const skipped = items.length - remaining.length
      if (skipped > 0) {
        toast.info(
          `Skipped ${skipped} ${skipped === 1 ? 'item' : 'items'} that already ${skipped === 1 ? 'has' : 'have'} a worktree`
        )
      }
      return remaining
    },
    [getMatches]
  )

  const handleCreateWorktree = useCallback(
    (customName?: string, baseBranch?: string) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      createWorktree.mutate({
        projectId: selectedProjectId,
        customName,
        baseBranch,
      })
      handleOpenChange(false)
    },
    [selectedProjectId, createWorktree, handleOpenChange]
  )

  const handleBaseSession = useCallback(() => {
    if (!selectedProjectId) {
      toast.error('No project selected')
      return
    }

    if (hasBaseSession && baseSession) {
      // "Run on" can target another server's copy of the selected project.
      const sameProject = isSelectedProject(selectedProjectId)
      selectProjectWorktree(selectedProjectId, baseSession.id)
      useChatStore
        .getState()
        .registerWorktreePath(baseSession.id, baseSession.path)

      // Close NewWorktreeModal first
      handleOpenChange(false)

      if (sameProject) {
        // Open the base session in this canvas's SessionChatModal
        window.dispatchEvent(
          new CustomEvent('open-worktree-modal', {
            detail: {
              worktreeId: baseSession.id,
              worktreePath: baseSession.path,
            },
          })
        )
      } else {
        openInOtherProject(baseSession.id, baseSession.path)
      }
      toast.success(`Switched to base session: ${baseSession.name}`)
      return
    } else {
      createBaseSession.mutate(selectedProjectId)
    }
    handleOpenChange(false)
  }, [
    selectedProjectId,
    hasBaseSession,
    baseSession,
    createBaseSession,
    handleOpenChange,
  ])

  const handleSelectBranch = useCallback(
    (branchName: string, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      // A double click lands its second click on the closing modal, after
      // handleOpenChange(false) has already reset creatingFromBranch.
      if (!useUIStore.getState().newWorktreeModalOpen) return
      const inFlight = branchCreationsInFlight.current
      if (inFlight.has(branchName)) return
      inFlight.add(branchName)
      setCreatingFromBranch(branchName)
      if (background)
        useUIStore.getState().incrementPendingBackgroundCreations()
      createWorktreeFromBranch
        .mutateAsync({ projectId: selectedProjectId, branchName, background })
        .then(
          () => {
            if (background) setCreatingFromBranch(null)
          },
          // The mutation's onError already shows the toast
          () => setCreatingFromBranch(null)
        )
        .finally(() => inFlight.delete(branchName))
      if (!background) handleOpenChange(false)
    },
    [selectedProjectId, createWorktreeFromBranch, handleOpenChange]
  )

  const handleSelectIssue = useCallback(
    async (issue: GitHubIssue, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        reusesExistingWorktree(issue) &&
        openExistingMatch(
          { type: 'issue', id: issue.number },
          `Issue #${issue.number}`
        )
      )
        return

      setCreatingFromNumber(issue.number)
      setCreatingFromRepo(issue.repo ?? null)

      try {
        const issueContext = await fetchIssueContext(
          projectPath,
          selectedProjectId,
          issue
        )

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        createWorktree.mutate({
          projectId: selectedProjectId,
          issueContext,
          background,
        })

        if (background) {
          setCreatingFromNumber(null)
          setCreatingFromRepo(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch issue details: ${error}`)
        setCreatingFromNumber(null)
        setCreatingFromRepo(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
      reusesExistingWorktree,
    ]
  )

  const handleSelectIssueAndInvestigate = useCallback(
    async (issue: GitHubIssue, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        reusesExistingWorktree(issue) &&
        openExistingMatch(
          { type: 'issue', id: issue.number },
          `Issue #${issue.number}`
        )
      )
        return

      setCreatingFromNumber(issue.number)
      setCreatingFromRepo(issue.repo ?? null)

      try {
        const issueContext = await fetchIssueContext(
          projectPath,
          selectedProjectId,
          issue
        )

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()

        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          issueContext,
          background,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigate(worktree.id, investigationOverride)

        if (background) {
          setCreatingFromNumber(null)
          setCreatingFromRepo(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch issue details: ${error}`)
        setCreatingFromNumber(null)
        setCreatingFromRepo(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
      reusesExistingWorktree,
      investigationOverride,
    ]
  )

  /** Start background investigation for multiple issues at once (new-session multi-select). */
  const handleBulkInvestigateIssues = useCallback(
    async (selectedIssues: GitHubIssue[]) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }
      const issues = skipLinkedItems(
        selectedIssues,
        issue => ({
          type: 'issue',
          id: issue.number,
        }),
        issue => reusesExistingWorktree(issue)
      )
      if (issues.length < 1) return

      setIsBulkInvestigating(true)
      await runBulkInvestigation(issues, 'issue', 'issues', async issue => {
        const issueContext = await fetchIssueContext(
          projectPath,
          selectedProjectId,
          issue
        )

        useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          issueContext,
          background: true,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigate(worktree.id, investigationOverride)
        return worktree
      })
      setIsBulkInvestigating(false)
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      investigationOverride,
      skipLinkedItems,
      reusesExistingWorktree,
    ]
  )

  const handleBulkInvestigatePRs = useCallback(
    async (selectedPrs: GitHubPullRequest[]) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }
      const prs = skipLinkedItems(
        selectedPrs,
        pr => ({
          type: 'pr',
          id: pr.number,
        }),
        pr => reusesExistingWorktree(pr)
      )
      if (prs.length < 1) return

      setIsBulkInvestigating(true)
      await runBulkInvestigation(prs, 'PR', 'PRs', async pr => {
        const prContext = await fetchPullRequestContext(
          projectPath,
          selectedProjectId,
          pr
        )

        useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          prContext,
          background: true,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigatePR(worktree.id, investigationOverride)
        return worktree
      })
      setIsBulkInvestigating(false)
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      investigationOverride,
      skipLinkedItems,
      reusesExistingWorktree,
    ]
  )

  const handleBulkInvestigateSecurity = useCallback(
    async (selectedItems: SecuritySelection[]) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }
      const items = skipLinkedItems(selectedItems, item =>
        item.kind === 'alert'
          ? { type: 'security', id: item.alert.number }
          : { type: 'advisory', id: item.advisory.ghsaId }
      )
      if (items.length < 1) return

      setIsBulkInvestigating(true)
      await runBulkInvestigation(items, 'item', 'items', async item => {
        if (item.kind === 'alert') {
          const alertDetail = await invoke<DependabotAlert>(
            'get_dependabot_alert',
            {
              projectPath,
              projectId: selectedProjectId,
              alertNumber: item.alert.number,
            }
          )
          const securityContext: SecurityAlertContext = {
            number: alertDetail.number,
            packageName: alertDetail.packageName,
            packageEcosystem: alertDetail.packageEcosystem,
            severity: alertDetail.severity,
            summary: alertDetail.summary,
            description: alertDetail.description,
            ghsaId: alertDetail.ghsaId,
            cveId: alertDetail.cveId,
            manifestPath: alertDetail.manifestPath,
            htmlUrl: alertDetail.htmlUrl,
          }
          useUIStore.getState().incrementPendingBackgroundCreations()
          const worktree = await createWorktree.mutateAsync({
            projectId: selectedProjectId,
            securityContext,
            background: true,
          })
          useUIStore
            .getState()
            .markWorktreeForAutoInvestigateSecurityAlert(worktree.id)
          return worktree
        }

        const advisoryDetail = await invoke<RepositoryAdvisory>(
          'get_repository_advisory',
          {
            projectPath,
            projectId: selectedProjectId,
            ghsaId: item.advisory.ghsaId,
          }
        )
        const advisoryContext: AdvisoryContext = {
          ghsaId: advisoryDetail.ghsaId,
          severity: advisoryDetail.severity,
          summary: advisoryDetail.summary,
          description: advisoryDetail.description,
          cveId: advisoryDetail.cveId,
          vulnerabilities: advisoryDetail.vulnerabilities.map(v => ({
            packageName: v.packageName,
            packageEcosystem: v.packageEcosystem,
            vulnerableVersionRange: v.vulnerableVersionRange,
            patchedVersions: v.patchedVersions,
          })),
          htmlUrl: advisoryDetail.htmlUrl,
        }
        useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          advisoryContext,
          background: true,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigateAdvisory(worktree.id)
        return worktree
      })
      setIsBulkInvestigating(false)
    },
    [selectedProjectId, selectedProject, createWorktree, skipLinkedItems]
  )

  const handleBulkInvestigateLinearIssues = useCallback(
    async (selectedIssues: LinearIssue[]) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      const issues = skipLinkedItems(selectedIssues, issue => ({
        type: 'linear',
        id: issue.identifier,
      }))
      if (issues.length < 1) return

      setIsBulkInvestigating(true)
      await runBulkInvestigation(issues, 'issue', 'issues', async issue => {
        const detail = await invoke<LinearIssueDetail>('get_linear_issue', {
          projectId: selectedProjectId,
          issueId: issue.id,
        })
        const linearContext = {
          id: detail.id,
          identifier: detail.identifier,
          title: detail.title,
          description: detail.description,
          comments: detail.comments ?? [],
        }
        useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          linearContext,
          background: true,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigateLinearIssue(worktree.id)
        return worktree
      })
      setIsBulkInvestigating(false)
    },
    [selectedProjectId, createWorktree, skipLinkedItems]
  )

  const handleBulkInvestigateSentryIssues = useCallback(
    async (issues: SentryIssue[]) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      if (issues.length < 1) return

      setIsBulkInvestigating(true)
      await runBulkInvestigation(issues, 'issue', 'issues', async issue => {
        const sentryContext = await invoke<SentryIssueContext>(
          'get_sentry_issue',
          { projectId: selectedProjectId, issueId: issue.id }
        )
        useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          sentryContext,
          background: true,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigateSentryIssue(worktree.id)
        return worktree
      })
      setIsBulkInvestigating(false)
    },
    [selectedProjectId, createWorktree]
  )

  const handleSelectPR = useCallback(
    async (pr: GitHubPullRequest, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        reusesExistingWorktree(pr) &&
        openExistingMatch({ type: 'pr', id: pr.number }, `PR #${pr.number}`)
      )
        return

      setCreatingFromNumber(pr.number)
      setCreatingFromRepo(pr.repo ?? null)

      try {
        const prContext = await fetchPullRequestContext(
          projectPath,
          selectedProjectId,
          pr
        )

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        createWorktree.mutate({
          projectId: selectedProjectId,
          prContext,
          background,
        })

        if (background) {
          setCreatingFromNumber(null)
          setCreatingFromRepo(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch PR details: ${error}`)
        setCreatingFromNumber(null)
        setCreatingFromRepo(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
      reusesExistingWorktree,
    ]
  )

  const handleSelectPRAndInvestigate = useCallback(
    async (pr: GitHubPullRequest, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        reusesExistingWorktree(pr) &&
        openExistingMatch({ type: 'pr', id: pr.number }, `PR #${pr.number}`)
      )
        return

      setCreatingFromNumber(pr.number)
      setCreatingFromRepo(pr.repo ?? null)

      try {
        const prContext = await fetchPullRequestContext(
          projectPath,
          selectedProjectId,
          pr
        )

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()

        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          prContext,
          background,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigatePR(worktree.id, investigationOverride)

        if (background) {
          setCreatingFromNumber(null)
          setCreatingFromRepo(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch PR details: ${error}`)
        setCreatingFromNumber(null)
        setCreatingFromRepo(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
      reusesExistingWorktree,
      investigationOverride,
    ]
  )

  const handleSelectSecurityAlert = useCallback(
    async (alert: DependabotAlert, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'security', id: alert.number },
          `Alert #${alert.number}`
        )
      )
        return

      setCreatingFromNumber(alert.number)

      try {
        const alertDetail = await invoke<DependabotAlert>(
          'get_dependabot_alert',
          {
            projectPath,
            projectId: selectedProjectId,
            alertNumber: alert.number,
          }
        )

        const securityContext: SecurityAlertContext = {
          number: alertDetail.number,
          packageName: alertDetail.packageName,
          packageEcosystem: alertDetail.packageEcosystem,
          severity: alertDetail.severity,
          summary: alertDetail.summary,
          description: alertDetail.description,
          ghsaId: alertDetail.ghsaId,
          cveId: alertDetail.cveId,
          manifestPath: alertDetail.manifestPath,
          htmlUrl: alertDetail.htmlUrl,
        }

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        createWorktree.mutate({
          projectId: selectedProjectId,
          securityContext,
          background,
        })

        if (background) {
          setCreatingFromNumber(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch security alert details: ${error}`)
        setCreatingFromNumber(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
    ]
  )

  const handleSelectSecurityAlertAndInvestigate = useCallback(
    async (alert: DependabotAlert, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'security', id: alert.number },
          `Alert #${alert.number}`
        )
      )
        return

      setCreatingFromNumber(alert.number)

      try {
        const alertDetail = await invoke<DependabotAlert>(
          'get_dependabot_alert',
          {
            projectPath,
            projectId: selectedProjectId,
            alertNumber: alert.number,
          }
        )

        const securityContext: SecurityAlertContext = {
          number: alertDetail.number,
          packageName: alertDetail.packageName,
          packageEcosystem: alertDetail.packageEcosystem,
          severity: alertDetail.severity,
          summary: alertDetail.summary,
          description: alertDetail.description,
          ghsaId: alertDetail.ghsaId,
          cveId: alertDetail.cveId,
          manifestPath: alertDetail.manifestPath,
          htmlUrl: alertDetail.htmlUrl,
        }

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()

        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          securityContext,
          background,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigateSecurityAlert(worktree.id)

        if (background) {
          setCreatingFromNumber(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch security alert details: ${error}`)
        setCreatingFromNumber(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
    ]
  )

  const handleSelectAdvisory = useCallback(
    async (advisory: RepositoryAdvisory, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'advisory', id: advisory.ghsaId },
          advisory.ghsaId
        )
      )
        return

      setCreatingFromGhsaId(advisory.ghsaId)

      try {
        const advisoryDetail = await invoke<RepositoryAdvisory>(
          'get_repository_advisory',
          {
            projectPath,
            projectId: selectedProjectId,
            ghsaId: advisory.ghsaId,
          }
        )

        const advisoryContext: AdvisoryContext = {
          ghsaId: advisoryDetail.ghsaId,
          severity: advisoryDetail.severity,
          summary: advisoryDetail.summary,
          description: advisoryDetail.description,
          cveId: advisoryDetail.cveId,
          vulnerabilities: advisoryDetail.vulnerabilities.map(v => ({
            packageName: v.packageName,
            packageEcosystem: v.packageEcosystem,
            vulnerableVersionRange: v.vulnerableVersionRange,
            patchedVersions: v.patchedVersions,
          })),
          htmlUrl: advisoryDetail.htmlUrl,
        }

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        createWorktree.mutate({
          projectId: selectedProjectId,
          advisoryContext,
          background,
        })

        if (background) {
          setCreatingFromGhsaId(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch advisory details: ${error}`)
        setCreatingFromGhsaId(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
    ]
  )

  const handleSelectAdvisoryAndInvestigate = useCallback(
    async (advisory: RepositoryAdvisory, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'advisory', id: advisory.ghsaId },
          advisory.ghsaId
        )
      )
        return

      setCreatingFromGhsaId(advisory.ghsaId)

      try {
        const advisoryDetail = await invoke<RepositoryAdvisory>(
          'get_repository_advisory',
          {
            projectPath,
            projectId: selectedProjectId,
            ghsaId: advisory.ghsaId,
          }
        )

        const advisoryContext: AdvisoryContext = {
          ghsaId: advisoryDetail.ghsaId,
          severity: advisoryDetail.severity,
          summary: advisoryDetail.summary,
          description: advisoryDetail.description,
          cveId: advisoryDetail.cveId,
          vulnerabilities: advisoryDetail.vulnerabilities.map(v => ({
            packageName: v.packageName,
            packageEcosystem: v.packageEcosystem,
            vulnerableVersionRange: v.vulnerableVersionRange,
            patchedVersions: v.patchedVersions,
          })),
          htmlUrl: advisoryDetail.htmlUrl,
        }

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()

        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          advisoryContext,
          background,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigateAdvisory(worktree.id)

        if (background) {
          setCreatingFromGhsaId(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch advisory details: ${error}`)
        setCreatingFromGhsaId(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
    ]
  )

  // =========================================================================
  // Plane work item handlers
  // =========================================================================

  const handleSelectPlaneWorkItem = useCallback(
    async (item: PlaneWorkItem, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }

      setCreatingFromPlaneId(item.id)

      try {
        const planeContext = await getPlaneWorkItem(
          selectedProjectId,
          item.identifier
        )

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        createWorktree.mutate({
          projectId: selectedProjectId,
          planeContext,
          background,
        })

        if (background) {
          setCreatingFromPlaneId(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch Plane work item: ${error}`)
        setCreatingFromPlaneId(null)
      }
    },
    [selectedProjectId, createWorktree, handleOpenChange]
  )

  // =========================================================================
  // Orbit task handlers
  // =========================================================================

  const createFromOrbitTask = useCallback(
    async (task: OrbitTask, investigate: boolean, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      if (
        openExistingMatch(
          { type: 'orbit', id: orbitTaskRefId(task) },
          task.identifier
        )
      )
        return

      setCreatingFromOrbitId(task.id)
      try {
        const orbitContext = await getOrbitTask(selectedProjectId, task.id)
        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          orbitContext,
          background,
        })
        if (investigate) {
          useUIStore
            .getState()
            .markWorktreeForAutoInvestigateOrbitTask(worktree.id)
        }
        if (background) setCreatingFromOrbitId(null)
        else handleOpenChange(false)
      } catch (error) {
        toast.error(`Failed to create worktree from Orbit task: ${error}`)
        setCreatingFromOrbitId(null)
      }
    },
    [selectedProjectId, createWorktree, handleOpenChange, openExistingMatch]
  )

  const handleSelectOrbitTask = useCallback(
    (task: OrbitTask, background = false) =>
      createFromOrbitTask(task, false, background),
    [createFromOrbitTask]
  )

  const handleSelectOrbitTaskAndInvestigate = useCallback(
    (task: OrbitTask, background = false) =>
      createFromOrbitTask(task, true, background),
    [createFromOrbitTask]
  )

  const handleBulkInvestigateOrbitTasks = useCallback(
    async (selectedTasks: OrbitTask[]) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      const tasks = skipLinkedItems(selectedTasks, task => ({
        type: 'orbit',
        id: orbitTaskRefId(task),
      }))
      if (tasks.length < 1) return

      setIsBulkInvestigating(true)
      await runBulkInvestigation(tasks, 'task', 'tasks', async task => {
        const orbitContext = await getOrbitTask(selectedProjectId, task.id)
        useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          orbitContext,
          background: true,
        })
        useUIStore
          .getState()
          .markWorktreeForAutoInvestigateOrbitTask(worktree.id)
        return worktree
      })
      setIsBulkInvestigating(false)
    },
    [selectedProjectId, createWorktree, skipLinkedItems]
  )

  // =========================================================================
  // Linear issue handlers
  // =========================================================================

  const handleSelectLinearIssue = useCallback(
    async (issue: LinearIssue, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'linear', id: issue.identifier },
          issue.identifier
        )
      )
        return

      setCreatingFromLinearId(issue.id)

      try {
        const detail = await invoke<LinearIssueDetail>('get_linear_issue', {
          projectId: selectedProjectId,
          issueId: issue.id,
        })

        const linearContext = {
          id: detail.id,
          identifier: detail.identifier,
          title: detail.title,
          description: detail.description,
          comments: detail.comments ?? [],
        }

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        createWorktree.mutate({
          projectId: selectedProjectId,
          linearContext,
          background,
        })

        if (background) {
          setCreatingFromLinearId(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to fetch Linear issue details: ${error}`)
        setCreatingFromLinearId(null)
      }
    },
    [selectedProjectId, createWorktree, handleOpenChange, openExistingMatch]
  )

  const handleSelectLinearIssueAndInvestigate = useCallback(
    async (issue: LinearIssue, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'linear', id: issue.identifier },
          issue.identifier
        )
      )
        return

      setCreatingFromLinearId(issue.id)

      try {
        const detail = await invoke<LinearIssueDetail>('get_linear_issue', {
          projectId: selectedProjectId,
          issueId: issue.id,
        })

        const linearContext = {
          id: detail.id,
          identifier: detail.identifier,
          title: detail.title,
          description: detail.description,
          comments: detail.comments ?? [],
        }

        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          linearContext,
          background,
        })

        if (worktree) {
          useUIStore
            .getState()
            .markWorktreeForAutoInvestigateLinearIssue(worktree.id)
        }

        if (background) {
          setCreatingFromLinearId(null)
        } else {
          handleOpenChange(false)
        }
      } catch (error) {
        toast.error(`Failed to create worktree from Linear issue: ${error}`)
        setCreatingFromLinearId(null)
      }
    },
    [selectedProjectId, createWorktree, handleOpenChange, openExistingMatch]
  )

  // =========================================================================
  // Sentry issue handlers
  // =========================================================================

  const createFromSentryIssue = useCallback(
    async (issue: SentryIssue, investigate: boolean, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }

      setCreatingFromSentryId(issue.id)
      try {
        const sentryContext = await invoke<SentryIssueContext>(
          'get_sentry_issue',
          { projectId: selectedProjectId, issueId: issue.id }
        )
        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        const worktree = await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          sentryContext,
          background,
        })
        if (investigate) {
          useUIStore
            .getState()
            .markWorktreeForAutoInvestigateSentryIssue(worktree.id)
        }
        if (background) setCreatingFromSentryId(null)
        else handleOpenChange(false)
      } catch (error) {
        toast.error(`Failed to create worktree from Sentry issue: ${error}`)
        setCreatingFromSentryId(null)
      }
    },
    [selectedProjectId, createWorktree, handleOpenChange]
  )

  const handleSelectSentryIssue = useCallback(
    (issue: SentryIssue, background = false) =>
      createFromSentryIssue(issue, false, background),
    [createFromSentryIssue]
  )

  const handleSelectSentryIssueAndInvestigate = useCallback(
    (issue: SentryIssue, background = false) =>
      createFromSentryIssue(issue, true, background),
    [createFromSentryIssue]
  )

  // =========================================================================
  // Discussion handler (context only, no investigate)
  // =========================================================================

  const handleSelectDiscussion = useCallback(
    async (discussion: GitHubDiscussion, background = false) => {
      const projectPath = selectedProject?.path
      if (!selectedProjectId || !projectPath) {
        toast.error('No project selected')
        return
      }

      if (
        openExistingMatch(
          { type: 'discussion', id: discussion.number },
          `Discussion #${discussion.number}`
        )
      )
        return

      setCreatingFromNumber(discussion.number)
      try {
        const detail = await getGitHubDiscussion(
          projectPath,
          selectedProjectId,
          discussion.number
        )
        if (background)
          useUIStore.getState().incrementPendingBackgroundCreations()
        await createWorktree.mutateAsync({
          projectId: selectedProjectId,
          discussionContext: {
            number: detail.number,
            title: detail.title,
            content: detail.content,
          },
          background,
        })
        if (background) setCreatingFromNumber(null)
        else handleOpenChange(false)
      } catch (error) {
        toast.error(`Failed to create worktree from discussion: ${error}`)
        setCreatingFromNumber(null)
      }
    },
    [
      selectedProjectId,
      selectedProject,
      createWorktree,
      handleOpenChange,
      openExistingMatch,
    ]
  )

  // =========================================================================
  // Stack handler: create a new worktree branched off a PR head
  // =========================================================================

  const handleStackOnPR = useCallback(
    (pr: GitHubPullRequest, background = false) => {
      if (!selectedProjectId) {
        toast.error('No project selected')
        return
      }
      setStackingFromPR(pr.number)
      setStackingFromRepo(pr.repo ?? null)
      if (background)
        useUIStore.getState().incrementPendingBackgroundCreations()
      const baseBranch =
        pr.remote && pr.remote !== 'origin'
          ? `${pr.remote}/${pr.headRefName}`
          : pr.headRefName
      createWorktree.mutate(
        {
          projectId: selectedProjectId,
          baseBranch,
          background,
        },
        {
          onError: () => {
            setStackingFromPR(null)
            setStackingFromRepo(null)
          },
          onSuccess: () => {
            if (background) {
              setStackingFromPR(null)
              setStackingFromRepo(null)
            }
          },
        }
      )
      if (!background) handleOpenChange(false)
    },
    [selectedProjectId, createWorktree, handleOpenChange]
  )

  return {
    creatingFromNumber,
    creatingFromRepo,
    creatingFromLinearId,
    creatingFromPlaneId,
    creatingFromOrbitId,
    creatingFromSentryId,
    creatingFromBranch,
    creatingFromGhsaId,
    stackingFromPR,
    stackingFromRepo,
    isBulkInvestigating,
    handleOpenChange,
    handleCreateWorktree,
    handleBaseSession,
    handleSelectBranch,
    handleSelectIssue,
    handleSelectIssueAndInvestigate,
    handleBulkInvestigateIssues,
    handleSelectPR,
    handleSelectPRAndInvestigate,
    handleBulkInvestigatePRs,
    handleStackOnPR,
    handleSelectSecurityAlert,
    handleSelectSecurityAlertAndInvestigate,
    handleSelectAdvisory,
    handleSelectAdvisoryAndInvestigate,
    handleBulkInvestigateSecurity,
    handleSelectLinearIssue,
    handleSelectLinearIssueAndInvestigate,
    handleBulkInvestigateLinearIssues,
    handleSelectPlaneWorkItem,
    handleSelectOrbitTask,
    handleSelectOrbitTaskAndInvestigate,
    handleBulkInvestigateOrbitTasks,
    handleSelectSentryIssue,
    handleSelectSentryIssueAndInvestigate,
    handleBulkInvestigateSentryIssues,
    handleSelectDiscussion,
  }
}
