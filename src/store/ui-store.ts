import { create } from 'zustand'
import { devtools } from 'zustand/middleware'
import type { CliBackend } from '@/types/preferences'
import type { IssueContext } from '@/types/github'
import type { CliType } from '@/lib/cli-update'
import type { GitRepoOwner } from '@/services/git-status'
import { mergeSeenFailedWorkflowRunIds } from '@/components/shared/workflow-run-utils'
import { isMobileViewport } from '@/lib/viewport'

export interface InvestigationOverride {
  backend?: CliBackend
  model?: string
  provider?: string | null
  forceNewSession?: boolean
  /** Queue the investigation into this existing session */
  sessionId?: string
  prompt?: string
  promptTemplate?: string
  issueContext?: IssueContext
  /** true: select and open the session. false: run it in the background. */
  openSession?: boolean
}

export type PreferencePane =
  | 'general'
  | 'claude'
  | 'codex'
  | 'opencode'
  | 'cursor'
  | 'pi'
  | 'commandcode'
  | 'grok'
  | 'kimi'
  | 'devin'
  | 'antigravity'
  | 'muse'
  | 'kiro'
  | 'copilot'
  | 'github'
  | 'coderabbit'
  | 'appearance'
  | 'keybindings'
  | 'terminal'
  | 'magic-prompts'
  | 'mcp-servers'
  | 'usage'
  | 'integrations'
  | 'web-access'
  | 'opinionated'

export type OnboardingStartStep = 'claude' | 'gh' | null

export type WorktreePrimarySurface = 'chat' | 'terminal'
export type NewSessionModeOrigin = 'chat' | 'modal' | 'canvas'
export type NewSessionModeIntent = 'picker' | 'default'

export interface NewSessionModeTarget {
  worktreeId: string
  worktreePath: string
  origin: NewSessionModeOrigin
  intent?: NewSessionModeIntent
}

export type CliUpdateModalType =
  | 'claude'
  | 'gh'
  | 'glab'
  | 'tea'
  | 'codex'
  | 'opencode'
  | 'pi'
  | 'coderabbit'
  | 'commandcode'
  | 'grok'
  | 'kimi'
  | 'devin'
  | null

export interface PendingCliUpdate {
  type: CliType
  currentVersion: string
  latestVersion: string
  cliSource?: 'jean' | 'path'
  cliPath?: string | null
  packageManager?: string | null
}

/** Sticky host update offer for a remote Jean server. */
export interface PendingServerUpdate {
  latestVersion: string
  currentVersion: string
  canUpdate: boolean
  reason?: string | null
  /** 'desktop' when the remote host is the Jean desktop app. */
  channel?: 'server' | 'desktop'
}

/** `pendingServerUpdates` key for the server a Web Access page talks to.
 * Native shells (desktop and phone) key each remote server by its id. */
export const ACTIVE_SERVER_UPDATE_KEY = ''

export type CliLoginModalType =
  | 'claude'
  | 'gh'
  | 'glab'
  | 'tea'
  | 'codex'
  | 'opencode'
  | 'cursor'
  | 'pi'
  | 'commandcode'
  | 'grok'
  | 'kimi'
  | 'devin'
  | 'antigravity'
  | 'muse'
  | 'kiro'
  | 'copilot'
  | 'coderabbit'
  | null

export interface McpLoginContext {
  serverName: string
  worktreePath: string
  /** Owner of the backend CLI and terminal, not the viewing client. */
  serverId?: string
}

export interface MinimizedCliUpdate {
  type: Exclude<CliLoginModalType, null>
  name: string
  /** Jean instance the update runs on, e.g. "Local" or "Remote: devbox". */
  target: string
  kind: 'reinstall' | 'terminal'
  progress: number | null
}

/** `github` shows the item in `useGitHubItemPanelStore` */
export type RightPanelTab = 'files' | 'terminal' | 'browser' | 'github'

