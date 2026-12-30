import { DevinLocationPicker } from '@/components/chat/toolbar/DevinLocationPicker'
import { memo, useCallback, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Zap } from '@/components/icons/reicon'
import { dismissibleToast } from '@/lib/dismissible-toast'
import { invoke } from '@/lib/transport'
import { useUIStore } from '@/store/ui-store'
import {
  gitPush,
  triggerImmediateGitPoll,
  fetchWorktreesStatus,
  performGitPull,
  pullAndPushToastOptions,
  performGitSync,
} from '@/services/git-status'
import { useChatStore } from '@/store/chat-store'
import { pushNeedsRemotePicker, useRemotePicker } from '@/hooks/useRemotePicker'
import { useAllBackendsMcpHealth } from '@/services/mcp'
import {
  getModelFastInfo,
  type ClaudeModel,
  type CodexProviderProfile,
} from '@/types/preferences'
import {
  getSupportedExecutionModes,
  type EffortLevel,
  type ThinkingLevel,
} from '@/types/chat'
import type { ChatToolbarProps } from '@/components/chat/toolbar/types'
import { MobileToolbarMenu } from '@/components/chat/toolbar/MobileToolbarMenu'
import {
  MobileSettingsMenu,
  type MobileSettingsMenuHandle,
} from '@/components/chat/toolbar/MobileSettingsMenu'
import { MobileBackendModelPickerSheet } from '@/components/chat/toolbar/MobileBackendModelPickerSheet'
import { DesktopToolbarControls } from '@/components/chat/toolbar/DesktopToolbarControls'
import {
  ThreadDetailsButton,
  buildThreadContextItems,
} from '@/components/chat/toolbar/ThreadDetailsButton'
import {
  TITLEBAR_THREAD_DETAILS_SLOT_ID,
  useTitleBarSlot,
} from '@/components/titlebar/breadcrumb-slot'
import { ExecutionModeDropdown } from '@/components/chat/toolbar/ExecutionModeDropdown'
import { SendCancelButton } from '@/components/chat/toolbar/SendCancelButton'
import { ContextViewerDialog } from '@/components/chat/toolbar/ContextViewerDialog'
import { RevertLastCommitDialog } from '@/components/shared/RevertLastCommitDialog'
import {
  CODEX_MODEL_OPTIONS,
  EFFORT_LEVEL_OPTIONS,
  MODEL_OPTIONS,
  OPENCODE_MODEL_OPTIONS,
  PI_EFFORT_LEVEL_OPTIONS,
  PI_MODEL_OPTIONS,
  THINKING_LEVEL_OPTIONS,
} from '@/components/chat/toolbar/toolbar-options'
import { useToolbarDerivedState } from '@/components/chat/toolbar/useToolbarDerivedState'
import { useContextViewer } from '@/components/chat/toolbar/useContextViewer'
import {
  formatOpencodeModelLabel,
  formatPiModelLabel,
} from '@/components/chat/toolbar/toolbar-utils'
import { useAvailableOpencodeModels } from '@/services/opencode-cli'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { parseServerResourceKey } from '@/lib/server-resource'
import { useAvailablePiModels } from '@/services/pi-cli'
import { useIsMobile } from '@/hooks/use-mobile'
import { useLoadedPlaneWorkItemContexts } from '@/services/plane'
import type { LoadedPlaneWorkItemContext } from '@/types/plane'
import { useLoadedOrbitTaskContexts } from '@/services/orbit'
import type { LoadedOrbitTaskContext } from '@/types/orbit'
import {
  BackendLabel,
  getBackendPlainLabel,
} from '@/components/ui/backend-label'
import type { RevertCommitResponse } from '@/types/projects'
import { useOfflineServerName } from '@/lib/server-reachability'

const EMPTY_PLANE_CONTEXTS: LoadedPlaneWorkItemContext[] = []
const EMPTY_ORBIT_CONTEXTS: LoadedOrbitTaskContext[] = []

