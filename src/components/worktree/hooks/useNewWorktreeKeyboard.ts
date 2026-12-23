import { useCallback, useEffect } from 'react'
import { GITHUB_ONLY_TABS, TABS, type TabId } from '../new-worktree-tabs'
import type {
  GitHubIssue,
  GitHubPullRequest,
  DependabotAlert,
  GitHubDiscussion,
  RepositoryAdvisory,
} from '@/types/github'
import type { LinearIssue } from '@/types/linear'
import type { PlaneWorkItem } from '@/types/plane'
import type { OrbitTask } from '@/types/orbit'
import type { SentryIssue } from '@/types/sentry'
import {
  worktreeBranchCheckoutRef,
  type RemoteBranch,
} from '@/lib/remote-worktree-sources'

interface Params {
  activeTab: TabId
  setActiveTab: (tab: TabId) => void
  /** Whether the GitHub-only Security and Discussions tabs are available (hidden for GitLab and Gitea projects). */
  githubOnlyTabsEnabled: boolean
  filteredIssues: GitHubIssue[]
  filteredPRs: GitHubPullRequest[]
  filteredSecurityAlerts: DependabotAlert[]
  filteredBranches: RemoteBranch[]
  branchRemoteCount: number
  selectedItemIndex: number
  setSelectedItemIndex: (i: number | ((prev: number) => number)) => void
  creatingFromNumber: number | null
  handleCreateWorktree: () => void
  handleBaseSession: () => void
  handleSelectIssue: (issue: GitHubIssue, background?: boolean) => void
  handleSelectIssueAndInvestigate: (
    issue: GitHubIssue,
    background?: boolean
  ) => void
  handlePreviewIssue: (issue: GitHubIssue) => void
  handleSelectPR: (pr: GitHubPullRequest, background?: boolean) => void
  handleSelectPRAndInvestigate: (
    pr: GitHubPullRequest,
    background?: boolean
  ) => void
  handlePreviewPR: (pr: GitHubPullRequest) => void
  handleSelectSecurityAlert: (
    alert: DependabotAlert,
    background?: boolean
  ) => void
  handleSelectSecurityAlertAndInvestigate: (
    alert: DependabotAlert,
    background?: boolean
  ) => void
  handlePreviewSecurityAlert: (alert: DependabotAlert) => void
  filteredAdvisories: RepositoryAdvisory[]
  handleSelectAdvisory: (
    advisory: RepositoryAdvisory,
    background?: boolean
  ) => void
  handleSelectAdvisoryAndInvestigate: (
    advisory: RepositoryAdvisory,
    background?: boolean
  ) => void
  handlePreviewAdvisory: (advisory: RepositoryAdvisory) => void
  handleSelectBranch: (branchName: string, background?: boolean) => void
  filteredLinearIssues: LinearIssue[]
  handleSelectLinearIssue: (issue: LinearIssue, background?: boolean) => void
  handleSelectLinearIssueAndInvestigate: (
    issue: LinearIssue,
    background?: boolean
  ) => void
  filteredPlaneWorkItems: PlaneWorkItem[]
  handleSelectPlaneWorkItem: (item: PlaneWorkItem, background?: boolean) => void
  filteredOrbitTasks: OrbitTask[]
  handleSelectOrbitTask: (task: OrbitTask, background?: boolean) => void
  handleSelectOrbitTaskAndInvestigate: (
    task: OrbitTask,
    background?: boolean
  ) => void
  handlePreviewOrbitTask: (task: OrbitTask) => void
  filteredSentryIssues: SentryIssue[]
  handleSelectSentryIssue: (issue: SentryIssue, background?: boolean) => void
  handleSelectSentryIssueAndInvestigate: (
    issue: SentryIssue,
    background?: boolean
  ) => void
  filteredDiscussions: GitHubDiscussion[]
  handleSelectDiscussion: (
    discussion: GitHubDiscussion,
    background?: boolean
  ) => void
}