interface UIState {
  leftSidebarVisible: boolean
  leftSidebarSize: number // Width in pixels, persisted across sessions
  /** Right panel visibility (tabs: files, terminal, browser, github) */
  fileBrowserVisible: boolean
  /** Tab shown in the right panel */
  rightPanelTab: RightPanelTab
  /** Tabs open in the right panel, in display order */
  rightPanelOpenTabs: RightPanelTab[]
  /** The panel was last opened on a requested tab (shortcut, Add tab menu),
   * not by a plain toggle. RightPanel then keeps that tab on mount. */
  rightPanelOpenedOnTab: boolean
  /** Worktree whose package scripts modal is open (scripts shortcut) */
  scriptsModalWorktreeId: string | null
  /** File browser width in pixels, persisted across sessions */
  fileBrowserSize: number
  /** Absolute path of file open in the global FileContentModal (null = closed) */
  viewingFilePath: string | null
  rightSidebarVisible: boolean
  commandPaletteOpen: boolean
  preferencesOpen: boolean
  preferencesPane: PreferencePane | null
  /** Settings search entry to scroll to when the dialog opens */
  preferencesJumpEntryId: string | null
  commitModalOpen: boolean
  onboardingOpen: boolean
  onboardingDismissed: boolean
  onboardingManuallyTriggered: boolean
  onboardingStartStep: OnboardingStartStep
  openInModalOpen: boolean
  remotePickerOpen: boolean
  remotePickerRepoPath: string | null
  remotePickerOwner: GitRepoOwner | null
  loadContextModalOpen: boolean
  linkedProjectsModalOpen: boolean
  magicModalOpen: boolean
  resolveConflictsDialogOpen: boolean
  newWorktreeModalOpen: boolean
  /** Draft composer that starts a new worktree from a first prompt (native only). */
  worktreeDraft: { projectId: string } | null
  newWorktreeModalDefaultTab:
    | 'quick'
    | 'issues'
    | 'prs'
    | 'security'
    | 'branches'
    | 'linear'
    | 'sentry'
    | null
  releaseNotesModalOpen: boolean
  updatePrModalOpen: boolean
  reviewCommentsModalOpen: boolean
  workflowRunsModalOpen: boolean
  workflowRunsModalProjectId: string | null
  workflowRunsModalProjectPath: string | null
  workflowRunsModalBranch: string | null
  /**
   * GitHub Actions run database IDs already viewed by the user.
   * Failed-workflow badges only count IDs not in this list.
   */
  seenFailedWorkflowRunIds: number[]
  cliUpdateModalOpen: boolean
  cliUpdateModalType: CliUpdateModalType
  /** Server the install/update modal acts on; null is the local machine. */
  cliUpdateModalServerId: string | null
  cliLoginModalOpen: boolean
  cliLoginModalType: CliLoginModalType
  cliLoginModalCommand: string | null
  cliLoginModalCommandArgs: string[] | null
  cliLoginModalAction: 'login' | 'update' | 'install'
  cliLoginModalMcpContext: McpLoginContext | null
  /** Jean server that runs the login terminal. Unset: the local instance. */
  cliLoginModalServerId: string | null
  /** Active CLI update hidden from its modal while the process keeps running. */
  minimizedCliUpdate: MinimizedCliUpdate | null
  /** Worktree IDs that should auto-trigger investigate-issue when created */
  autoInvestigateWorktreeIds: Set<string>
  /** Worktree IDs that should auto-trigger investigate-pr when created */
  autoInvestigatePRWorktreeIds: Set<string>
  /** Worktree IDs that should auto-trigger investigate-security-alert when created */
  autoInvestigateSecurityAlertWorktreeIds: Set<string>
  /** Worktree IDs that should auto-trigger investigate-advisory when created */
  autoInvestigateAdvisoryWorktreeIds: Set<string>
  /** Worktree IDs that should auto-trigger investigate-linear-issue when created */
  autoInvestigateLinearIssueWorktreeIds: Set<string>
  /** Worktree IDs that should auto-trigger Sentry issue investigation */
  autoInvestigateSentryIssueWorktreeIds: Set<string>
  /** Worktree IDs that should auto-trigger Orbit task investigation */
  autoInvestigateOrbitTaskWorktreeIds: Set<string>
  autoInvestigateOverrides: Record<string, InvestigationOverride>
  /** Counter for background worktree creations (CMD+Click) — skip auto-navigation */
  pendingBackgroundCreations: number
  /** Worktree IDs that should auto-open first session modal when canvas mounts */
  autoOpenSessionWorktreeIds: Set<string>
  /** Specific session ID to auto-open per worktree (overrides first-session default) */
  pendingAutoOpenSessionIds: Record<string, string>
  /** Whether a session chat modal is open (for magic command keybinding checks) */
  sessionChatModalOpen: boolean
  /** Which worktree the session chat modal is for (for magic command worktree resolution) */
  sessionChatModalWorktreeId: string | null
  /** Per-session primary surface shown inside the chat bounds */
  sessionPrimarySurface: Record<string, WorktreePrimarySurface>
  /** Terminal instance ID owned by a terminal session */
  sessionTerminalIds: Record<string, string>
  /** New session mode picker target; null means closed */
  newSessionModeTarget: NewSessionModeTarget | null
  /** Whether a git diff modal is open (blocks execute_run keybinding) */
  gitDiffModalOpen: boolean
  /** File paths selected for commit in GitDiffModal (uncommitted tab only) */
  gitDiffSelectedFiles: Set<string>
  /** Git diff modal sidebar file list view mode (persisted across sessions) */
  gitDiffViewMode: 'list' | 'tree'
  /** Whether a plan dialog is open (blocks canvas approve keybindings) */
  planDialogOpen: boolean
  /** Whether the context viewer dialog is open (blocks SessionChatModal ESC close) */
  contextViewerOpen: boolean
  /** Whether the feature tour dialog is open */
  featureTourOpen: boolean
  /** Whether the one-time Jean MCP introduction dialog is open */
  jeanMcpIntroOpen: boolean
  /** Whether the MCP servers overview dialog is open */
  mcpServersModalOpen: boolean
  /** Whether UI state has been restored from persisted storage */
  uiStateInitialized: boolean
  /** Pending app update that user skipped — shown as indicator in title bar */
  pendingUpdateVersion: string | null
  /** When non-null, shows the update available modal */
  updateModalVersion: string | null
  /** Release notes (markdown) from the update manifest, shown in the update modal */
  updateModalNotes: string | null
  /** The app cannot update itself (deb/rpm install): the modal links to the download page */
  updateModalManual: boolean
  /**
   * App update package installed but not applied yet — title bar shows Restart.
   * Prevents re-download loops while the old binary is still running (#507).
   */
  updateReadyVersion: string | null
  /** True while downloadAndInstall is in progress */
  isUpdateInstalling: boolean
  /**
   * Pending host updates of remote servers, by server id
   * (`ACTIVE_SERVER_UPDATE_KEY` in Web Access). Sticky so dismissing the
   * toast does not lose the offer.
   */
  pendingServerUpdates: Record<string, PendingServerUpdate>
  /** CLI updates detected — shown as badge+popover in title bar */
  availableCliUpdates: PendingCliUpdate[]
  toggleLeftSidebar: () => void
  setLeftSidebarVisible: (visible: boolean) => void
  setLeftSidebarSize: (size: number) => void
  leftSidebarSwipe: {
    isDragging: boolean
    dragOffset: number
    dragTransition: string
  }
  setLeftSidebarSwipe: (swipe: UIState['leftSidebarSwipe']) => void
  toggleFileBrowser: () => void
  setFileBrowserVisible: (visible: boolean) => void
  /** Open or close the package scripts modal for a worktree */
  setScriptsModalWorktreeId: (worktreeId: string | null) => void
  /** Show the right panel on this tab */
  openRightPanelTab: (tab: RightPanelTab) => void
  /** Remove a tab; hides the panel when it was the last one */
  closeRightPanelTab: (tab: RightPanelTab) => void
  setFileBrowserSize: (size: number) => void
  setViewingFilePath: (path: string | null) => void
  toggleRightSidebar: () => void
  setRightSidebarVisible: (visible: boolean) => void
  toggleCommandPalette: () => void
  setCommandPaletteOpen: (open: boolean) => void
  togglePreferences: () => void
  setPreferencesOpen: (open: boolean) => void
  openPreferencesPane: (pane: PreferencePane) => void
  openPreferencesEntry: (entryId: string | null) => void
  setCommitModalOpen: (open: boolean) => void
  setOnboardingOpen: (open: boolean) => void
  setOnboardingManuallyTriggered: (triggered: boolean) => void
  setOnboardingStartStep: (step: OnboardingStartStep) => void
  setOpenInModalOpen: (open: boolean) => void
  openRemotePicker: (
    repoPath: string,
    owner: GitRepoOwner,
    callback: (remote: string) => void
  ) => void
  closeRemotePicker: () => void
  setLoadContextModalOpen: (open: boolean) => void
  setLinkedProjectsModalOpen: (open: boolean) => void
  setMagicModalOpen: (open: boolean) => void
  setResolveConflictsDialogOpen: (open: boolean) => void
  setNewWorktreeModalOpen: (open: boolean) => void
  openWorktreeDraft: (projectId: string) => void
  closeWorktreeDraft: () => void
  setNewWorktreeModalDefaultTab: (
    tab:
      | 'quick'
      | 'issues'
      | 'prs'
      | 'security'
      | 'branches'
      | 'linear'
      | 'sentry'
      | null
  ) => void
  setReleaseNotesModalOpen: (open: boolean) => void
  setUpdatePrModalOpen: (open: boolean) => void
  setReviewCommentsModalOpen: (open: boolean) => void
  setWorkflowRunsModalOpen: (
    open: boolean,
    target?: { projectId: string; projectPath: string; branch?: string | null }
  ) => void
  markFailedWorkflowRunsSeen: (runIds: number[]) => void
  setSeenFailedWorkflowRunIds: (runIds: number[]) => void
  openCliUpdateModal: (
    type: Exclude<CliUpdateModalType, null>,
    serverId?: string
  ) => void
  closeCliUpdateModal: () => void
  openCliLoginModal: (
    type: Exclude<CliLoginModalType, null>,
    command: string,
    commandArgs?: string[],
    action?: 'login' | 'update' | 'install',
    mcpContext?: McpLoginContext,
    serverId?: string
  ) => void
  closeCliLoginModal: () => void
  setMinimizedCliUpdate: (update: MinimizedCliUpdate | null) => void
  updateMinimizedCliUpdateProgress: (progress: number) => void
  restoreMinimizedCliUpdate: () => void
  incrementPendingBackgroundCreations: () => void
  consumePendingBackgroundCreation: () => boolean
  markWorktreeForAutoInvestigate: (
    worktreeId: string,
    override?: InvestigationOverride
  ) => void
  consumeAutoInvestigate: (worktreeId: string) => boolean
  markWorktreeForAutoInvestigatePR: (
    worktreeId: string,
    override?: InvestigationOverride
  ) => void
  consumeAutoInvestigatePR: (worktreeId: string) => boolean
  markWorktreeForAutoInvestigateSecurityAlert: (worktreeId: string) => void
  consumeAutoInvestigateSecurityAlert: (worktreeId: string) => boolean
  markWorktreeForAutoInvestigateAdvisory: (worktreeId: string) => void
  consumeAutoInvestigateAdvisory: (worktreeId: string) => boolean
  markWorktreeForAutoInvestigateLinearIssue: (worktreeId: string) => void
  consumeAutoInvestigateLinearIssue: (worktreeId: string) => boolean
  markWorktreeForAutoInvestigateSentryIssue: (worktreeId: string) => void
  consumeAutoInvestigateSentryIssue: (worktreeId: string) => boolean
  markWorktreeForAutoInvestigateOrbitTask: (worktreeId: string) => void
  consumeAutoInvestigateOrbitTask: (worktreeId: string) => boolean
  markWorktreeForAutoOpenSession: (
    worktreeId: string,
    sessionId?: string
  ) => void
  consumeAutoOpenSession: (worktreeId: string) => {
    shouldOpen: boolean
    sessionId?: string
  }
  setSessionChatModalOpen: (open: boolean, worktreeId?: string | null) => void
  setSessionPrimarySurface: (
    sessionId: string,
    surface: WorktreePrimarySurface
  ) => void
  setSessionTerminalId: (sessionId: string, terminalId: string) => void
  clearSessionTerminalSurface: (sessionId: string) => string | undefined
  clearWorktreeState: (
    worktreeId: string,
    sessionIds?: readonly string[]
  ) => void
  openNewSessionModeModal: (target: NewSessionModeTarget) => void
  closeNewSessionModeModal: () => void
  setGitDiffModalOpen: (open: boolean) => void
  toggleGitDiffSelectedFile: (filePath: string) => void
  clearGitDiffSelectedFiles: () => void
  setGitDiffViewMode: (mode: 'list' | 'tree') => void
  setPlanDialogOpen: (open: boolean) => void
  setContextViewerOpen: (open: boolean) => void
  setFeatureTourOpen: (open: boolean) => void
  setJeanMcpIntroOpen: (open: boolean) => void
  setMcpServersModalOpen: (open: boolean) => void
  setUIStateInitialized: (initialized: boolean) => void
  setPendingUpdateVersion: (version: string | null) => void
  setUpdateModalVersion: (
    version: string | null,
    notes?: string | null,
    manual?: boolean
  ) => void
  setUpdateReadyVersion: (version: string | null) => void
  setIsUpdateInstalling: (installing: boolean) => void
  setPendingServerUpdate: (
    serverKey: string,
    update: PendingServerUpdate | null
  ) => void
  setAvailableCliUpdates: (updates: PendingCliUpdate[]) => void
  dismissCliUpdateNotice: (type: PendingCliUpdate['type']) => void
  chatSearchOpen: boolean
  setChatSearchOpen: (open: boolean) => void
  /**
   * Zen mode: full-screen the active session chat.
   * Hides session tabs, modal action chrome, and sidebars.
   */
  zenMode: boolean
  toggleZenMode: () => void
  setZenMode: (enabled: boolean) => void
}

