import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useGhLogin } from '@/hooks/useGhLogin'
import { useMagicPreferences } from '@/services/magic'
import { useProjects } from '@/services/projects'
import {
  resolveMagicPromptProvider,
  resolveMagicPromptBackend,
  DEFAULT_INVESTIGATE_ISSUE_PROMPT,
  type CliBackend,
} from '@/types/preferences'
import { DesktopBackendModelPicker } from '@/components/chat/toolbar/DesktopBackendModelPicker'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useContextLinkUsage } from '@/hooks/useContextLinkUsage'
import { resolveSelectedModelForBackend } from '@/lib/session-defaults'
import { useForgeLogin } from '@/hooks/useForgeLogin'
import { useProjectGitProvider, providerLabels } from '@/services/git-provider'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import { X } from '@/components/icons/reicon'
import { Kbd } from '@/components/ui/kbd'
import { useIsMobile } from '@/hooks/use-mobile'
import { getModifierSymbol } from '@/lib/platform'
import { isDesktopWindow } from '@/lib/environment'
import { useUIStore } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import { parseServerResourceKey } from '@/lib/server-resource'
import { SettingsTargetProvider } from '@/lib/settings-target'
import {
  resolveDefaultTargetProjectId,
  useProjectServerTargets,
} from '@/services/project-server-targets'
import { RunOnSelect } from '@/components/projects/RunOnSelect'
import { useNewWorktreeData } from './hooks/useNewWorktreeData'
import { useNewWorktreeHandlers } from './hooks/useNewWorktreeHandlers'
import { useNewWorktreeKeyboard } from './hooks/useNewWorktreeKeyboard'
import { SessionTabBar } from './NewWorktreeItems'
import { GITHUB_ONLY_TABS, TABS, type TabId } from './new-worktree-tabs'
import { QuickActionsTab } from './QuickActionsTab'
import { GitHubIssuesTab } from './GitHubIssuesTab'
import { GitHubPRsTab } from './GitHubPRsTab'
import { SecurityAlertsTab } from './SecurityAlertsTab'
import { BranchesTab } from './BranchesTab'
import { LinearIssuesTab } from './LinearIssuesTab'
import { SentryIssuesTab } from './SentryIssuesTab'
import { GitHubDiscussionsTab } from './GitHubDiscussionsTab'
import { GitHubItemPanel } from '@/components/github/GitHubItemPanel'
import { OrbitTaskPreviewDialog } from './OrbitTaskPreviewDialog'
import type { LinearIssue } from '@/types/linear'
import type { OrbitTask } from '@/types/orbit'

export function NewWorktreeModal() {
  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const open = useUIStore(state => state.newWorktreeModalOpen)
  const { data: projects } = useProjects()
  const isServerProject = !!projects?.find(p => p.id === selectedProjectId)
    ?.server
  const { targets, repoKey } = useProjectServerTargets(
    open ? selectedProjectId : null
  )
  // The user's "Run on" choice for the project the modal was opened from.
  // Without one, the default follows the targets as they load.
  const [choice, setChoice] = useState<{
    sourceId: string
    targetId: string
  } | null>(null)
  const [wasOpen, setWasOpen] = useState(open)
  if (wasOpen !== open) {
    setWasOpen(open)
    if (!open) setChoice(null)
  }
  const defaultTargetId = useMemo(
    () =>
      selectedProjectId
        ? resolveDefaultTargetProjectId(targets, selectedProjectId, repoKey)
        : null,
    [targets, selectedProjectId, repoKey]
  )
  const targetProjectId =
    choice && choice.sourceId === selectedProjectId
      ? choice.targetId
      : defaultTargetId
  const handleTargetChange = useCallback(
    (targetId: string) => {
      if (selectedProjectId)
        setChoice({ sourceId: selectedProjectId, targetId })
    },
    [selectedProjectId]
  )
  const serverId = targetProjectId
    ? (parseServerResourceKey(targetProjectId)?.serverId ?? 'local')
    : 'local'

  // Servers (Servers tab) have only sessions: no worktrees, issues, or PRs.
  useEffect(() => {
    if (isServerProject) useUIStore.getState().setNewWorktreeModalOpen(false)
  }, [isServerProject])
  if (isServerProject) return null

  return (
    <SettingsTargetProvider serverId={serverId}>
      <NewWorktreeModalContent
        projectId={targetProjectId}
        sourceProjectId={selectedProjectId}
        onTargetChange={handleTargetChange}
      />
    </SettingsTargetProvider>
  )
}