export function useNewWorktreeKeyboard({
  activeTab,
  setActiveTab,
  githubOnlyTabsEnabled,
  filteredIssues,
  filteredPRs,
  filteredSecurityAlerts,
  filteredBranches,
  branchRemoteCount,
  selectedItemIndex,
  setSelectedItemIndex,
  creatingFromNumber,
  handleCreateWorktree,
  handleBaseSession,
  handleSelectIssue,
  handleSelectIssueAndInvestigate,
  handlePreviewIssue,
  handleSelectPR,
  handleSelectPRAndInvestigate,
  handlePreviewPR,
  handleSelectSecurityAlert,
  handleSelectSecurityAlertAndInvestigate,
  handlePreviewSecurityAlert,
  filteredAdvisories,
  handleSelectAdvisory,
  handleSelectAdvisoryAndInvestigate,
  handlePreviewAdvisory,
  handleSelectBranch,
  filteredLinearIssues,
  handleSelectLinearIssue,
  handleSelectLinearIssueAndInvestigate,
  filteredPlaneWorkItems,
  handleSelectPlaneWorkItem,
  filteredOrbitTasks,
  handleSelectOrbitTask,
  handleSelectOrbitTaskAndInvestigate,
  handlePreviewOrbitTask,
  filteredSentryIssues,
  handleSelectSentryIssue,
  handleSelectSentryIssueAndInvestigate,
  filteredDiscussions,
  handleSelectDiscussion,
}: Params) {
  // Scroll selected item into view
  useEffect(() => {
    const selectedElement = document.querySelector(
      `[data-item-index="${selectedItemIndex}"]`
    )
    selectedElement?.scrollIntoView({ block: 'nearest' })
  }, [selectedItemIndex])

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      const key = e.key.toLowerCase()

      // A focused tab button handles Enter/Space itself (native click).
      // Do not also run the list action of the active tab.
      if (
        (key === 'enter' || key === ' ') &&
        (e.target as HTMLElement)?.closest?.('[data-session-tab]')
      ) {
        return
      }

      // Tab shortcuts (Cmd+key)
      if (e.metaKey || e.ctrlKey) {
        const tab = TABS.find(t => t.key === key)
        if (tab) {
          e.preventDefault()
          // GitHub-only tabs are hidden for GitLab and Gitea; ignore their shortcut.
          if (githubOnlyTabsEnabled || !GITHUB_ONLY_TABS.has(tab.id)) {
            setActiveTab(tab.id)
          }
          return
        }
      }

      // Quick actions shortcuts
      if (activeTab === 'quick') {
        const tag = (e.target as HTMLElement)?.tagName
        if (tag !== 'INPUT' && tag !== 'TEXTAREA') {
          if (key === 'n') {
            e.preventDefault()
            e.nativeEvent.stopImmediatePropagation()
            handleCreateWorktree()
            return
          }
          if (key === 'm') {
            e.preventDefault()
            e.nativeEvent.stopImmediatePropagation()
            handleBaseSession()
            return
          }
        }
      }

      // Issues tab navigation
      if (activeTab === 'issues' && filteredIssues.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredIssues.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredIssues[selectedItemIndex]) {
          e.preventDefault()
          handleSelectIssue(
            filteredIssues[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
        if (
          key === 'o' &&
          (e.metaKey || e.ctrlKey) &&
          filteredIssues[selectedItemIndex]
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handlePreviewIssue(filteredIssues[selectedItemIndex])
          return
        }
        if (
          key === 'm' &&
          (e.metaKey || e.ctrlKey) &&
          filteredIssues[selectedItemIndex] &&
          creatingFromNumber === null
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handleSelectIssueAndInvestigate(
            filteredIssues[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
      }

      // PRs tab navigation
      if (activeTab === 'prs' && filteredPRs.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredPRs.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredPRs[selectedItemIndex]) {
          e.preventDefault()
          handleSelectPR(filteredPRs[selectedItemIndex], e.metaKey || e.ctrlKey)
          return
        }
        if (
          key === 'o' &&
          (e.metaKey || e.ctrlKey) &&
          filteredPRs[selectedItemIndex]
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handlePreviewPR(filteredPRs[selectedItemIndex])
          return
        }
        if (
          key === 'm' &&
          (e.metaKey || e.ctrlKey) &&
          filteredPRs[selectedItemIndex] &&
          creatingFromNumber === null
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handleSelectPRAndInvestigate(
            filteredPRs[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
      }

      // Security tab navigation (Dependabot alerts + Repository advisories)
      const totalSecurityItems =
        filteredSecurityAlerts.length + filteredAdvisories.length
      if (activeTab === 'security' && totalSecurityItems > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, totalSecurityItems - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter') {
          e.preventDefault()
          if (selectedItemIndex < filteredSecurityAlerts.length) {
            const alert = filteredSecurityAlerts[selectedItemIndex]
            if (alert) handleSelectSecurityAlert(alert, e.metaKey || e.ctrlKey)
          } else {
            const advisory =
              filteredAdvisories[
                selectedItemIndex - filteredSecurityAlerts.length
              ]
            if (advisory) handleSelectAdvisory(advisory, e.metaKey || e.ctrlKey)
          }
          return
        }
        if (key === 'o' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          if (selectedItemIndex < filteredSecurityAlerts.length) {
            const alert = filteredSecurityAlerts[selectedItemIndex]
            if (alert) handlePreviewSecurityAlert(alert)
          } else {
            const advisory =
              filteredAdvisories[
                selectedItemIndex - filteredSecurityAlerts.length
              ]
            if (advisory) handlePreviewAdvisory(advisory)
          }
          return
        }
        if (
          key === 'm' &&
          (e.metaKey || e.ctrlKey) &&
          creatingFromNumber === null
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          if (selectedItemIndex < filteredSecurityAlerts.length) {
            const alert = filteredSecurityAlerts[selectedItemIndex]
            if (alert)
              handleSelectSecurityAlertAndInvestigate(
                alert,
                e.metaKey || e.ctrlKey
              )
          } else {
            const advisory =
              filteredAdvisories[
                selectedItemIndex - filteredSecurityAlerts.length
              ]
            if (advisory)
              handleSelectAdvisoryAndInvestigate(
                advisory,
                e.metaKey || e.ctrlKey
              )
          }
          return
        }
      }

      // Linear tab navigation
      if (activeTab === 'linear' && filteredLinearIssues.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredLinearIssues.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredLinearIssues[selectedItemIndex]) {
          e.preventDefault()
          handleSelectLinearIssue(
            filteredLinearIssues[selectedItemIndex],
            e.metaKey
          )
          return
        }
        if (
          key === 'm' &&
          (e.metaKey || e.ctrlKey) &&
          filteredLinearIssues[selectedItemIndex]
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handleSelectLinearIssueAndInvestigate(
            filteredLinearIssues[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
      }

      // Plane tab navigation
      if (activeTab === 'plane' && filteredPlaneWorkItems.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredPlaneWorkItems.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredPlaneWorkItems[selectedItemIndex]) {
          e.preventDefault()
          handleSelectPlaneWorkItem(
            filteredPlaneWorkItems[selectedItemIndex],
            e.metaKey
          )
          return
        }
      }

      // Orbit tab navigation
      if (activeTab === 'orbit' && filteredOrbitTasks.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredOrbitTasks.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredOrbitTasks[selectedItemIndex]) {
          e.preventDefault()
          handleSelectOrbitTask(
            filteredOrbitTasks[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
        if (
          key === 'o' &&
          (e.metaKey || e.ctrlKey) &&
          filteredOrbitTasks[selectedItemIndex]
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handlePreviewOrbitTask(filteredOrbitTasks[selectedItemIndex])
          return
        }
        if (
          key === 'm' &&
          (e.metaKey || e.ctrlKey) &&
          filteredOrbitTasks[selectedItemIndex]
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handleSelectOrbitTaskAndInvestigate(
            filteredOrbitTasks[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
      }

      // Discussions tab navigation
      if (activeTab === 'discussions' && filteredDiscussions.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredDiscussions.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredDiscussions[selectedItemIndex]) {
          e.preventDefault()
          handleSelectDiscussion(
            filteredDiscussions[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
      }

      // Sentry tab navigation
      if (activeTab === 'sentry' && filteredSentryIssues.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredSentryIssues.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredSentryIssues[selectedItemIndex]) {
          e.preventDefault()
          handleSelectSentryIssue(
            filteredSentryIssues[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
        if (
          key === 'm' &&
          (e.metaKey || e.ctrlKey) &&
          filteredSentryIssues[selectedItemIndex]
        ) {
          e.preventDefault()
          e.nativeEvent.stopImmediatePropagation()
          handleSelectSentryIssueAndInvestigate(
            filteredSentryIssues[selectedItemIndex],
            e.metaKey || e.ctrlKey
          )
          return
        }
      }

      // Branches tab navigation
      if (activeTab === 'branches' && filteredBranches.length > 0) {
        if (key === 'arrowdown') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) =>
            Math.min(prev + 1, filteredBranches.length - 1)
          )
          return
        }
        if (key === 'arrowup') {
          e.preventDefault()
          setSelectedItemIndex((prev: number) => Math.max(prev - 1, 0))
          return
        }
        if (key === 'enter' && filteredBranches[selectedItemIndex]) {
          e.preventDefault()
          handleSelectBranch(
            worktreeBranchCheckoutRef(
              filteredBranches[selectedItemIndex],
              branchRemoteCount
            ),
            e.metaKey || e.ctrlKey
          )
          return
        }
      }
    },
    [
      activeTab,
      filteredIssues,
      filteredPRs,
      filteredSecurityAlerts,
      filteredAdvisories,
      filteredBranches,
      branchRemoteCount,
      selectedItemIndex,
      handleCreateWorktree,
      handleBaseSession,
      handleSelectIssue,
      handleSelectIssueAndInvestigate,
      handlePreviewIssue,
      handleSelectPR,
      handleSelectPRAndInvestigate,
      handlePreviewPR,
      handleSelectSecurityAlert,
      handleSelectSecurityAlertAndInvestigate,
      handlePreviewSecurityAlert,
      handleSelectAdvisory,
      handleSelectAdvisoryAndInvestigate,
      handlePreviewAdvisory,
      handleSelectBranch,
      filteredLinearIssues,
      filteredSentryIssues,
      handleSelectLinearIssue,
      handleSelectLinearIssueAndInvestigate,
      filteredPlaneWorkItems,
      handleSelectPlaneWorkItem,
      filteredOrbitTasks,
      handleSelectOrbitTask,
      handleSelectOrbitTaskAndInvestigate,
      handlePreviewOrbitTask,
      handleSelectSentryIssue,
      handleSelectSentryIssueAndInvestigate,
      filteredDiscussions,
      handleSelectDiscussion,
      creatingFromNumber,
      setActiveTab,
      githubOnlyTabsEnabled,
      setSelectedItemIndex,
    ]
  )

  return { handleKeyDown }
}