// eslint-disable-next-line react-refresh/only-export-components
export {
  MODEL_OPTIONS,
  CODEX_MODEL_OPTIONS,
  OPENCODE_MODEL_OPTIONS,
  THINKING_LEVEL_OPTIONS,
  EFFORT_LEVEL_OPTIONS,
  PI_EFFORT_LEVEL_OPTIONS,
}
export type { ChatToolbarProps }

/** Stable default so omit/undefined doesn't allocate a new [] each render. */
const EMPTY_CODEX_PROVIDERS: CodexProviderProfile[] = []

/** Tracks concurrent ChatToolbar mounts (remount races during session switch). */

export const ChatToolbar = memo(function ChatToolbar({
  isSending,
  hasPendingQuestions,
  hasPendingAttachments,
  hasInputValue,
  executionMode,
  selectedBackend,
  selectedModel,
  selectedProvider,
  selectedThinkingLevel,
  selectedEffortLevel,
  useAdaptiveThinking,
  hideThinkingLevel,
  isDevinCloud = false,
  sessionHasMessages,
  providerLocked,
  baseBranch,
  baseRemote,
  isModal = false,
  prUrl,
  prNumber,
  displayStatus,
  activeWorktreePath,
  worktreeId,
  activeSessionId,
  projectId,
  runScripts,
  packageScripts,
  favoritePackageScripts,
  loadedIssueContexts,
  loadedPRContexts,
  loadedDiscussionContexts,
  loadedSecurityContexts,
  loadedAdvisoryContexts,
  loadedLinearContexts,
  loadedSentryContexts,
  attachedSavedContexts,
  onOpenMagicModal,
  onLoadContext,
  onCommit,
  onCommitAndPush,
  onOpenPr,
  onReview,
  onMerge,
  onMergePr,
  onResolveConflicts,
  hasOpenPr,
  installedBackends,
  onModelChange,
  onBackendModelChange,
  onProviderChange,
  customCliProfiles,
  customCodexProviders = EMPTY_CODEX_PROVIDERS,
  onThinkingLevelChange,
  onEffortLevelChange,
  onSetExecutionMode,
  onAttach,
  onCancel,
  willSteer,
  actionWithModifier,
  canSteer,
  onSteer,
  onQueue,
  queuedMessageCount,
  availableMcpServers,
  enabledMcpServers,
  onToggleMcpServer,
  onOpenProjectSettings,
  onRunCommand,
  onRunPackageScript,
  onToggleFavoritePackageScript,
  sessionLatestUsage,
  sessionTotalUsage,
}: ChatToolbarProps) {
  const {
    statuses: mcpStatuses,
    isFetching: isHealthChecking,
    refetchAll: checkHealth,
  } = useAllBackendsMcpHealth(installedBackends, activeWorktreePath)

  const [mcpDropdownOpen, setMcpDropdownOpen] = useState(false)
  const [mobileBackendModelPickerOpen, setMobileBackendModelPickerOpen] =
    useState(false)
  const mobileSettingsMenuRef = useRef<MobileSettingsMenuHandle>(null)
  const isMobile = useIsMobile()
  const focusChatInputOnClose = useCallback((event: Event) => {
    event.preventDefault()
    window.dispatchEvent(new CustomEvent('focus-chat-input'))
  }, [])
  const zenMode = useUIStore(state => state.zenMode)
  const threadDetailsSlot = useTitleBarSlot(
    TITLEBAR_THREAD_DETAILS_SLOT_ID,
    !zenMode
  )
  const [revertConfirmOpen, setRevertConfirmOpen] = useState(false)

  const pickRemoteOrRun = useRemotePicker(
    activeWorktreePath,
    worktreeId ? { worktreeId } : null
  )

  const handleMcpDropdownOpenChange = useCallback(
    (open: boolean) => {
      setMcpDropdownOpen(open)
      if (open) {
        checkHealth()
      }
    },
    [checkHealth]
  )

  const { data: availableOpencodeModels } = useAvailableOpencodeModels({
    enabled: selectedBackend === 'opencode',
  })
  const opencodeModelOptions =
    availableOpencodeModels?.map(model => ({
      value: model,
      label: formatOpencodeModelLabel(model),
    })) ?? OPENCODE_MODEL_OPTIONS
  const { data: availablePiModels } = useAvailablePiModels({
    enabled: selectedBackend === 'pi',
  })
  const piModelOptions =
    availablePiModels?.map(model => ({
      value: `pi/${model.id}`,
      label: model.label || formatPiModelLabel(model.id),
      is_default: model.is_default,
    })) ?? PI_MODEL_OPTIONS

  const reasoningCatalog = useReasoningCatalog({
    enabled: selectedBackend === 'opencode',
    serverId: worktreeId
      ? parseServerResourceKey(worktreeId)?.serverId
      : undefined,
  })

  const {
    isCodex,
    activeMcpCount,
    backendModelSections,
    selectedModelLabel,
    selectedModelReasoning,
  } = useToolbarDerivedState({
    selectedBackend,
    selectedProvider,
    selectedModel,
    opencodeModelOptions,
    piModelOptions,
    customCliProfiles,
    installedBackends,
    availableMcpServers,
    enabledMcpServers,
    reasoningCatalog,
  })
  const availableExecutionModes = getSupportedExecutionModes(selectedBackend)
  const hasMultipleBackendModelChoices =
    backendModelSections.reduce(
      (count, section) => count + section.options.length,
      0
    ) > 1

  const backendModelLabel = useMemo(
    () => (
      <>
        <BackendLabel
          backend={selectedBackend}
          badgeClassName="text-2xs leading-3"
        />
        <span className="truncate">· {selectedModelLabel}</span>
        {getModelFastInfo(selectedBackend, selectedModel).isFast && (
          <Zap
            className="h-3 w-3 shrink-0 fill-current text-warning"
            aria-label="Fast mode"
          />
        )}
      </>
    ),
    [selectedBackend, selectedModel, selectedModelLabel]
  )

  const backendModelLabelText = useMemo(
    () => `${getBackendPlainLabel(selectedBackend)} · ${selectedModelLabel}`,
    [selectedBackend, selectedModelLabel]
  )

  const {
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
  } = useContextViewer({
    activeSessionId,
    activeWorktreePath,
    worktreeId,
    projectId,
  })

  const { data: loadedPlaneContexts = EMPTY_PLANE_CONTEXTS } =
    useLoadedPlaneWorkItemContexts(
      activeSessionId ?? null,
      worktreeId ?? null,
      projectId ?? null
    )

  const { data: loadedOrbitContexts = EMPTY_ORBIT_CONTEXTS } =
    useLoadedOrbitTaskContexts(
      activeSessionId ?? null,
      worktreeId ?? null,
      projectId ?? null
    )

  const handleModelChange = useCallback(
    (value: string) => {
      onModelChange(value as ClaudeModel)
    },
    [onModelChange]
  )

  const handleProviderChange = useCallback(
    (value: string) => {
      const provider =
        value === 'default' ||
        value === '__anthropic__' ||
        value === '__default__'
          ? null
          : value
      onProviderChange(provider)
      if (provider) {
        if (selectedModel === 'claude-opus-4-8[1m]') {
          onModelChange('claude-opus-4-8' as ClaudeModel)
        } else if (selectedModel === 'claude-opus-4-7[1m]') {
          onModelChange('claude-opus-4-7' as ClaudeModel)
        } else if (
          selectedModel === 'claude-opus-4-6[1m]' ||
          selectedModel === 'claude-sonnet-4-6[1m]' ||
          selectedModel === 'claude-opus-4-6-fast' ||
          selectedModel === 'claude-opus-4-6[1m]-fast'
        ) {
          onModelChange('claude-opus-4-6' as ClaudeModel)
        }
      }
    },
    [onProviderChange, onModelChange, selectedModel]
  )

  const handleThinkingLevelChange = useCallback(
    (value: string) => {
      onThinkingLevelChange(value as ThinkingLevel)
    },
    [onThinkingLevelChange]
  )

  const handleEffortLevelChange = useCallback(
    (value: string) => {
      onEffortLevelChange(value as EffortLevel)
    },
    [onEffortLevelChange]
  )

  const handleAfterMobileModelSelect = useCallback(() => {
    // Defer so the menu re-renders with the new model before it checks the
    // reasoning control.
    requestAnimationFrame(() => {
      mobileSettingsMenuRef.current?.openReasoningSheet()
    })
  }, [])

  const handlePullClick = useCallback(async () => {
    if (!activeWorktreePath || !worktreeId) return
    await performGitPull({
      worktreeId,
      worktreePath: activeWorktreePath,
      baseBranch,
      projectId,
      remote: baseRemote,
      onMergeConflict: onResolveConflicts,
    })
  }, [
    activeWorktreePath,
    baseBranch,
    baseRemote,
    worktreeId,
    projectId,
    onResolveConflicts,
  ])

  const handleSyncClick = useCallback(() => {
    if (!activeWorktreePath || !worktreeId) return

    // Always pull then push (explicit menu action, not badge-gated by ahead/behind).
    void pickRemoteOrRun(async remote => {
      await performGitSync({
        needsPull: true,
        needsPush: true,
        pull: {
          worktreeId,
          worktreePath: activeWorktreePath,
          baseBranch,
          projectId,
          remote: remote ?? baseRemote,
          onMergeConflict: onResolveConflicts,
        },
        prNumber,
        pushRemote: remote,
      })
    })
  }, [
    activeWorktreePath,
    baseBranch,
    baseRemote,
    worktreeId,
    projectId,
    prNumber,
    pickRemoteOrRun,
    onResolveConflicts,
  ])

  const handlePushClick = useCallback(() => {
    if (!activeWorktreePath || !worktreeId) return

    const runPush = async (remote?: string) => {
      const { setWorktreeLoading, clearWorktreeLoading } =
        useChatStore.getState()
      setWorktreeLoading(worktreeId, 'push')
      const opToast = dismissibleToast.loading('Pushing changes...')
      try {
        const result = await gitPush(
          activeWorktreePath,
          prNumber,
          remote,
          worktreeId
        )
        triggerImmediateGitPoll(worktreeId)
        if (projectId) fetchWorktreesStatus(projectId)
        if (result.permissionDenied) {
          opToast.error('Push failed', {
            duration: Infinity,
            description:
              result.output.trim() || 'The remote rejected the push.',
          })
        } else if (result.fellBack) {
          opToast.warning(
            'Could not push to PR branch, pushed to new branch instead'
          )
        } else {
          opToast.success('Changes pushed')
        }
      } catch (error) {
        opToast.error(
          `Push failed: ${error}`,
          pullAndPushToastOptions(error, {
            worktreeId,
            worktreePath: activeWorktreePath,
            projectId,
            prNumber,
            onMergeConflict: onResolveConflicts,
          })
        )
      } finally {
        clearWorktreeLoading(worktreeId)
      }
    }

    if (pushNeedsRemotePicker(prNumber)) {
      pickRemoteOrRun(runPush)
    } else {
      runPush()
    }
  }, [
    activeWorktreePath,
    worktreeId,
    projectId,
    prNumber,
    pickRemoteOrRun,
    onResolveConflicts,
  ])

  const executeRevertLastCommit = useCallback(async () => {
    if (!activeWorktreePath) return
    const revertToast = dismissibleToast.loading('Reverting last commit...')
    try {
      const result = await invoke<RevertCommitResponse>(
        'revert_last_local_commit',
        { worktreeId, worktreePath: activeWorktreePath }
      )
      triggerImmediateGitPoll(worktreeId)
      if (projectId) fetchWorktreesStatus(projectId)
      revertToast.success(`Reverted: ${result.commit_message}`)
    } catch (error) {
      revertToast.error(`Failed to revert: ${error}`)
    }
  }, [activeWorktreePath, worktreeId, projectId])

  const handleRevertLastCommit = useCallback(() => {
    if (!activeWorktreePath) return
    setRevertConfirmOpen(true)
  }, [activeWorktreePath])

  // A phone shows the last data while it reconnects; sending waits for it.
  const offline = useOfflineServerName(worktreeId) !== null
  const canSend = (hasInputValue || hasPendingAttachments) && !offline

  return (
    <>
      <RevertLastCommitDialog
        open={revertConfirmOpen}
        onOpenChange={setRevertConfirmOpen}
        onConfirm={executeRevertLastCommit}
      />

      {threadDetailsSlot &&
        createPortal(
          <ThreadDetailsButton
            worktreeId={worktreeId}
            prUrl={prUrl}
            prNumber={prNumber}
            prDisplayStatus={displayStatus}
            latestUsage={sessionLatestUsage}
            totalUsage={sessionTotalUsage}
            backend={selectedBackend}
            contexts={buildThreadContextItems({
              issues: loadedIssueContexts,
              prs: loadedPRContexts,
              discussions: loadedDiscussionContexts,
              security: loadedSecurityContexts,
              advisories: loadedAdvisoryContexts,
              linear: loadedLinearContexts,
              plane: loadedPlaneContexts,
              orbit: loadedOrbitContexts,
              sentry: loadedSentryContexts,
              saved: attachedSavedContexts,
              onViewIssue: handleViewIssue,
              onViewPR: handleViewPR,
              onViewDiscussion: handleViewDiscussion,
              onViewSecurityAlert: handleViewSecurityAlert,
              onViewAdvisory: handleViewAdvisory,
              onViewLinear: handleViewLinear,
              onViewPlane: handleViewPlane,
              onViewOrbit: handleViewOrbit,
              onViewSentry: handleViewSentry,
              onViewSavedContext: handleViewSavedContext,
            })}
            availableMcpServers={availableMcpServers}
            enabledMcpServers={enabledMcpServers}
            onOpen={checkHealth}
          />,
          threadDetailsSlot
        )}

      <div className="@container flex px-4 py-2 md:px-6">
        <div className="flex w-full min-w-0 flex-nowrap items-center overflow-x-auto whitespace-nowrap bg-transparent scrollbar-hide">
          {selectedBackend === 'devin' && (
            <DevinLocationPicker
              sessionId={activeSessionId ?? null}
              worktreeId={worktreeId}
              worktreePath={activeWorktreePath ?? null}
              isSending={isSending}
            />
          )}
          <div className={zenMode ? 'hidden' : 'contents'}>
            {onOpenMagicModal && (
              <MobileToolbarMenu
                isDisabled={false}
                worktreeId={worktreeId}
                hasOpenPr={hasOpenPr}
                hasIssueContexts={loadedIssueContexts.length > 0}
                hasSentryContexts={loadedSentryContexts.length > 0}
                hasOrbitContexts={loadedOrbitContexts.length > 0}
                hasPrContexts={loadedPRContexts.length > 0}
                hasAdvisoryContexts={loadedAdvisoryContexts.length > 0}
                onLoadContext={onLoadContext}
                onCommit={onCommit}
                onCommitAndPush={onCommitAndPush}
                onRevertLastCommit={handleRevertLastCommit}
                onOpenPr={onOpenPr}
                onReview={onReview}
                onMerge={onMerge}
                onMergePr={onMergePr}
                handleSyncClick={handleSyncClick}
                handlePullClick={handlePullClick}
                handlePushClick={handlePushClick}
              />
            )}

            <MobileSettingsMenu
              hideModelPicker={isDevinCloud}
              isDisabled={false}
              providerLocked={providerLocked}
              selectedBackend={selectedBackend}
              selectedModel={selectedModel}
              selectedProvider={selectedProvider}
              backendModelLabel={backendModelLabel}
              backendModelLabelText={backendModelLabelText}
              hasMultipleBackendModelChoices={hasMultipleBackendModelChoices}
              selectedEffortLevel={selectedEffortLevel}
              selectedThinkingLevel={selectedThinkingLevel}
              hideThinkingLevel={hideThinkingLevel || isDevinCloud}
              useAdaptiveThinking={useAdaptiveThinking}
              isCodex={isCodex}
              modelReasoning={selectedModelReasoning}
              customCliProfiles={customCliProfiles}
              customCodexProviders={customCodexProviders}
              installedBackends={installedBackends}
              sessionHasMessages={sessionHasMessages}
              onModelChange={handleModelChange}
              onBackendModelChange={onBackendModelChange}
              onOpenBackendModelPicker={() =>
                setMobileBackendModelPickerOpen(true)
              }
              handleProviderChange={handleProviderChange}
              handleEffortLevelChange={handleEffortLevelChange}
              handleThinkingLevelChange={handleThinkingLevelChange}
              sessionId={activeSessionId}
              executionMode={executionMode}
              availableExecutionModes={availableExecutionModes}
              onSetExecutionMode={onSetExecutionMode}
              ref={mobileSettingsMenuRef}
              loadedIssueContexts={loadedIssueContexts}
              loadedPRContexts={loadedPRContexts}
              loadedDiscussionContexts={loadedDiscussionContexts}
              loadedSecurityContexts={loadedSecurityContexts}
              loadedAdvisoryContexts={loadedAdvisoryContexts}
              loadedLinearContexts={loadedLinearContexts}
              loadedPlaneContexts={loadedPlaneContexts}
              loadedOrbitContexts={loadedOrbitContexts}
              loadedSentryContexts={loadedSentryContexts}
              attachedSavedContexts={attachedSavedContexts}
              handleViewIssue={handleViewIssue}
              handleViewPR={handleViewPR}
              handleViewDiscussion={handleViewDiscussion}
              handleViewSecurityAlert={handleViewSecurityAlert}
              handleViewAdvisory={handleViewAdvisory}
              handleViewLinear={handleViewLinear}
              handleViewPlane={handleViewPlane}
              handleViewOrbit={handleViewOrbit}
              handleViewSentry={handleViewSentry}
              handleViewSavedContext={handleViewSavedContext}
              availableMcpServers={availableMcpServers}
              enabledMcpServers={enabledMcpServers}
              activeMcpCount={activeMcpCount}
              onToggleMcpServer={onToggleMcpServer}
              prUrl={prUrl}
              prNumber={prNumber}
              prDisplayStatus={displayStatus}
              worktreeId={worktreeId}
              onAttach={onAttach}
              onLoadContext={onLoadContext}
              runScripts={runScripts}
              onRunCommand={onRunCommand}
              packageScripts={packageScripts}
              favoritePackageScripts={favoritePackageScripts}
              onRunPackageScript={onRunPackageScript}
              onToggleFavoritePackageScript={onToggleFavoritePackageScript}
            />

            {isMobile && !isDevinCloud && (
              <MobileBackendModelPickerSheet
                open={mobileBackendModelPickerOpen}
                onOpenChange={setMobileBackendModelPickerOpen}
                sessionHasMessages={sessionHasMessages}
                providerLocked={providerLocked}
                selectedBackend={selectedBackend}
                selectedProvider={selectedProvider}
                selectedModel={selectedModel}
                installedBackends={installedBackends}
                customCliProfiles={customCliProfiles}
                onModelChange={handleModelChange}
                onBackendModelChange={onBackendModelChange}
                onAfterModelSelect={handleAfterMobileModelSelect}
              />
            )}

            {!isMobile && (
              <ExecutionModeDropdown
                backend={selectedBackend}
                sessionId={activeSessionId}
                executionMode={executionMode}
                availableModes={availableExecutionModes}
                onSetExecutionMode={onSetExecutionMode}
                className="flex @xl:hidden shrink-0"
                align="end"
                iconOnly
                onCloseAutoFocus={focusChatInputOnClose}
              />
            )}

            <DesktopToolbarControls
              activeSessionId={activeSessionId}
              hideModelPicker={isDevinCloud}
              hasPendingQuestions={hasPendingQuestions}
              selectedBackend={selectedBackend}
              selectedModel={selectedModel}
              selectedProvider={selectedProvider}
              selectedThinkingLevel={selectedThinkingLevel}
              selectedEffortLevel={selectedEffortLevel}
              executionMode={executionMode}
              useAdaptiveThinking={useAdaptiveThinking}
              hideThinkingLevel={hideThinkingLevel || isDevinCloud}
              sessionHasMessages={sessionHasMessages}
              providerLocked={providerLocked}
              customCliProfiles={customCliProfiles}
              customCodexProviders={customCodexProviders}
              modelReasoning={selectedModelReasoning}
              prUrl={isModal ? undefined : prUrl}
              prNumber={prNumber}
              displayStatus={displayStatus}
              activeWorktreePath={activeWorktreePath}
              worktreeId={worktreeId}
              availableMcpServers={availableMcpServers}
              enabledMcpServers={enabledMcpServers}
              isHealthChecking={isHealthChecking}
              mcpStatuses={mcpStatuses}
              loadedIssueContexts={loadedIssueContexts}
              loadedPRContexts={loadedPRContexts}
              loadedDiscussionContexts={loadedDiscussionContexts}
              loadedSecurityContexts={loadedSecurityContexts}
              loadedAdvisoryContexts={loadedAdvisoryContexts}
              loadedLinearContexts={loadedLinearContexts}
              loadedPlaneContexts={loadedPlaneContexts}
              loadedOrbitContexts={loadedOrbitContexts}
              loadedSentryContexts={loadedSentryContexts}
              attachedSavedContexts={attachedSavedContexts}
              mcpDropdownOpen={mcpDropdownOpen}
              onMcpDropdownOpenChange={handleMcpDropdownOpenChange}
              onOpenMagicModal={onOpenMagicModal}
              onOpenProjectSettings={onOpenProjectSettings}
              onLoadContext={onLoadContext}
              onAttach={onAttach}
              installedBackends={installedBackends}
              onSetExecutionMode={onSetExecutionMode}
              availableExecutionModes={availableExecutionModes}
              onToggleMcpServer={onToggleMcpServer}
              handleModelChange={handleModelChange}
              handleBackendModelChange={onBackendModelChange}
              handleProviderChange={handleProviderChange}
              handleThinkingLevelChange={handleThinkingLevelChange}
              handleEffortLevelChange={handleEffortLevelChange}
              handleViewIssue={handleViewIssue}
              handleViewPR={handleViewPR}
              handleViewDiscussion={handleViewDiscussion}
              handleViewSecurityAlert={handleViewSecurityAlert}
              handleViewAdvisory={handleViewAdvisory}
              handleViewLinear={handleViewLinear}
              handleViewPlane={handleViewPlane}
              handleViewOrbit={handleViewOrbit}
              handleViewSentry={handleViewSentry}
              handleViewSavedContext={handleViewSavedContext}
            />
          </div>

          <div className="ml-auto shrink-0 py-1 pl-2">
            <SendCancelButton
              isSending={isSending}
              canSend={canSend}
              willSteer={willSteer}
              actionWithModifier={actionWithModifier}
              canSteer={canSteer}
              queuedMessageCount={queuedMessageCount}
              onCancel={onCancel}
              onSteer={onSteer}
              onQueue={onQueue}
            />
          </div>
        </div>

        <ContextViewerDialog
          viewingContext={viewingContext}
          onClose={() => setViewingContext(null)}
        />
      </div>
    </>
  )
})