interface NewWorktreeModalContentProps {
  /** Project the worktree is created in (the "Run on" target). */
  projectId: string | null
  /** Project the modal was opened from. */
  sourceProjectId: string | null
  onTargetChange: (projectId: string) => void
}

function NewWorktreeModalContent({
  projectId,
  sourceProjectId,
  onTargetChange,
}: NewWorktreeModalContentProps) {
  const { triggerLogin: triggerGhLogin, isGhInstalled } = useGhLogin()
  const { newWorktreeModalOpen } = useUIStore()

  // Local state
  const isMobile = useIsMobile()
  const [activeTab, setActiveTab] = useState<TabId>('quick')
  const [searchQuery, setSearchQuery] = useState('')
  const [includeClosed, setIncludeClosed] = useState(false)
  const [selectedItemIndex, setSelectedItemIndex] = useState(0)
  const [investigationBackend, setInvestigationBackend] =
    useState<CliBackend>('claude')
  const [investigationModel, setInvestigationModel] = useState('sonnet')
  const [investigationProvider, setInvestigationProvider] =
    useState('__anthropic__')
  const [previewItem, setPreviewItem] = useState<{
    type: 'issue' | 'pr' | 'security' | 'advisory'
    number: number
    ghsaId?: string
    repo?: string
  } | null>(null)
  const [orbitPreview, setOrbitPreview] = useState<OrbitTask | null>(null)
  const previewActive = !!previewItem || !!orbitPreview
  const searchInputRef = useRef<HTMLInputElement>(null)
  // Track preview-was-open across the same event cycle (ref survives after state clears)
  const previewOpenRef = useRef(false)

  // Tab changes also reset list selection/search (avoid effect chain on activeTab)
  const handleTabChange = useCallback((tab: TabId) => {
    setActiveTab(tab)
    setSelectedItemIndex(0)
    setSearchQuery('')
  }, [])

  // Hooks
  const data = useNewWorktreeData(projectId, searchQuery, includeClosed)
  const targetServerId = data.selectedProject?.serverId
  const preferences = useMagicPreferences(
    { projectId: data.selectedProjectId },
    targetServerId
  )
  const { installedBackends } = useInstalledBackends({
    enabled: newWorktreeModalOpen,
    serverId: targetServerId,
  })

  // Resolve the project's git host provider for provider-aware auth + wording.
  const { data: providerInfo, isLoading: isProviderLoading } =
    useProjectGitProvider(data.selectedProject?.path, {
      projectId: data.selectedProject?.id,
    })
  const provider = providerInfo?.provider ?? 'github'
  // Until the provider resolves it defaults to `github`; auth-error UI must wait
  // for this so a GitLab or Gitea project never flashes the GitHub sign-in prompt.
  const providerResolved = !isProviderLoading
  const labels = providerLabels(provider)
  const { triggerLogin, isCliInstalled } = useForgeLogin(provider)
  // Security (Dependabot/advisories) and Discussions are GitHub-only.
  const githubOnlyTabsEnabled = provider === 'github'
  const displayTabs = TABS.filter(
    tab => !GITHUB_ONLY_TABS.has(tab.id) || githubOnlyTabsEnabled
  ).map(tab =>
    tab.id === 'prs' ? { ...tab, label: labels.pullRequestsShort } : tab
  )
  // If the active tab was hidden (e.g. Security selected, then provider resolves
  // to GitLab or Gitea), fall back to a safe default instead of a blank hidden tab.
  const activeTabAvailable = displayTabs.some(tab => tab.id === activeTab)

  // Existing worktrees/sessions per issue/PR/alert/Linear issue (duplicate guard)
  const { getMatches: getContextMatches } = useContextLinkUsage({
    enabled: newWorktreeModalOpen,
    projectId: data.selectedProjectId,
    projectPath: data.selectedProject?.path ?? null,
  })
  const handlers = useNewWorktreeHandlers(
    data,
    {
      setActiveTab: handleTabChange,
      setSearchQuery,
      setSelectedItemIndex,
      setIncludeClosed,
    },
    {
      backend: investigationBackend,
      model: investigationModel,
      provider:
        investigationBackend !== 'claude' ||
        investigationProvider === '__anthropic__'
          ? null
          : investigationProvider,
      promptTemplate:
        preferences?.magic_prompts?.investigate_issue ??
        DEFAULT_INVESTIGATE_ISSUE_PROMPT,
    },
    getContextMatches
  )

  // Another target has other issues, PRs, and branches.
  const handleTargetChange = useCallback(
    (targetId: string) => {
      onTargetChange(targetId)
      setSelectedItemIndex(0)
    },
    [onTargetChange]
  )

  const handlePreviewIssue = (issue: { number: number; repo?: string }) => {
    previewOpenRef.current = true
    setPreviewItem({ type: 'issue', number: issue.number, repo: issue.repo })
  }

  const handlePreviewPR = (pr: { number: number; repo?: string }) => {
    previewOpenRef.current = true
    setPreviewItem({ type: 'pr', number: pr.number, repo: pr.repo })
  }

  const handlePreviewSecurityAlert = (alert: { number: number }) => {
    previewOpenRef.current = true
    setPreviewItem({ type: 'security', number: alert.number })
  }

  // LinearIssuesTab passes the Linear issue shape; the Orbit tab lists OrbitTasks.
  const handlePreviewOrbitTask = (task: LinearIssue) => {
    previewOpenRef.current = true
    setOrbitPreview(task as OrbitTask)
  }

  const closePreview = () => {
    previewOpenRef.current = true
    setPreviewItem(null)
    setOrbitPreview(null)
    // Clear ref after the current event cycle so parent guards still block
    requestAnimationFrame(() => {
      previewOpenRef.current = false
    })
  }

  const handlePreviewAdvisory = (advisory: { ghsaId: string }) => {
    // Advisories use ghsaId as identifier; we pass number=0 since it's not number-based
    previewOpenRef.current = true
    setPreviewItem({ type: 'advisory', number: 0, ghsaId: advisory.ghsaId })
  }

  // With several remotes the quick actions are per-remote, so the "N" shortcut
  // targets the first one (origin) instead of the project default branch.
  const defaultBranch = data.selectedProject?.default_branch
  const primaryRemote = data.remotes?.[0]?.name
  const quickCreateBase =
    defaultBranch && (data.remotes?.length ?? 0) > 1 && primaryRemote
      ? `${primaryRemote}/${defaultBranch}`
      : undefined

  const { handleKeyDown } = useNewWorktreeKeyboard({
    activeTab,
    setActiveTab: handleTabChange,
    githubOnlyTabsEnabled,
    filteredIssues: data.filteredIssues,
    filteredPRs: data.filteredPRs,
    filteredSecurityAlerts: data.filteredSecurityAlerts,
    filteredBranches: data.filteredBranches,
    branchRemoteCount: data.branchRemoteCount,
    selectedItemIndex,
    setSelectedItemIndex,
    creatingFromNumber: handlers.creatingFromNumber,
    handleCreateWorktree: () =>
      handlers.handleCreateWorktree(undefined, quickCreateBase),
    handleBaseSession: handlers.handleBaseSession,
    handleSelectIssue: handlers.handleSelectIssue,
    handleSelectIssueAndInvestigate: handlers.handleSelectIssueAndInvestigate,
    handlePreviewIssue,
    handleSelectPR: handlers.handleSelectPR,
    handleSelectPRAndInvestigate: handlers.handleSelectPRAndInvestigate,
    handlePreviewPR,
    handleSelectSecurityAlert: handlers.handleSelectSecurityAlert,
    handleSelectSecurityAlertAndInvestigate:
      handlers.handleSelectSecurityAlertAndInvestigate,
    handlePreviewSecurityAlert,
    filteredAdvisories: data.filteredAdvisories,
    handleSelectAdvisory: handlers.handleSelectAdvisory,
    handleSelectAdvisoryAndInvestigate:
      handlers.handleSelectAdvisoryAndInvestigate,
    handlePreviewAdvisory,
    handleSelectBranch: handlers.handleSelectBranch,
    filteredLinearIssues: data.filteredLinearIssues,
    handleSelectLinearIssue: handlers.handleSelectLinearIssue,
    handleSelectLinearIssueAndInvestigate:
      handlers.handleSelectLinearIssueAndInvestigate,
    filteredPlaneWorkItems: data.filteredPlaneWorkItems,
    handleSelectPlaneWorkItem: handlers.handleSelectPlaneWorkItem,
    filteredOrbitTasks: data.filteredOrbitTasks,
    handleSelectOrbitTask: handlers.handleSelectOrbitTask,
    handleSelectOrbitTaskAndInvestigate:
      handlers.handleSelectOrbitTaskAndInvestigate,
    handlePreviewOrbitTask,
    filteredSentryIssues: data.filteredSentryIssues,
    handleSelectSentryIssue: handlers.handleSelectSentryIssue,
    handleSelectSentryIssueAndInvestigate:
      handlers.handleSelectSentryIssueAndInvestigate,
    filteredDiscussions: data.filteredDiscussions,
    handleSelectDiscussion: handlers.handleSelectDiscussion,
  })

  // Reset to a safe tab when the current one is hidden (e.g. Security on GitLab).
  useEffect(() => {
    if (!activeTabAvailable) {
      handleTabChange('quick')
    }
  }, [activeTabAvailable, handleTabChange])

  // Apply store-provided default tab when modal opens (resets selection via handleTabChange)
  useEffect(() => {
    if (newWorktreeModalOpen) {
      const { newWorktreeModalDefaultTab, setNewWorktreeModalDefaultTab } =
        useUIStore.getState()
      if (newWorktreeModalDefaultTab) {
        // eslint-disable-next-line react-hooks/set-state-in-effect
        handleTabChange(newWorktreeModalDefaultTab)
        setNewWorktreeModalDefaultTab(null)
      }
    }
  }, [newWorktreeModalOpen, handleTabChange])

  const investigationKind = activeTab === 'prs' ? 'pr' : 'issue'
  const defaultInvestigationBackend =
    resolveMagicPromptBackend(
      preferences?.magic_prompt_backends,
      `investigate_${investigationKind}_backend`,
      data.selectedProject?.default_backend ?? preferences?.default_backend
    ) ?? 'claude'
  const defaultInvestigationProvider =
    defaultInvestigationBackend === 'claude'
      ? resolveMagicPromptProvider(
          preferences?.magic_prompt_providers,
          `investigate_${investigationKind}_provider`,
          preferences?.default_provider
        )
      : null
  const defaultInvestigationModel = resolveSelectedModelForBackend(
    defaultInvestigationBackend,
    preferences?.magic_prompt_models?.[
      `investigate_${investigationKind}_model`
    ],
    preferences
  )

  // Only relevant defaults reset selection, not favorites/fast-mode updates.
  useEffect(() => {
    if (
      !newWorktreeModalOpen ||
      (activeTab !== 'issues' && activeTab !== 'prs')
    )
      return
    setInvestigationBackend(defaultInvestigationBackend)
    setInvestigationProvider(defaultInvestigationProvider ?? '__anthropic__')
    setInvestigationModel(
      defaultInvestigationProvider &&
        !['opus', 'sonnet', 'haiku'].includes(defaultInvestigationModel)
        ? 'sonnet'
        : defaultInvestigationModel
    )
  }, [
    newWorktreeModalOpen,
    activeTab,
    defaultInvestigationBackend,
    defaultInvestigationProvider,
    defaultInvestigationModel,
  ])

  // Focus search input when switching to searchable tabs
  useEffect(() => {
    if (
      (activeTab === 'issues' ||
        activeTab === 'prs' ||
        activeTab === 'security' ||
        activeTab === 'branches' ||
        activeTab === 'linear' ||
        activeTab === 'plane' ||
        activeTab === 'orbit' ||
        activeTab === 'sentry' ||
        activeTab === 'discussions') &&
      newWorktreeModalOpen
    ) {
      const timer = setTimeout(() => {
        searchInputRef.current?.focus()
      }, 50)
      return () => clearTimeout(timer)
    }
  }, [activeTab, newWorktreeModalOpen])

  const investigatePicker = newWorktreeModalOpen && (
    <div className="flex min-w-0 max-w-72 items-center gap-1.5">
      <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
        Investigate with
      </span>
      <DesktopBackendModelPicker
        triggerClassName="!flex h-6 min-w-0 shrink border-transparent bg-transparent px-2"
        keyboardShortcuts={false}
        selectedBackend={investigationBackend}
        selectedModel={investigationModel}
        selectedProvider={
          investigationBackend === 'claude' &&
          investigationProvider !== '__anthropic__'
            ? investigationProvider
            : null
        }
        installedBackends={installedBackends}
        customCliProfiles={preferences?.custom_cli_profiles ?? []}
        onProviderChange={provider => {
          setInvestigationBackend('claude')
          setInvestigationProvider(provider)
          setInvestigationModel(
            provider === '__anthropic__'
              ? resolveSelectedModelForBackend('claude', undefined, preferences)
              : 'sonnet'
          )
        }}
        onModelChange={setInvestigationModel}
        onBackendModelChange={(backend, model) => {
          setInvestigationBackend(backend)
          setInvestigationModel(model)
          if (backend !== 'claude') setInvestigationProvider('__anthropic__')
        }}
      />
    </div>
  )

  return (
    <>
      <Dialog
        open={newWorktreeModalOpen}
        onOpenChange={open => {
          if (!open && (previewActive || previewOpenRef.current)) return
          handlers.handleOpenChange(open)
        }}
      >
        <DialogContent
          showCloseButton={false}
          className={`!w-screen !h-dvh !max-w-screen !max-h-none !rounded-none gap-0 p-0 sm:!w-[calc(100vw-4rem)] sm:!max-w-[calc(100vw-4rem)] sm:!h-[85vh] sm:!rounded-lg flex flex-col overflow-hidden ${MOBILE_FULLSCREEN_SAFE_AREA_CLASS}`}
          onKeyDown={handleKeyDown}
          onEscapeKeyDown={e => {
            if (previewActive || previewOpenRef.current) e.preventDefault()
          }}
          onPointerDownOutside={e => {
            if (previewActive || previewOpenRef.current) e.preventDefault()
          }}
          onInteractOutside={e => {
            if (previewActive || previewOpenRef.current) e.preventDefault()
          }}
          onFocusOutside={e => {
            if (previewActive || previewOpenRef.current) e.preventDefault()
          }}
        >
          <div className="flex h-10 shrink-0 items-center gap-3 border-b border-border px-3">
            <DialogTitle className="shrink-0 text-sm font-medium max-sm:sr-only">
              New session
              <span className="hidden text-muted-foreground sm:inline">
                {' '}
                · {data.selectedProject?.name ?? 'Project'}
              </span>
            </DialogTitle>
            <SessionTabBar
              activeTab={activeTab}
              onTabChange={handleTabChange}
              tabs={displayTabs}
              counts={{ issues: data.openIssueCount, prs: data.openPRCount }}
            />
            {/* The desktop Actions tab shows "Run on" under its composer.
                Mobile shows it in its own row under the header. */}
            {sourceProjectId &&
              projectId &&
              !isMobile &&
              !(activeTab === 'quick' && isDesktopWindow()) && (
                <RunOnSelect
                  sourceProjectId={sourceProjectId}
                  value={projectId}
                  onChange={handleTargetChange}
                  variant="header"
                />
              )}
            <DialogClose
              aria-label="Close"
              className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <X className="size-3.5" />
            </DialogClose>
          </div>
          {isMobile && sourceProjectId && projectId && (
            <div className="flex shrink-0 items-center border-b border-border px-1 empty:hidden">
              <RunOnSelect
                sourceProjectId={sourceProjectId}
                value={projectId}
                onChange={handleTargetChange}
                variant="strip"
              />
            </div>
          )}

          {/* Tab content */}
          <div className="flex-1 min-h-0 flex flex-col">
            {activeTab === 'quick' && (
              <QuickActionsTab
                hasBaseSession={data.hasBaseSession}
                onCreateWorktree={handlers.handleCreateWorktree}
                onBaseSession={handlers.handleBaseSession}
                isCreating={
                  data.createWorktree.isPending ||
                  data.createBaseSession.isPending
                }
                projectId={data.selectedProjectId}
                sourceProjectId={sourceProjectId}
                onTargetChange={handleTargetChange}
                jeanConfig={data.jeanConfig}
                remotes={data.remotes}
                projectPath={data.selectedProject?.path}
                defaultBranch={defaultBranch}
                branches={data.branches}
                isLoadingBranches={data.isLoadingBranches}
              />
            )}

            {activeTab === 'issues' && (
              <GitHubIssuesTab
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                includeClosed={includeClosed}
                setIncludeClosed={setIncludeClosed}
                issues={data.filteredIssues}
                isLoading={data.isLoadingIssues}
                isRefetching={data.isRefetchingIssues}
                isSearching={data.isSearchingIssues}
                error={data.issuesError}
                onRefresh={() => data.refetchIssues()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectIssue={handlers.handleSelectIssue}
                onInvestigateIssue={handlers.handleSelectIssueAndInvestigate}
                onBulkInvestigateIssues={handlers.handleBulkInvestigateIssues}
                onPreviewIssue={handlePreviewIssue}
                creatingFromNumber={handlers.creatingFromNumber}
                creatingFromRepo={handlers.creatingFromRepo}
                showSource={data.showGitHubSource}
                hasMultipleGitHubRemotes={data.hasMultipleGitHubRemotes}
                primaryGitHubRemote={data.primaryGitHubRemote}
                isBulkInvestigating={handlers.isBulkInvestigating}
                searchInputRef={searchInputRef}
                onLogin={triggerLogin}
                isCliInstalled={isCliInstalled}
                provider={provider}
                providerResolved={providerResolved}
                getContextMatches={getContextMatches}
                groups={data.issueGroups}
                toolbarEnd={investigatePicker}
              />
            )}

            {activeTab === 'prs' && (
              <GitHubPRsTab
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                includeClosed={includeClosed}
                setIncludeClosed={setIncludeClosed}
                prs={data.filteredPRs}
                isLoading={data.isLoadingPRs}
                isRefetching={data.isRefetchingPRs}
                isSearching={data.isSearchingPRs}
                error={data.prsError}
                onRefresh={() => data.refetchPRs()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectPR={handlers.handleSelectPR}
                onInvestigatePR={handlers.handleSelectPRAndInvestigate}
                onBulkInvestigatePRs={handlers.handleBulkInvestigatePRs}
                onStackPR={handlers.handleStackOnPR}
                onPreviewPR={handlePreviewPR}
                creatingFromNumber={handlers.creatingFromNumber}
                creatingFromRepo={handlers.creatingFromRepo}
                stackingFromPR={handlers.stackingFromPR}
                stackingFromRepo={handlers.stackingFromRepo}
                showSource={data.showGitHubSource}
                hasMultipleGitHubRemotes={data.hasMultipleGitHubRemotes}
                primaryGitHubRemote={data.primaryGitHubRemote}
                isBulkInvestigating={handlers.isBulkInvestigating}
                searchInputRef={searchInputRef}
                onLogin={triggerLogin}
                isCliInstalled={isCliInstalled}
                provider={provider}
                providerResolved={providerResolved}
                getContextMatches={getContextMatches}
                groups={data.prGroups}
                toolbarEnd={investigatePicker}
              />
            )}

            {activeTab === 'security' && (
              <SecurityAlertsTab
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                includeClosed={includeClosed}
                setIncludeClosed={setIncludeClosed}
                alerts={data.filteredSecurityAlerts}
                isLoading={data.isLoadingSecurityAlerts}
                isRefetching={data.isRefetchingSecurityAlerts}
                error={data.securityError}
                onRefresh={() => {
                  data.refetchSecurityAlerts()
                  data.refetchAdvisories()
                }}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectAlert={handlers.handleSelectSecurityAlert}
                onInvestigateAlert={
                  handlers.handleSelectSecurityAlertAndInvestigate
                }
                onPreviewAlert={handlePreviewSecurityAlert}
                creatingFromNumber={handlers.creatingFromNumber}
                searchInputRef={searchInputRef}
                onGhLogin={triggerGhLogin}
                isGhInstalled={isGhInstalled}
                filteredAdvisories={data.filteredAdvisories}
                isLoadingAdvisories={data.isLoadingAdvisories}
                isRefetchingAdvisories={data.isRefetchingAdvisories}
                onSelectAdvisory={handlers.handleSelectAdvisory}
                onInvestigateAdvisory={
                  handlers.handleSelectAdvisoryAndInvestigate
                }
                onPreviewAdvisory={handlePreviewAdvisory}
                creatingFromGhsaId={handlers.creatingFromGhsaId}
                onBulkInvestigateSecurity={
                  handlers.handleBulkInvestigateSecurity
                }
                isBulkInvestigating={handlers.isBulkInvestigating}
                getContextMatches={getContextMatches}
              />
            )}

            {activeTab === 'linear' && (
              <LinearIssuesTab
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                issues={data.filteredLinearIssues}
                isLoading={data.isLoadingLinearIssues}
                isRefetching={data.isRefetchingLinearIssues}
                isSearching={data.isSearchingLinearIssues}
                error={data.linearIssuesError}
                onRefresh={() => data.refetchLinearIssues()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectIssue={handlers.handleSelectLinearIssue}
                onInvestigateIssue={
                  handlers.handleSelectLinearIssueAndInvestigate
                }
                onBulkInvestigateIssues={
                  handlers.handleBulkInvestigateLinearIssues
                }
                creatingFromId={handlers.creatingFromLinearId}
                isBulkInvestigating={handlers.isBulkInvestigating}
                searchInputRef={searchInputRef}
                getContextMatches={getContextMatches}
              />
            )}

            {activeTab === 'plane' && (
              <LinearIssuesTab
                provider="plane"
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                issues={data.filteredPlaneWorkItems}
                isLoading={data.isLoadingPlaneWorkItems}
                isRefetching={data.isRefetchingPlaneWorkItems}
                isSearching={data.isSearchingPlaneWorkItems}
                error={data.planeWorkItemsError}
                onRefresh={() => data.refetchPlaneWorkItems()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectIssue={handlers.handleSelectPlaneWorkItem}
                creatingFromId={handlers.creatingFromPlaneId}
                searchInputRef={searchInputRef}
              />
            )}

            {activeTab === 'orbit' && (
              <LinearIssuesTab
                provider="orbit"
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                issues={data.filteredOrbitTasks}
                isLoading={data.isLoadingOrbitTasks}
                isRefetching={
                  data.isRefetchingOrbitTasks && !data.isLoadingMoreOrbitTasks
                }
                isSearching={data.isSearchingOrbitTasks}
                error={data.orbitTasksError}
                onRefresh={() => data.refetchOrbitTasks()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectIssue={(issue, background) =>
                  handlers.handleSelectOrbitTask(issue as OrbitTask, background)
                }
                onInvestigateIssue={(issue, background) =>
                  handlers.handleSelectOrbitTaskAndInvestigate(
                    issue as OrbitTask,
                    background
                  )
                }
                onBulkInvestigateIssues={issues =>
                  handlers.handleBulkInvestigateOrbitTasks(
                    issues as OrbitTask[]
                  )
                }
                onPreviewIssue={handlePreviewOrbitTask}
                creatingFromId={handlers.creatingFromOrbitId}
                isBulkInvestigating={handlers.isBulkInvestigating}
                searchInputRef={searchInputRef}
                getContextMatches={getContextMatches}
                hasMore={!searchQuery.trim() && data.hasMoreOrbitTasks}
                isLoadingMore={data.isLoadingMoreOrbitTasks}
                onLoadMore={() => void data.fetchMoreOrbitTasks()}
              />
            )}

            {activeTab === 'sentry' && (
              <SentryIssuesTab
                projectId={data.selectedProjectId ?? ''}
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                issues={data.filteredSentryIssues}
                isLoading={data.isLoadingSentryIssues}
                isRefetching={data.isRefetchingSentryIssues}
                error={data.sentryIssuesError}
                onRefresh={() => data.refetchSentryIssues()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectIssue={handlers.handleSelectSentryIssue}
                onInvestigateIssue={
                  handlers.handleSelectSentryIssueAndInvestigate
                }
                onBulkInvestigateIssues={
                  handlers.handleBulkInvestigateSentryIssues
                }
                creatingFromId={handlers.creatingFromSentryId}
                isBulkInvestigating={handlers.isBulkInvestigating}
                searchInputRef={searchInputRef}
              />
            )}

            {activeTab === 'discussions' && (
              <GitHubDiscussionsTab
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                includeClosed={includeClosed}
                setIncludeClosed={setIncludeClosed}
                discussions={data.filteredDiscussions}
                isLoading={data.isLoadingDiscussions}
                isRefetching={data.isRefetchingDiscussions}
                isSearching={data.isSearchingDiscussions}
                error={data.discussionsError}
                onRefresh={() => data.refetchDiscussions()}
                hasMore={!searchQuery.trim() && data.hasMoreDiscussions}
                isLoadingMore={data.isLoadingMoreDiscussions}
                onLoadMore={() => void data.fetchMoreDiscussions()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectDiscussion={handlers.handleSelectDiscussion}
                creatingFromNumber={handlers.creatingFromNumber}
                searchInputRef={searchInputRef}
                onLogin={triggerGhLogin}
                isGhInstalled={isGhInstalled}
                getContextMatches={getContextMatches}
              />
            )}

            {activeTab === 'branches' && (
              <BranchesTab
                searchQuery={searchQuery}
                setSearchQuery={setSearchQuery}
                branches={data.filteredBranches}
                remoteCount={data.branchRemoteCount}
                isLoading={data.isLoadingBranches}
                isRefetching={data.isRefetchingBranches}
                error={data.branchesError}
                onRefresh={() => data.refetchBranches()}
                selectedIndex={selectedItemIndex}
                setSelectedIndex={setSelectedItemIndex}
                onSelectBranch={handlers.handleSelectBranch}
                creatingFromBranch={handlers.creatingFromBranch}
                searchInputRef={searchInputRef}
              />
            )}
          </div>

          {activeTab !== 'quick' && !isMobile && (
            <div className="flex h-7 shrink-0 items-center border-t border-border px-3 text-2xs text-muted-foreground">
              Hold{' '}
              <Kbd data-web-visible className="mx-1 py-0">
                {getModifierSymbol()}
              </Kbd>{' '}
              to open in background
            </div>
          )}
        </DialogContent>
      </Dialog>
      {previewItem && data.selectedProject && (
        <GitHubItemPanel
          open={!!previewItem}
          onOpenChange={open => {
            if (!open) closePreview()
          }}
          projectPath={data.selectedProject.path}
          projectId={data.selectedProject.id}
          type={previewItem.type}
          number={previewItem.number}
          ghsaId={previewItem.ghsaId}
          repo={previewItem.repo}
        />
      )}
      {orbitPreview && data.selectedProjectId && (
        <OrbitTaskPreviewDialog
          projectId={data.selectedProjectId}
          task={orbitPreview}
          onOpenChange={open => {
            if (!open) closePreview()
          }}
        />
      )}
    </>
  )
}

export default NewWorktreeModal