/** Snapshot of chrome visibility restored when leaving zen mode. */
let zenModeChromeSnapshot: {
  leftSidebarVisible: boolean
  fileBrowserVisible: boolean
} | null = null

// Store callback outside Zustand state to avoid serialization issues with
// devtools and deep-comparison utilities (functions are not serializable).
let _remotePickerCallback: ((remote: string) => void) | null = null

export function getRemotePickerCallback() {
  return _remotePickerCallback
}

/**
 * The mobile left sidebar sheet (z-80) stacks above dialogs and modals, so
 * any surface opening while it is shown must close it first.
 */
function mustCloseMobileSidebar(state: UIState): boolean {
  return state.leftSidebarVisible && isMobileViewport()
}

/** Close the mobile left sidebar before opening a dialog it would cover. */
export function closeLeftSidebarOnMobile() {
  if (isMobileViewport()) {
    useUIStore.getState().setLeftSidebarVisible(false)
  }
}

export const useUIStore = create<UIState>()(
  devtools(
    (set, get) => ({
      leftSidebarVisible: false,
      leftSidebarSize: 250, // Default width in pixels
      leftSidebarSwipe: {
        isDragging: false,
        dragOffset: 0,
        dragTransition: '',
      },
      fileBrowserVisible: false,
      rightPanelTab: 'files',
      rightPanelOpenTabs: ['files'],
      rightPanelOpenedOnTab: false,
      scriptsModalWorktreeId: null,
      fileBrowserSize: 400,
      viewingFilePath: null,
      rightSidebarVisible: false,
      commandPaletteOpen: false,
      preferencesOpen: false,
      preferencesPane: null,
      preferencesJumpEntryId: null,
      commitModalOpen: false,
      onboardingOpen: false,
      onboardingDismissed: false,
      onboardingManuallyTriggered: false,
      onboardingStartStep: null,
      openInModalOpen: false,
      remotePickerOpen: false,
      remotePickerRepoPath: null,
      remotePickerOwner: null,
      loadContextModalOpen: false,
      linkedProjectsModalOpen: false,
      magicModalOpen: false,
      resolveConflictsDialogOpen: false,
      newWorktreeModalOpen: false,
      worktreeDraft: null,
      newWorktreeModalDefaultTab: null,
      releaseNotesModalOpen: false,
      updatePrModalOpen: false,
      reviewCommentsModalOpen: false,
      workflowRunsModalOpen: false,
      workflowRunsModalProjectId: null,
      workflowRunsModalProjectPath: null,
      workflowRunsModalBranch: null,
      seenFailedWorkflowRunIds: [],
      cliUpdateModalOpen: false,
      cliUpdateModalType: null,
      cliUpdateModalServerId: null,
      cliLoginModalOpen: false,
      cliLoginModalType: null,
      cliLoginModalCommand: null,
      cliLoginModalCommandArgs: null,
      cliLoginModalAction: 'login',
      cliLoginModalMcpContext: null,
      cliLoginModalServerId: null,
      minimizedCliUpdate: null,
      autoInvestigateWorktreeIds: new Set(),
      autoInvestigatePRWorktreeIds: new Set(),
      autoInvestigateSecurityAlertWorktreeIds: new Set(),
      autoInvestigateAdvisoryWorktreeIds: new Set(),
      autoInvestigateLinearIssueWorktreeIds: new Set(),
      autoInvestigateSentryIssueWorktreeIds: new Set(),
      autoInvestigateOrbitTaskWorktreeIds: new Set(),
      autoInvestigateOverrides: {},
      pendingBackgroundCreations: 0,
      autoOpenSessionWorktreeIds: new Set(),
      pendingAutoOpenSessionIds: {},
      sessionChatModalOpen: false,
      sessionChatModalWorktreeId: null,
      sessionPrimarySurface: {},
      sessionTerminalIds: {},
      newSessionModeTarget: null,
      gitDiffModalOpen: false,
      gitDiffSelectedFiles: new Set<string>(),
      gitDiffViewMode: 'list',
      planDialogOpen: false,
      contextViewerOpen: false,
      featureTourOpen: false,
      jeanMcpIntroOpen: false,
      mcpServersModalOpen: false,
      uiStateInitialized: false,
      pendingUpdateVersion: null,
      updateModalVersion: null,
      updateModalNotes: null,
      updateModalManual: false,
      updateReadyVersion: null,
      isUpdateInstalling: false,
      pendingServerUpdates: {},
      availableCliUpdates: [],
      chatSearchOpen: false,
      zenMode: false,
      toggleZenMode: () => {
        const { zenMode } = get()
        get().setZenMode(!zenMode)
      },
      setZenMode: enabled =>
        set(
          state => {
            if (state.zenMode === enabled) return state
            if (enabled) {
              zenModeChromeSnapshot = {
                leftSidebarVisible: state.leftSidebarVisible,
                fileBrowserVisible: state.fileBrowserVisible,
              }
              return {
                zenMode: true,
                leftSidebarVisible: false,
                fileBrowserVisible: false,
              }
            }
            const snap = zenModeChromeSnapshot
            zenModeChromeSnapshot = null
            return {
              zenMode: false,
              ...(snap
                ? {
                    leftSidebarVisible: snap.leftSidebarVisible,
                    fileBrowserVisible: snap.fileBrowserVisible,
                  }
                : {}),
            }
          },
          undefined,
          'setZenMode'
        ),
      toggleLeftSidebar: () =>
        set(
          state => ({ leftSidebarVisible: !state.leftSidebarVisible }),
          undefined,
          'toggleLeftSidebar'
        ),

      setLeftSidebarVisible: visible =>
        set(
          state =>
            state.leftSidebarVisible === visible
              ? state
              : { leftSidebarVisible: visible },
          undefined,
          'setLeftSidebarVisible'
        ),

      toggleRightSidebar: () =>
        set(
          state => ({ rightSidebarVisible: !state.rightSidebarVisible }),
          undefined,
          'toggleRightSidebar'
        ),

      setLeftSidebarSize: size =>
        set(
          state =>
            state.leftSidebarSize === size ? state : { leftSidebarSize: size },
          undefined,
          'setLeftSidebarSize'
        ),

      setLeftSidebarSwipe: swipe =>
        set(
          state =>
            state.leftSidebarSwipe.isDragging === swipe.isDragging &&
            state.leftSidebarSwipe.dragOffset === swipe.dragOffset &&
            state.leftSidebarSwipe.dragTransition === swipe.dragTransition
              ? state
              : { leftSidebarSwipe: swipe },
          undefined,
          'setLeftSidebarSwipe'
        ),

      toggleFileBrowser: () =>
        set(
          state => ({
            fileBrowserVisible: !state.fileBrowserVisible,
            rightPanelOpenedOnTab: false,
          }),
          undefined,
          'toggleFileBrowser'
        ),

      setFileBrowserVisible: visible =>
        set(
          state =>
            state.fileBrowserVisible === visible
              ? state
              : { fileBrowserVisible: visible, rightPanelOpenedOnTab: false },
          undefined,
          'setFileBrowserVisible'
        ),

      setScriptsModalWorktreeId: worktreeId =>
        set(
          state =>
            state.scriptsModalWorktreeId === worktreeId
              ? state
              : { scriptsModalWorktreeId: worktreeId },
          undefined,
          'setScriptsModalWorktreeId'
        ),

      openRightPanelTab: tab =>
        set(
          state => {
            const isOpen = state.rightPanelOpenTabs.includes(tab)
            if (
              isOpen &&
              state.fileBrowserVisible &&
              state.rightPanelTab === tab
            ) {
              return state
            }
            return {
              fileBrowserVisible: true,
              rightPanelOpenedOnTab:
                state.rightPanelOpenedOnTab || !state.fileBrowserVisible,
              rightPanelTab: tab,
              rightPanelOpenTabs: isOpen
                ? state.rightPanelOpenTabs
                : [...state.rightPanelOpenTabs, tab],
            }
          },
          undefined,
          'openRightPanelTab'
        ),

      closeRightPanelTab: tab =>
        set(
          state => {
            const index = state.rightPanelOpenTabs.indexOf(tab)
            if (index === -1) return state
            const rightPanelOpenTabs = state.rightPanelOpenTabs.filter(
              t => t !== tab
            )
            if (rightPanelOpenTabs.length === 0) {
              return { rightPanelOpenTabs, fileBrowserVisible: false }
            }
            if (state.rightPanelTab !== tab) return { rightPanelOpenTabs }
            // Select the neighbor that took the closed tab's place
            const next =
              rightPanelOpenTabs[Math.min(index, rightPanelOpenTabs.length - 1)]
            return { rightPanelOpenTabs, rightPanelTab: next ?? 'files' }
          },
          undefined,
          'closeRightPanelTab'
        ),

      setFileBrowserSize: size =>
        set(
          state =>
            state.fileBrowserSize === size ? state : { fileBrowserSize: size },
          undefined,
          'setFileBrowserSize'
        ),
      setViewingFilePath: path =>
        set(
          state =>
            state.viewingFilePath === path ? state : { viewingFilePath: path },
          undefined,
          'setViewingFilePath'
        ),

      setRightSidebarVisible: visible =>
        set(
          state =>
            state.rightSidebarVisible === visible
              ? state
              : { rightSidebarVisible: visible },
          undefined,
          'setRightSidebarVisible'
        ),

      toggleCommandPalette: () =>
        set(
          state => ({ commandPaletteOpen: !state.commandPaletteOpen }),
          undefined,
          'toggleCommandPalette'
        ),

      setCommandPaletteOpen: open =>
        set(
          state =>
            state.commandPaletteOpen === open
              ? state
              : { commandPaletteOpen: open },
          undefined,
          'setCommandPaletteOpen'
        ),

      togglePreferences: () =>
        set(
          state => ({
            preferencesOpen: !state.preferencesOpen,
            ...(!state.preferencesOpen && mustCloseMobileSidebar(state)
              ? { leftSidebarVisible: false }
              : {}),
          }),
          undefined,
          'togglePreferences'
        ),

      setPreferencesOpen: open =>
        set(
          state => {
            const closeSidebar = open && mustCloseMobileSidebar(state)
            if (
              state.preferencesOpen === open &&
              state.preferencesPane === null &&
              !closeSidebar
            ) {
              return state
            }
            return {
              preferencesOpen: open,
              preferencesPane: null,
              ...(closeSidebar ? { leftSidebarVisible: false } : {}),
            }
          },
          undefined,
          'setPreferencesOpen'
        ),

      openPreferencesPane: pane =>
        set(
          state => {
            const closeSidebar = mustCloseMobileSidebar(state)
            if (
              state.preferencesOpen &&
              state.preferencesPane === pane &&
              !closeSidebar
            ) {
              return state
            }
            return {
              preferencesOpen: true,
              preferencesPane: pane,
              ...(closeSidebar ? { leftSidebarVisible: false } : {}),
            }
          },
          undefined,
          'openPreferencesPane'
        ),

      openPreferencesEntry: entryId =>
        set(
          state =>
            entryId === null
              ? state.preferencesJumpEntryId === null
                ? state
                : { preferencesJumpEntryId: null }
              : {
                  preferencesOpen: true,
                  preferencesPane: null,
                  preferencesJumpEntryId: entryId,
                  ...(mustCloseMobileSidebar(state)
                    ? { leftSidebarVisible: false }
                    : {}),
                },
          undefined,
          'openPreferencesEntry'
        ),

      setCommitModalOpen: open =>
        set(
          state =>
            state.commitModalOpen === open ? state : { commitModalOpen: open },
          undefined,
          'setCommitModalOpen'
        ),

      setOnboardingOpen: open =>
        set(
          state =>
            state.onboardingOpen === open ? state : { onboardingOpen: open },
          undefined,
          'setOnboardingOpen'
        ),

      setOnboardingManuallyTriggered: triggered =>
        set(
          state =>
            state.onboardingManuallyTriggered === triggered
              ? state
              : { onboardingManuallyTriggered: triggered },
          undefined,
          'setOnboardingManuallyTriggered'
        ),

      setOnboardingStartStep: step =>
        set(
          state =>
            state.onboardingStartStep === step
              ? state
              : { onboardingStartStep: step },
          undefined,
          'setOnboardingStartStep'
        ),

      setOpenInModalOpen: open =>
        set(
          state =>
            state.openInModalOpen === open ? state : { openInModalOpen: open },
          undefined,
          'setOpenInModalOpen'
        ),

      openRemotePicker: (repoPath, owner, callback) => {
        _remotePickerCallback = callback
        set(
          {
            remotePickerOpen: true,
            remotePickerRepoPath: repoPath,
            remotePickerOwner: owner,
          },
          undefined,
          'openRemotePicker'
        )
      },

      closeRemotePicker: () => {
        _remotePickerCallback = null
        set(
          {
            remotePickerOpen: false,
            remotePickerRepoPath: null,
            remotePickerOwner: null,
          },
          undefined,
          'closeRemotePicker'
        )
      },

      setLoadContextModalOpen: open =>
        set(
          state =>
            state.loadContextModalOpen === open
              ? state
              : { loadContextModalOpen: open },
          undefined,
          'setLoadContextModalOpen'
        ),
      setLinkedProjectsModalOpen: open =>
        set(
          state =>
            state.linkedProjectsModalOpen === open
              ? state
              : { linkedProjectsModalOpen: open },
          undefined,
          'setLinkedProjectsModalOpen'
        ),

      setMagicModalOpen: open =>
        set(
          state =>
            state.magicModalOpen === open ? state : { magicModalOpen: open },
          undefined,
          'setMagicModalOpen'
        ),

      setResolveConflictsDialogOpen: open =>
        set(
          { resolveConflictsDialogOpen: open },
          undefined,
          'setResolveConflictsDialogOpen'
        ),

      setNewWorktreeModalOpen: open =>
        set(
          state => ({
            newWorktreeModalOpen: open,
            ...(open ? {} : { newWorktreeModalDefaultTab: null }),
            ...(open && mustCloseMobileSidebar(state)
              ? { leftSidebarVisible: false }
              : {}),
          }),
          undefined,
          'setNewWorktreeModalOpen'
        ),

      openWorktreeDraft: projectId =>
        set(
          state =>
            state.worktreeDraft?.projectId === projectId
              ? state
              : { worktreeDraft: { projectId } },
          undefined,
          'openWorktreeDraft'
        ),

      closeWorktreeDraft: () =>
        set(
          state => (state.worktreeDraft ? { worktreeDraft: null } : state),
          undefined,
          'closeWorktreeDraft'
        ),

      setNewWorktreeModalDefaultTab: tab =>
        set(
          { newWorktreeModalDefaultTab: tab },
          undefined,
          'setNewWorktreeModalDefaultTab'
        ),

      setReleaseNotesModalOpen: open =>
        set(
          state =>
            state.releaseNotesModalOpen === open
              ? state
              : { releaseNotesModalOpen: open },
          undefined,
          'setReleaseNotesModalOpen'
        ),

      setUpdatePrModalOpen: open =>
        set(
          state =>
            state.updatePrModalOpen === open
              ? state
              : { updatePrModalOpen: open },
          undefined,
          'setUpdatePrModalOpen'
        ),
      setReviewCommentsModalOpen: open =>
        set(
          { reviewCommentsModalOpen: open },
          undefined,
          'setReviewCommentsModalOpen'
        ),

      setWorkflowRunsModalOpen: (open, target) =>
        set(
          {
            workflowRunsModalOpen: open,
            workflowRunsModalProjectId: open
              ? (target?.projectId ?? null)
              : null,
            workflowRunsModalProjectPath: open
              ? (target?.projectPath ?? null)
              : null,
            workflowRunsModalBranch: open ? (target?.branch ?? null) : null,
          },
          undefined,
          'setWorkflowRunsModalOpen'
        ),

      markFailedWorkflowRunsSeen: runIds =>
        set(
          state => {
            if (runIds.length === 0) return state
            const next = mergeSeenFailedWorkflowRunIds(
              state.seenFailedWorkflowRunIds,
              runIds
            )
            if (next === state.seenFailedWorkflowRunIds) return state
            return { seenFailedWorkflowRunIds: next }
          },
          undefined,
          'markFailedWorkflowRunsSeen'
        ),

      setSeenFailedWorkflowRunIds: runIds =>
        set(
          state =>
            state.seenFailedWorkflowRunIds === runIds
              ? state
              : { seenFailedWorkflowRunIds: runIds },
          undefined,
          'setSeenFailedWorkflowRunIds'
        ),

      openCliUpdateModal: (type, serverId) =>
        set(
          {
            cliUpdateModalOpen: true,
            cliUpdateModalType: type,
            cliUpdateModalServerId: serverId ?? null,
            minimizedCliUpdate: null,
          },
          undefined,
          'openCliUpdateModal'
        ),

      closeCliUpdateModal: () =>
        set(
          {
            cliUpdateModalOpen: false,
            cliUpdateModalType: null,
            cliUpdateModalServerId: null,
            minimizedCliUpdate: null,
          },
          undefined,
          'closeCliUpdateModal'
        ),

      openCliLoginModal: (
        type,
        command,
        commandArgs,
        action,
        mcpContext,
        serverId
      ) =>
        set(
          {
            cliLoginModalOpen: true,
            cliLoginModalType: type,
            cliLoginModalCommand: command,
            cliLoginModalCommandArgs: commandArgs ?? null,
            cliLoginModalAction: action ?? 'login',
            cliLoginModalMcpContext: mcpContext ?? null,
            cliLoginModalServerId: serverId ?? null,
            minimizedCliUpdate: null,
          },
          undefined,
          'openCliLoginModal'
        ),

      closeCliLoginModal: () =>
        set(
          {
            cliLoginModalOpen: false,
            cliLoginModalType: null,
            cliLoginModalCommand: null,
            cliLoginModalCommandArgs: null,
            cliLoginModalAction: 'login',
            cliLoginModalMcpContext: null,
            cliLoginModalServerId: null,
            minimizedCliUpdate: null,
          },
          undefined,
          'closeCliLoginModal'
        ),

      setMinimizedCliUpdate: update =>
        set(
          state =>
            state.minimizedCliUpdate === update
              ? state
              : { minimizedCliUpdate: update },
          undefined,
          'setMinimizedCliUpdate'
        ),

      updateMinimizedCliUpdateProgress: progress =>
        set(
          state => {
            const update = state.minimizedCliUpdate
            if (!update || update.progress === progress) return state
            return { minimizedCliUpdate: { ...update, progress } }
          },
          undefined,
          'updateMinimizedCliUpdateProgress'
        ),

      restoreMinimizedCliUpdate: () =>
        set(
          state =>
            state.minimizedCliUpdate ? { minimizedCliUpdate: null } : state,
          undefined,
          'restoreMinimizedCliUpdate'
        ),

      incrementPendingBackgroundCreations: () =>
        set(
          state => ({
            pendingBackgroundCreations: state.pendingBackgroundCreations + 1,
          }),
          undefined,
          'incrementPendingBackgroundCreations'
        ),

      consumePendingBackgroundCreation: () => {
        const state = useUIStore.getState()
        if (state.pendingBackgroundCreations > 0) {
          set(
            state => ({
              pendingBackgroundCreations: state.pendingBackgroundCreations - 1,
            }),
            undefined,
            'consumePendingBackgroundCreation'
          )
          return true
        }
        return false
      },

      markWorktreeForAutoInvestigate: (worktreeId, override) =>
        set(
          state => ({
            autoInvestigateWorktreeIds: new Set([
              ...state.autoInvestigateWorktreeIds,
              worktreeId,
            ]),
            autoInvestigateOverrides: override
              ? { ...state.autoInvestigateOverrides, [worktreeId]: override }
              : state.autoInvestigateOverrides,
          }),
          undefined,
          'markWorktreeForAutoInvestigate'
        ),

      consumeAutoInvestigate: worktreeId => {
        if (get().autoInvestigateWorktreeIds.has(worktreeId)) {
          set(
            state => {
              const newSet = new Set(state.autoInvestigateWorktreeIds)
              newSet.delete(worktreeId)
              const { [worktreeId]: _, ...autoInvestigateOverrides } =
                state.autoInvestigateOverrides
              return {
                autoInvestigateWorktreeIds: newSet,
                autoInvestigateOverrides,
              }
            },
            undefined,
            'consumeAutoInvestigate'
          )
          return true
        }
        return false
      },

      markWorktreeForAutoInvestigatePR: (worktreeId, override) =>
        set(
          state => ({
            autoInvestigatePRWorktreeIds: new Set([
              ...state.autoInvestigatePRWorktreeIds,
              worktreeId,
            ]),
            autoInvestigateOverrides: override
              ? { ...state.autoInvestigateOverrides, [worktreeId]: override }
              : state.autoInvestigateOverrides,
          }),
          undefined,
          'markWorktreeForAutoInvestigatePR'
        ),

      consumeAutoInvestigatePR: worktreeId => {
        if (get().autoInvestigatePRWorktreeIds.has(worktreeId)) {
          set(
            state => {
              const newSet = new Set(state.autoInvestigatePRWorktreeIds)
              newSet.delete(worktreeId)
              const { [worktreeId]: _, ...autoInvestigateOverrides } =
                state.autoInvestigateOverrides
              return {
                autoInvestigatePRWorktreeIds: newSet,
                autoInvestigateOverrides,
              }
            },
            undefined,
            'consumeAutoInvestigatePR'
          )
          return true
        }
        return false
      },

      markWorktreeForAutoInvestigateSecurityAlert: worktreeId =>
        set(
          state => ({
            autoInvestigateSecurityAlertWorktreeIds: new Set([
              ...state.autoInvestigateSecurityAlertWorktreeIds,
              worktreeId,
            ]),
          }),
          undefined,
          'markWorktreeForAutoInvestigateSecurityAlert'
        ),

      consumeAutoInvestigateSecurityAlert: worktreeId => {
        if (get().autoInvestigateSecurityAlertWorktreeIds.has(worktreeId)) {
          set(
            state => {
              const newSet = new Set(
                state.autoInvestigateSecurityAlertWorktreeIds
              )
              newSet.delete(worktreeId)
              return { autoInvestigateSecurityAlertWorktreeIds: newSet }
            },
            undefined,
            'consumeAutoInvestigateSecurityAlert'
          )
          return true
        }
        return false
      },

      markWorktreeForAutoInvestigateAdvisory: worktreeId =>
        set(
          state => ({
            autoInvestigateAdvisoryWorktreeIds: new Set([
              ...state.autoInvestigateAdvisoryWorktreeIds,
              worktreeId,
            ]),
          }),
          undefined,
          'markWorktreeForAutoInvestigateAdvisory'
        ),

      consumeAutoInvestigateAdvisory: worktreeId => {
        if (get().autoInvestigateAdvisoryWorktreeIds.has(worktreeId)) {
          set(
            state => {
              const newSet = new Set(state.autoInvestigateAdvisoryWorktreeIds)
              newSet.delete(worktreeId)
              return { autoInvestigateAdvisoryWorktreeIds: newSet }
            },
            undefined,
            'consumeAutoInvestigateAdvisory'
          )
          return true
        }
        return false
      },

      markWorktreeForAutoInvestigateLinearIssue: worktreeId =>
        set(
          state => ({
            autoInvestigateLinearIssueWorktreeIds: new Set([
              ...state.autoInvestigateLinearIssueWorktreeIds,
              worktreeId,
            ]),
          }),
          undefined,
          'markWorktreeForAutoInvestigateLinearIssue'
        ),

      consumeAutoInvestigateLinearIssue: worktreeId => {
        if (get().autoInvestigateLinearIssueWorktreeIds.has(worktreeId)) {
          set(
            state => {
              const newSet = new Set(
                state.autoInvestigateLinearIssueWorktreeIds
              )
              newSet.delete(worktreeId)
              return { autoInvestigateLinearIssueWorktreeIds: newSet }
            },
            undefined,
            'consumeAutoInvestigateLinearIssue'
          )
          return true
        }
        return false
      },

      markWorktreeForAutoInvestigateSentryIssue: worktreeId =>
        set(
          state => {
            if (state.autoInvestigateSentryIssueWorktreeIds.has(worktreeId)) {
              return state
            }
            return {
              autoInvestigateSentryIssueWorktreeIds: new Set([
                ...state.autoInvestigateSentryIssueWorktreeIds,
                worktreeId,
              ]),
            }
          },
          undefined,
          'markWorktreeForAutoInvestigateSentryIssue'
        ),

      consumeAutoInvestigateSentryIssue: worktreeId => {
        if (!get().autoInvestigateSentryIssueWorktreeIds.has(worktreeId)) {
          return false
        }
        set(
          state => {
            const next = new Set(state.autoInvestigateSentryIssueWorktreeIds)
            next.delete(worktreeId)
            return { autoInvestigateSentryIssueWorktreeIds: next }
          },
          undefined,
          'consumeAutoInvestigateSentryIssue'
        )
        return true
      },

      markWorktreeForAutoInvestigateOrbitTask: worktreeId =>
        set(
          state => {
            if (state.autoInvestigateOrbitTaskWorktreeIds.has(worktreeId)) {
              return state
            }
            return {
              autoInvestigateOrbitTaskWorktreeIds: new Set([
                ...state.autoInvestigateOrbitTaskWorktreeIds,
                worktreeId,
              ]),
            }
          },
          undefined,
          'markWorktreeForAutoInvestigateOrbitTask'
        ),

      consumeAutoInvestigateOrbitTask: worktreeId => {
        if (!get().autoInvestigateOrbitTaskWorktreeIds.has(worktreeId)) {
          return false
        }
        set(
          state => {
            const next = new Set(state.autoInvestigateOrbitTaskWorktreeIds)
            next.delete(worktreeId)
            return { autoInvestigateOrbitTaskWorktreeIds: next }
          },
          undefined,
          'consumeAutoInvestigateOrbitTask'
        )
        return true
      },

      markWorktreeForAutoOpenSession: (worktreeId, sessionId) =>
        set(
          state => {
            const alreadyQueued =
              state.autoOpenSessionWorktreeIds.has(worktreeId)
            const existingSessionId =
              state.pendingAutoOpenSessionIds[worktreeId]
            if (
              alreadyQueued &&
              (sessionId ? existingSessionId === sessionId : !existingSessionId)
            ) {
              return state
            }

            return {
              autoOpenSessionWorktreeIds: new Set([
                ...state.autoOpenSessionWorktreeIds,
                worktreeId,
              ]),
              pendingAutoOpenSessionIds: sessionId
                ? {
                    ...state.pendingAutoOpenSessionIds,
                    [worktreeId]: sessionId,
                  }
                : state.pendingAutoOpenSessionIds,
            }
          },
          undefined,
          'markWorktreeForAutoOpenSession'
        ),

      consumeAutoOpenSession: worktreeId => {
        const state = useUIStore.getState()
        if (state.autoOpenSessionWorktreeIds.has(worktreeId)) {
          const sessionId = state.pendingAutoOpenSessionIds[worktreeId]
          set(
            state => {
              const newSet = new Set(state.autoOpenSessionWorktreeIds)
              newSet.delete(worktreeId)
              const { [worktreeId]: _, ...restPending } =
                state.pendingAutoOpenSessionIds
              return {
                autoOpenSessionWorktreeIds: newSet,
                pendingAutoOpenSessionIds: restPending,
              }
            },
            undefined,
            'consumeAutoOpenSession'
          )
          return { shouldOpen: true, sessionId }
        }
        return { shouldOpen: false }
      },

      setSessionChatModalOpen: (open: boolean, worktreeId?: string | null) =>
        set(
          state => {
            const nextWorktreeId = open ? (worktreeId ?? null) : null
            const closeSidebar = open && mustCloseMobileSidebar(state)
            if (
              state.sessionChatModalOpen === open &&
              state.sessionChatModalWorktreeId === nextWorktreeId &&
              !closeSidebar
            ) {
              return state
            }
            return {
              sessionChatModalOpen: open,
              sessionChatModalWorktreeId: nextWorktreeId,
              ...(closeSidebar ? { leftSidebarVisible: false } : {}),
            }
          },
          undefined,
          'setSessionChatModalOpen'
        ),

      setSessionPrimarySurface: (
        sessionId: string,
        surface: WorktreePrimarySurface
      ) =>
        set(
          state => {
            if (state.sessionPrimarySurface[sessionId] === surface) {
              return state
            }
            return {
              sessionPrimarySurface: {
                ...state.sessionPrimarySurface,
                [sessionId]: surface,
              },
            }
          },
          undefined,
          'setSessionPrimarySurface'
        ),

      setSessionTerminalId: (sessionId: string, terminalId: string) =>
        set(
          state => {
            if (state.sessionTerminalIds[sessionId] === terminalId) {
              return state
            }
            return {
              sessionTerminalIds: {
                ...state.sessionTerminalIds,
                [sessionId]: terminalId,
              },
            }
          },
          undefined,
          'setSessionTerminalId'
        ),

      clearSessionTerminalSurface: (sessionId: string) => {
        const current = get()
        const terminalId = current.sessionTerminalIds[sessionId]
        const hasSurface = sessionId in current.sessionPrimarySurface
        if (!hasSurface && terminalId === undefined) {
          return undefined
        }

        set(
          state => {
            const { [sessionId]: _removedSurface, ...sessionPrimarySurface } =
              state.sessionPrimarySurface
            const { [sessionId]: _removedTerminal, ...sessionTerminalIds } =
              state.sessionTerminalIds
            return { sessionPrimarySurface, sessionTerminalIds }
          },
          undefined,
          'clearSessionTerminalSurface'
        )

        return terminalId
      },

      clearWorktreeState: (
        worktreeId: string,
        sessionIds: readonly string[] = []
      ) =>
        set(
          state => {
            const sessionIdSet = new Set(sessionIds)
            const removeSession = (value: string): boolean =>
              sessionIdSet.has(value)
            const removeFromSet = (values: Set<string>): Set<string> => {
              let changed = false
              const next = new Set(values)
              if (next.delete(worktreeId)) changed = true
              return changed ? next : values
            }
            const removeRecordEntries = <T>(
              record: Record<string, T>,
              predicate: (key: string, value: T) => boolean
            ): Record<string, T> => {
              let changed = false
              const next: Record<string, T> = {}
              for (const [key, value] of Object.entries(record)) {
                if (predicate(key, value)) {
                  changed = true
                } else {
                  next[key] = value
                }
              }
              return changed ? next : record
            }

            const autoInvestigateWorktreeIds = removeFromSet(
              state.autoInvestigateWorktreeIds
            )
            const autoInvestigatePRWorktreeIds = removeFromSet(
              state.autoInvestigatePRWorktreeIds
            )
            const autoInvestigateSecurityAlertWorktreeIds = removeFromSet(
              state.autoInvestigateSecurityAlertWorktreeIds
            )
            const autoInvestigateAdvisoryWorktreeIds = removeFromSet(
              state.autoInvestigateAdvisoryWorktreeIds
            )
            const autoInvestigateLinearIssueWorktreeIds = removeFromSet(
              state.autoInvestigateLinearIssueWorktreeIds
            )
            const autoInvestigateSentryIssueWorktreeIds = removeFromSet(
              state.autoInvestigateSentryIssueWorktreeIds
            )
            const autoInvestigateOrbitTaskWorktreeIds = removeFromSet(
              state.autoInvestigateOrbitTaskWorktreeIds
            )
            const autoOpenSessionWorktreeIds = removeFromSet(
              state.autoOpenSessionWorktreeIds
            )
            const pendingAutoOpenSessionIds = removeRecordEntries(
              state.pendingAutoOpenSessionIds,
              key => key === worktreeId
            )
            const sessionPrimarySurface = removeRecordEntries(
              state.sessionPrimarySurface,
              sessionId => removeSession(sessionId)
            )
            const sessionTerminalIds = removeRecordEntries(
              state.sessionTerminalIds,
              sessionId => removeSession(sessionId)
            )

            const worktreeStateChanged =
              autoInvestigateWorktreeIds !== state.autoInvestigateWorktreeIds ||
              autoInvestigatePRWorktreeIds !==
                state.autoInvestigatePRWorktreeIds ||
              autoInvestigateSecurityAlertWorktreeIds !==
                state.autoInvestigateSecurityAlertWorktreeIds ||
              autoInvestigateAdvisoryWorktreeIds !==
                state.autoInvestigateAdvisoryWorktreeIds ||
              autoInvestigateLinearIssueWorktreeIds !==
                state.autoInvestigateLinearIssueWorktreeIds ||
              autoInvestigateSentryIssueWorktreeIds !==
                state.autoInvestigateSentryIssueWorktreeIds ||
              autoInvestigateOrbitTaskWorktreeIds !==
                state.autoInvestigateOrbitTaskWorktreeIds ||
              autoOpenSessionWorktreeIds !== state.autoOpenSessionWorktreeIds ||
              pendingAutoOpenSessionIds !== state.pendingAutoOpenSessionIds ||
              sessionPrimarySurface !== state.sessionPrimarySurface ||
              sessionTerminalIds !== state.sessionTerminalIds ||
              state.sessionChatModalWorktreeId === worktreeId ||
              state.newSessionModeTarget?.worktreeId === worktreeId

            if (!worktreeStateChanged) return state

            return {
              autoInvestigateWorktreeIds,
              autoInvestigatePRWorktreeIds,
              autoInvestigateSecurityAlertWorktreeIds,
              autoInvestigateAdvisoryWorktreeIds,
              autoInvestigateLinearIssueWorktreeIds,
              autoInvestigateSentryIssueWorktreeIds,
              autoInvestigateOrbitTaskWorktreeIds,
              autoOpenSessionWorktreeIds,
              pendingAutoOpenSessionIds,
              sessionPrimarySurface,
              sessionTerminalIds,
              sessionChatModalOpen:
                state.sessionChatModalWorktreeId === worktreeId
                  ? false
                  : state.sessionChatModalOpen,
              sessionChatModalWorktreeId:
                state.sessionChatModalWorktreeId === worktreeId
                  ? null
                  : state.sessionChatModalWorktreeId,
              newSessionModeTarget:
                state.newSessionModeTarget?.worktreeId === worktreeId
                  ? null
                  : state.newSessionModeTarget,
            }
          },
          undefined,
          'clearWorktreeState'
        ),

      openNewSessionModeModal: (target: NewSessionModeTarget) =>
        set(
          state =>
            state.newSessionModeTarget?.worktreeId === target.worktreeId &&
            state.newSessionModeTarget?.worktreePath === target.worktreePath &&
            state.newSessionModeTarget?.origin === target.origin &&
            state.newSessionModeTarget?.intent === target.intent
              ? state
              : { newSessionModeTarget: target },
          undefined,
          'openNewSessionModeModal'
        ),

      closeNewSessionModeModal: () =>
        set(
          state =>
            state.newSessionModeTarget === null
              ? state
              : { newSessionModeTarget: null },
          undefined,
          'closeNewSessionModeModal'
        ),

      setGitDiffModalOpen: (open: boolean) =>
        set(
          state =>
            state.gitDiffModalOpen === open
              ? state
              : { gitDiffModalOpen: open },
          undefined,
          'setGitDiffModalOpen'
        ),

      toggleGitDiffSelectedFile: (filePath: string) =>
        set(
          state => {
            const next = new Set(state.gitDiffSelectedFiles)
            if (next.has(filePath)) next.delete(filePath)
            else next.add(filePath)
            return { gitDiffSelectedFiles: next }
          },
          undefined,
          'toggleGitDiffSelectedFile'
        ),

      clearGitDiffSelectedFiles: () =>
        set(
          state => {
            if (state.gitDiffSelectedFiles.size === 0) return state
            return { gitDiffSelectedFiles: new Set<string>() }
          },
          undefined,
          'clearGitDiffSelectedFiles'
        ),

      setGitDiffViewMode: (mode: 'list' | 'tree') =>
        set(
          state => {
            if (state.gitDiffViewMode === mode) return state
            return { gitDiffViewMode: mode }
          },
          undefined,
          'setGitDiffViewMode'
        ),

      setPlanDialogOpen: (open: boolean) =>
        set(
          state =>
            state.planDialogOpen === open ? state : { planDialogOpen: open },
          undefined,
          'setPlanDialogOpen'
        ),

      setContextViewerOpen: (open: boolean) =>
        set(
          state =>
            state.contextViewerOpen === open
              ? state
              : { contextViewerOpen: open },
          undefined,
          'setContextViewerOpen'
        ),

      setFeatureTourOpen: (open: boolean) =>
        set(
          state =>
            state.featureTourOpen === open ? state : { featureTourOpen: open },
          undefined,
          'setFeatureTourOpen'
        ),

      setJeanMcpIntroOpen: (open: boolean) =>
        set(
          state =>
            state.jeanMcpIntroOpen === open
              ? state
              : { jeanMcpIntroOpen: open },
          undefined,
          'setJeanMcpIntroOpen'
        ),

      setMcpServersModalOpen: (open: boolean) =>
        set(
          state =>
            state.mcpServersModalOpen === open
              ? state
              : { mcpServersModalOpen: open },
          undefined,
          'setMcpServersModalOpen'
        ),

      setUIStateInitialized: (initialized: boolean) =>
        set(
          state =>
            state.uiStateInitialized === initialized
              ? state
              : { uiStateInitialized: initialized },
          undefined,
          'setUIStateInitialized'
        ),

      setPendingUpdateVersion: (version: string | null) =>
        set(
          state =>
            state.pendingUpdateVersion === version
              ? state
              : { pendingUpdateVersion: version },
          undefined,
          'setPendingUpdateVersion'
        ),

      setUpdateModalVersion: (
        version: string | null,
        notes = null,
        manual = false
      ) =>
        set(
          state =>
            state.updateModalVersion === version &&
            state.updateModalNotes === notes &&
            state.updateModalManual === manual
              ? state
              : {
                  updateModalVersion: version,
                  updateModalNotes: notes,
                  updateModalManual: manual,
                },
          undefined,
          'setUpdateModalVersion'
        ),

      setUpdateReadyVersion: (version: string | null) =>
        set(
          state =>
            state.updateReadyVersion === version
              ? state
              : { updateReadyVersion: version },
          undefined,
          'setUpdateReadyVersion'
        ),

      setIsUpdateInstalling: (installing: boolean) =>
        set(
          state =>
            state.isUpdateInstalling === installing
              ? state
              : { isUpdateInstalling: installing },
          undefined,
          'setIsUpdateInstalling'
        ),

      setPendingServerUpdate: (
        serverKey: string,
        update: PendingServerUpdate | null
      ) =>
        set(
          state => {
            const prev = state.pendingServerUpdates[serverKey]
            if (!update) {
              if (!prev) return state
              const { [serverKey]: _removed, ...rest } =
                state.pendingServerUpdates
              return { pendingServerUpdates: rest }
            }
            if (
              prev &&
              prev.latestVersion === update.latestVersion &&
              prev.currentVersion === update.currentVersion &&
              prev.canUpdate === update.canUpdate &&
              prev.reason === update.reason &&
              prev.channel === update.channel
            ) {
              return state
            }
            return {
              pendingServerUpdates: {
                ...state.pendingServerUpdates,
                [serverKey]: update,
              },
            }
          },
          undefined,
          'setPendingServerUpdate'
        ),

      setAvailableCliUpdates: (updates: PendingCliUpdate[]) =>
        set(
          { availableCliUpdates: updates },
          undefined,
          'setAvailableCliUpdates'
        ),

      dismissCliUpdateNotice: (type: PendingCliUpdate['type']) =>
        set(
          state => ({
            availableCliUpdates: state.availableCliUpdates.filter(
              u => u.type !== type
            ),
          }),
          undefined,
          'dismissCliUpdateNotice'
        ),

      setChatSearchOpen: (open: boolean) =>
        set(
          state => {
            if (state.chatSearchOpen === open) return state
            return { chatSearchOpen: open }
          },
          undefined,
          'setChatSearchOpen'
        ),
    }),
    {
      name: 'ui-store',
    }
  )
)
