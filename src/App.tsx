import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react'
import { useIsRestoring, useQueryClient } from '@tanstack/react-query'
import {
  connectTransport,
  ingestBootstrapEvents,
  invoke,
  useWsConnectionStatus,
  useWsConnectionChecking,
  useWsAuthError,
  useWsAuthReason,
  preloadInitialData,
  setAppDataDir,
  hasPreloadedData,
  listen,
  listenLocal,
  isTransportConnected,
  onWsRecovery,
  usesWebSocketBackend,
  signInToWebAccess,
  type InitialData,
} from '@/lib/transport'
import {
  isLocalBackend,
  isNativeApp,
  setNativeOpenAllowed,
  setWebAccessServerName,
  isDesktopWindow,
} from '@/lib/environment'
import { hasLocalMachine, isJeanMobileShell } from '@/lib/mobile-shell'
import { MobilePairing } from '@/components/remote/MobilePairing'
import { useNativeWindowCloseGuard } from '@/hooks/useNativeWindowCloseGuard'
import { QuitConfirmationDialog } from '@/components/layout/QuitConfirmationDialog'
import { openExternal, setServerPlatform } from '@/lib/platform'
import { nativeInvoke, nativeListen } from '@/lib/native-bridge'
import { projectsQueryKeys, seedProjectWorktrees } from '@/services/projects'
import { chatQueryKeys } from '@/services/chat'
import {
  refreshRunStates,
  refreshRunStatesOnFocus,
} from '@/services/run-states'
import {
  refreshQueuedMessages,
  resyncAfterReconnect,
} from '@/services/reconnect-resync'
import { serverConnectionManager } from '@/lib/server-connections'
import { invalidateMcpServers } from '@/services/mcp'
import type { Session, WorktreeSessions } from '@/types/chat'
import type { Worktree } from '@/types/projects'
import { initializeCommandSystem } from './lib/commands'
import { logger } from './lib/logger'
import { toast } from 'sonner'
import { cleanupOldFiles } from './lib/recovery'
import './App.css'
import MainWindow from './components/layout/MainWindow'
import { ThemeProvider } from './components/ThemeProvider'
import ErrorBoundary from './components/ErrorBoundary'
import { shouldSurfaceGlobalError } from '@/lib/global-error-utils'
import { useClaudeCliStatus, useClaudeCliAuth } from './services/claude-cli'
import {
  useCodexCliStatus,
  useCodexCliAuth,
  useCodexUsageUpdateListener,
} from './services/codex-cli'
import { useGhCliStatus, useGhCliAuth } from './services/gh-cli'
import { useAutoResume } from './components/chat/hooks/useAutoResume'
import {
  useOpencodeCliStatus,
  useOpencodeCliAuth,
} from './services/opencode-cli'
import { useCursorCliStatus, useCursorCliAuth } from './services/cursor-cli'
import { usePiCliStatus, usePiCliAuth } from './services/pi-cli'
import {
  useCommandCodeCliStatus,
  useCommandCodeCliAuth,
} from './services/commandcode-cli'
import { useGrokCliStatus, useGrokCliAuth } from './services/grok-cli'
import { useKimiCliStatus, useKimiCliAuth } from './services/kimi-cli'
import { useUIStore } from './store/ui-store'
import {
  resolveInstallPendingAction,
  normalizeReleaseNotes,
  JEAN_DOWNLOAD_URL,
  shouldOfferUpdateCheck,
} from './lib/app-update'
import type { AppPreferences } from './types/preferences'
import { useChatStore } from './store/chat-store'
import { useProjectsStore } from './store/projects-store'
import { useFontSettings } from './hooks/use-font-settings'
import { usePreventFileDropNavigation } from './hooks/usePreventFileDropNavigation'
import { useLinuxFileDrop } from './hooks/useLinuxFileDrop'
import { useZoom } from './hooks/use-zoom'
import { useExternalDisplayZoomTip } from './hooks/use-external-display-zoom-tip'
import { useImmediateSessionStateSave } from './hooks/useImmediateSessionStateSave'
import { useCliVersionCheck } from './hooks/useCliVersionCheck'
import { useAgentBrowserUpdateCheck } from './hooks/useAgentBrowserUpdateCheck'
import { useSkillPackUpdateCheck } from './hooks/useSkillPackUpdateCheck'
import { useServerUpdateCheck } from './hooks/useServerUpdateCheck'
import { useUpdateNotices } from './hooks/useUpdateNotices'
import { useCodexCodeModeHostRepair } from './hooks/useCodexCodeModeHostRepair'
import { useServerQuerySync } from './hooks/useServerQuerySync'
import { useBackgroundInvestigation } from './hooks/useBackgroundInvestigation'
import { useMagicPromptAutoDefaults } from './hooks/useMagicPromptAutoDefaults'
import useStreamingEvents from './components/chat/hooks/useStreamingEvents'
import {
  flushPendingStream,
  hydrateRunningSnapshot,
} from './lib/hydrate-running-snapshot'
import { preloadAllSounds } from './lib/sounds'
import {
  beginSessionStateHydration,
  endSessionStateHydration,
} from './lib/session-state-hydration'
import { scheduleIdleWork } from './lib/idle'
import { isWindows } from './lib/platform'
import { checkWebClientVersion } from './lib/web-client-version'
import { startNativeServerConnections } from './lib/native-server-connections'
import {
  collectExecutionModes,
  collectWorktreePaths,
} from './lib/initial-data-cache'
import { useExternalLinkInterceptor } from './hooks/useExternalLinkInterceptor'
import { usePushRegistration } from './hooks/usePushRegistration'
import { WebAccessAuthScreen } from './components/web/WebAccessAuthScreen'
import { peekWebReloadState, saveWebReloadState } from './lib/web-reload-state'
import {
  clearConnectionSwitch,
  getActiveRemoteConnection,
  getRemoteConnections,
  isConnectionSwitchPending,
} from './lib/remote-connections'
import { RemoteConnectionRecovery } from './components/remote/RemoteConnectionRecovery'
import { getStartupOnboardingAction } from './lib/startup-onboarding'
import { dismissTransientUi } from './lib/dismiss-transient-ui'
import { JeanLoadingScreen } from './components/shared/JeanLoadingScreen'
import { useProjectCanvasPreload } from '@/services/project-preload'
import { ReconnectingPill } from './components/layout/ReconnectingPill'
import { useIsMobile } from '@/hooks/use-mobile'
import { releaseBootLoader } from './lib/app-loader'
import {
  clearPersistedQueryCache,
  refreshRestoredQueries,
} from './lib/query-persistence'
import { NetworkOfflineScreen } from './components/shared/NetworkOfflineScreen'
import { relaunchAfterUIStateSave } from './lib/ui-state-relaunch'

/** A newer Jean found by the Go `updater_check` command. */
interface AppUpdate {
  version: string
  notes: string
  date: string
  /** The app cannot update itself (deb/rpm install): open the download page. */
  manual: boolean
}

/** Payload of the `updater:progress` event while `updater_install` runs. */
interface UpdaterProgress {
  downloaded: number
  total: number
}

interface AutoFixStoppedEvent {
  projectId: string
  projectName: string
  backend: string
  error: string
}

/** Sign-in surface for web access mode, shown until the session is authorized. */
function WsAuthErrorOverlay() {
  const authError = useWsAuthError()
  const authReason = useWsAuthReason()
  const remote = getActiveRemoteConnection()

  if (!authError) return null

  if (remote) {
    return <RemoteConnectionRecovery connection={remote} error={authError} />
  }

  return (
    <div className="fixed inset-0 z-[80] flex items-center justify-center bg-background">
      <WebAccessAuthScreen
        authError={authError}
        // 'unreachable' only arises on remote paths; if one slips through
        // (remote removed right after a drop), the sign-in form still works —
        // submitting reloads the page, which is how connections recover.
        reason={authReason === 'rejected' ? 'rejected' : 'signed-out'}
        onTokenSubmit={signInToWebAccess}
      />
    </div>
  )
}

function App() {
  useServerQuerySync()
  const webBackend = usesWebSocketBackend()
  const isMobile = useIsMobile()
  const wsAuthError = useWsAuthError()
  // Track preloading state for web view
  const [isPreloading, setIsPreloading] = useState(webBackend)
  const [platformVersion, setPlatformVersion] = useState(0)
  const [webReconnecting, setWebReconnecting] = useState(false)
  const queryClient = useQueryClient()
  // True until the query cache saved by the last run is restored.
  const isRestoring = useIsRestoring()
  useProjectCanvasPreload()
  const hasStartedTransportRef = useRef(false)
  const restoredQueriesRefreshedRef = useRef(false)

  // Refresh what the saved cache restored once the startup data is in. Web
  // Access waits for /api/init, whose seeded queries need no refetch.
  useEffect(() => {
    if (isRestoring || isPreloading || restoredQueriesRefreshedRef.current) {
      return
    }
    restoredQueriesRefreshedRef.current = true
    refreshRestoredQueries(queryClient)
  }, [isRestoring, isPreloading, queryClient])

  // A refused or missing token means this browser may no longer see the
  // server's data: drop the saved copy.
  useEffect(() => {
    if (webBackend && wsAuthError) void clearPersistedQueryCache()
  }, [webBackend, wsAuthError])

  // Loading screens of the first render hold the loader by now.
  useEffect(() => releaseBootLoader(), [])

  useEffect(() => {
    let stopped = false
    let cleanup: () => void = () => undefined
    void startNativeServerConnections().then(dispose => {
      if (stopped) dispose()
      else cleanup = dispose
    })
    return () => {
      stopped = true
      cleanup()
    }
  }, [])

  // Keep quit working during preloading and server-switch overlays (MainWindow
  // may be unmounted). Production-only; uses destroy() so Windows cannot
  // silently ignore close while an async handler is registered.
  useNativeWindowCloseGuard()

  const captureWebReloadState = useCallback(() => {
    const { sessionChatModalOpen, sessionChatModalWorktreeId } =
      useUIStore.getState()
    if (!sessionChatModalOpen || !sessionChatModalWorktreeId) return

    const { selectedProjectId } = useProjectsStore.getState()
    const { activeSessionIds, worktreePaths } = useChatStore.getState()
    const activeSessionId = activeSessionIds[sessionChatModalWorktreeId]
    const modalWorktreePath = worktreePaths[sessionChatModalWorktreeId]
    if (!selectedProjectId || !activeSessionId || !modalWorktreePath) return

    saveWebReloadState({
      projectId: selectedProjectId,
      modalWorktreeId: sessionChatModalWorktreeId,
      modalWorktreePath,
      activeSessionId,
    })
  }, [])

  // Prevent a stray file drop from navigating the webview to file:// (which
  // would lock the whole window). Always-on catch-all for views without their
  // own drop handler.
  usePreventFileDropNavigation()

  // Linux: route OS file drops (intercepted in Rust) to a terminal or the chat.
  useLinuxFileDrop()

  // Holds the update found by `updater_check` so the title bar indicator can
  // trigger install later
  const pendingUpdateRef = useRef<AppUpdate | null>(null)

  useEffect(() => {
    invoke<'mac' | 'windows' | 'linux'>('get_server_platform')
      .then(platform => {
        setServerPlatform(platform)
        setPlatformVersion(version => version + 1)
      })
      .catch(error => {
        logger.warn('Failed to load server platform', { error })
      })
  }, [webBackend])

  useEffect(() => {
    let unlisten: (() => void) | undefined
    listen<AutoFixStoppedEvent>('auto-fix:stopped', event => {
      const { projectName, backend, error } = event.payload
      toast.error(`Mr. Robot stopped for ${projectName}`, {
        description: `${backend}: ${error}`,
        duration: Infinity,
        closeButton: true,
      })
    }).then(fn => {
      unlisten = fn
    })
    return () => unlisten?.()
  }, [])

  const relaunchApp = useCallback(async () => {
    await relaunchAfterUIStateSave(() =>
      nativeInvoke<undefined>('app_relaunch')
    )
  }, [])

  const installAppUpdate = useCallback(
    async (update: AppUpdate, { relaunch = false } = {}) => {
      const ui = useUIStore.getState()

      if (update.manual) {
        ui.setUpdateModalVersion(null)
        ui.setPendingUpdateVersion(update.version)
        await openExternal(JEAN_DOWNLOAD_URL)
        return
      }

      // Already installed this session — only relaunch is needed (#507).
      if (ui.updateReadyVersion) {
        await relaunchApp()
        return
      }
      if (ui.isUpdateInstalling) {
        return
      }

      const toastId = toast.loading(
        `Downloading update ${update.version} (Local)...`
      )

      // Mark in-progress so auto-check cannot re-open the modal mid-download.
      // Keep pendingUpdateRef + version badge until success so retries work and
      // the title bar still shows progress (#507).
      ui.setIsUpdateInstalling(true)
      ui.setPendingUpdateVersion(update.version)
      ui.setUpdateModalVersion(null)

      try {
        const unlistenProgress = await nativeListen<UpdaterProgress>(
          'updater:progress',
          ({ payload: { downloaded, total } }) => {
            if (total <= 0) return
            if (downloaded >= total) {
              toast.loading('Installing update (Local)...', { id: toastId })
              return
            }
            const percent = Math.round((downloaded / total) * 100)
            toast.loading(`Downloading update (Local)... ${percent}%`, {
              id: toastId,
            })
          }
        )
        try {
          await nativeInvoke('updater_install')
        } finally {
          unlistenProgress()
        }

        // Jean-managed Codex 0.147+ needs a sibling code-mode host. Older Jean
        // versions did not install it, so repair only that missing helper after
        // updating Jean instead of downloading the full Codex CLI again.
        try {
          await invoke('install_missing_codex_code_mode_host')
        } catch (codexError) {
          logger.warn('Failed to install missing Codex code-mode host', {
            error: codexError,
          })
        }

        // Package is on disk; app must relaunch. Clear the download handle and
        // record ready state so further UI actions relaunch instead of re-downloading.
        pendingUpdateRef.current = null
        const store = useUIStore.getState()
        store.setIsUpdateInstalling(false)
        store.setUpdateReadyVersion(update.version)
        store.setUpdateModalVersion(null)
        store.setPendingUpdateVersion(null)

        // Requested from another device: nobody may be at this desktop to
        // click Restart, so finish the update now.
        if (relaunch) {
          toast.success(`Update ${update.version} installed. Restarting...`, {
            id: toastId,
          })
          await relaunchApp()
          return
        }

        toast.success(`Update ${update.version} installed (Local)!`, {
          id: toastId,
          duration: Infinity,
          action: {
            label: 'Restart',
            onClick: () => {
              void relaunchApp()
            },
          },
        })
      } catch (updateError) {
        const errorStr = String(updateError)
        logger.error(`Update installation failed: ${errorStr}`)
        const store = useUIStore.getState()
        store.setIsUpdateInstalling(false)
        // Restore title-bar badge so the user can retry without waiting for re-check
        store.setPendingUpdateVersion(update.version)
        if (errorStr.includes('invalid updater binary format')) {
          toast.error(
            `Auto-update not supported for this installation type. Please update manually.`,
            { id: toastId, duration: 8000 }
          )
        } else {
          toast.error(`Update failed: ${errorStr}`, {
            id: toastId,
            duration: 8000,
          })
        }
      }
    },
    [relaunchApp]
  )

  /**
   * Native shell: run the desktop updater, then restart, when another client
   * (Web Access or the phone app) requests the install.
   */
  const runNativeDesktopUpdateInstall = useCallback(async () => {
    if (!isNativeApp()) return
    try {
      if (pendingUpdateRef.current) {
        await installAppUpdate(pendingUpdateRef.current, { relaunch: true })
        return
      }
      const update = await nativeInvoke<AppUpdate | null>('updater_check')
      if (!update) {
        toast.success('You are running the latest version')
        useUIStore.getState().setPendingUpdateVersion(null)
        useUIStore.getState().setUpdateModalVersion(null)
        return
      }
      pendingUpdateRef.current = update
      await installAppUpdate(update, { relaunch: true })
    } catch (error) {
      logger.error('Host-requested desktop update failed', { error })
      toast.error(`Update failed: ${String(error)}`, { duration: 8000 })
    }
  }, [installAppUpdate])

  // Seed TanStack Query cache and Zustand state from bulk initial data.
  const seedCache = useCallback(
    (data: InitialData) => {
      const runningSnapshotMessages: {
        sessionId: string
        message: Session['messages'][number]
      }[] = []

      if (data.serverPlatform) {
        setServerPlatform(data.serverPlatform)
      }
      setWebAccessServerName(data.serverName)
      if (typeof data.nativeOpenAllowed === 'boolean') {
        setNativeOpenAllowed(data.nativeOpenAllowed)
      }
      // Force a re-render so non-reactive environment helpers (platform,
      // canOpenNativeApps) update UI after /api/init.
      if (data.serverPlatform || typeof data.nativeOpenAllowed === 'boolean') {
        setPlatformVersion(version => version + 1)
      }

      // Seed projects into TanStack Query cache
      if (data.projects) {
        queryClient.setQueryData(projectsQueryKeys.list(), data.projects)
      }
      // Seed worktrees for each project (preserve in-flight pending/deleting).
      // The payload holds what bootstrap_project returns for the selected
      // project (its sessions and run states are seeded below), so seed the
      // canvas bootstrap query too instead of fetching it again.
      if (data.worktreesByProject) {
        for (const [projectId, worktrees] of Object.entries(
          data.worktreesByProject
        )) {
          queryClient.setQueryData(
            projectsQueryKeys.bootstrap(projectId),
            seedProjectWorktrees(
              queryClient,
              projectId,
              worktrees as Worktree[]
            )
          )
        }
      }
      const worktreePaths = collectWorktreePaths(data.worktreesByProject)
      if (Object.keys(worktreePaths).length > 0) {
        const currentState = useChatStore.getState()
        useChatStore.setState({
          worktreePaths: {
            ...currentState.worktreePaths,
            ...worktreePaths,
          },
        })
      }
      const executionModeUpdates = collectExecutionModes({
        sessionsByWorktree: data.sessionsByWorktree,
        activeSessions: data.activeSessions,
      })
      if (Object.keys(executionModeUpdates).length > 0) {
        beginSessionStateHydration()
        try {
          useChatStore.setState(state => ({
            executionModes: {
              ...state.executionModes,
              ...executionModeUpdates,
            },
          }))
        } finally {
          endSessionStateHydration()
        }
      }

      // Seed sessions for each worktree (WorktreeSessions struct)
      // Also restore Zustand state for reviewing/waiting status
      if (data.sessionsByWorktree) {
        const reviewingUpdates: Record<string, boolean> = {}
        const statusOverrideUpdates: Record<
          string,
          'idle' | 'review' | 'completed' | 'cancelled'
        > = {}
        const waitingUpdates: Record<string, boolean> = {}
        const sessionMappings: Record<string, string> = {}

        for (const [worktreeId, sessionsData] of Object.entries(
          data.sessionsByWorktree
        )) {
          queryClient.setQueryData(
            chatQueryKeys.sessions(worktreeId),
            sessionsData
          )
          // Also seed the 'with-counts' variant used by ProjectCanvasView.
          // The /api/init endpoint fetches with include_message_counts=true,
          // so this data is valid for both keys.
          queryClient.setQueryData(
            [...chatQueryKeys.sessions(worktreeId), 'with-counts'],
            sessionsData
          )

          // Extract session state for Zustand store
          const wts = sessionsData as WorktreeSessions
          for (const session of wts.sessions) {
            sessionMappings[session.id] = worktreeId
            const override = session.status_override
            if (
              override === 'idle' ||
              override === 'review' ||
              override === 'completed' ||
              override === 'cancelled'
            ) {
              statusOverrideUpdates[session.id] = override
              if (override === 'review') {
                reviewingUpdates[session.id] = true
              }
            } else if (session.is_reviewing) {
              reviewingUpdates[session.id] = true
              statusOverrideUpdates[session.id] = 'review'
            }
            // Mid-turn Codex/Claude approvals keep waiting_for_input true while
            // the turn is still running. Also treat pending approval queues as
            // waiting so remote reconnects keep indicators (issue #626).
            const hasPendingMidTurnApproval =
              (session.pending_codex_command_approval_requests?.length ?? 0) >
                0 ||
              (session.pending_codex_permission_requests?.length ?? 0) > 0 ||
              (session.pending_codex_user_input_requests?.length ?? 0) > 0 ||
              (session.pending_codex_mcp_elicitation_requests?.length ?? 0) >
                0 ||
              (session.pending_codex_dynamic_tool_call_requests?.length ?? 0) >
                0 ||
              (session.pending_permission_denials?.length ?? 0) > 0
            if (session.waiting_for_input || hasPendingMidTurnApproval) {
              waitingUpdates[session.id] = true
            }
          }
        }

        // Update Zustand store with session state
        const currentState = useChatStore.getState()
        const storeUpdates: Partial<ReturnType<typeof useChatStore.getState>> =
          {}

        if (Object.keys(sessionMappings).length > 0) {
          storeUpdates.sessionWorktreeMap = {
            ...currentState.sessionWorktreeMap,
            ...sessionMappings,
          }
        }
        // Clear stale waiting/reviewing state for sessions actively running a turn.
        // The server may still have previous-turn waiting flags on disk; a new
        // turn without pending approvals should not show approve buttons.
        // Keep waiting when the running turn itself is paused on mid-turn
        // approvals (Codex command/permission prompts — issue #626).
        const runningSessionIds = new Set(
          (data.runStates ?? [])
            .filter(
              runState =>
                runState.status === 'running' || runState.status === 'resumable'
            )
            .map(runState => runState.sessionId)
        )
        if (runningSessionIds.size > 0) {
          const filteredReviewingUpdates = Object.fromEntries(
            Object.entries(reviewingUpdates).filter(
              ([sessionId]) => !runningSessionIds.has(sessionId)
            )
          )
          const filteredStatusOverrideUpdates = Object.fromEntries(
            Object.entries(statusOverrideUpdates).filter(
              ([sessionId]) => !runningSessionIds.has(sessionId)
            )
          )
          // waitingUpdates already includes mid-turn pending approvals; do not
          // strip those for running sessions.
          storeUpdates.reviewingSessions = filteredReviewingUpdates
          storeUpdates.sessionStatusOverrides = filteredStatusOverrideUpdates
          storeUpdates.waitingForInputSessionIds = waitingUpdates
        } else {
          storeUpdates.reviewingSessions = reviewingUpdates
          storeUpdates.sessionStatusOverrides = statusOverrideUpdates
          storeUpdates.waitingForInputSessionIds = waitingUpdates
        }
        // Replace (not merge) reviewing/waiting state — server is source of truth.
        // Merging would keep stale entries from sessions that changed while disconnected.
        if (Object.keys(storeUpdates).length > 0) {
          beginSessionStateHydration()
          try {
            useChatStore.setState(storeUpdates)
          } finally {
            endSessionStateHydration()
          }
        }
      }
      // Seed active sessions (with full chat history/messages).
      // Use a function updater to avoid overwriting cache that already has
      // more messages from an event or query response racing the bootstrap.
      if (data.activeSessions) {
        const activeReviewingUpdates: Record<string, boolean> = {}
        const activeStatusOverrideUpdates: Record<
          string,
          'idle' | 'review' | 'completed' | 'cancelled'
        > = {}
        const activeWaitingUpdates: Record<string, boolean> = {}

        for (const [sessionId, initSession] of Object.entries(
          data.activeSessions
        )) {
          const session = initSession as Session
          const override = session.status_override
          if (
            override === 'idle' ||
            override === 'review' ||
            override === 'completed' ||
            override === 'cancelled'
          ) {
            activeStatusOverrideUpdates[sessionId] = override
            if (override === 'review') {
              activeReviewingUpdates[sessionId] = true
            }
          } else if (session.is_reviewing) {
            activeReviewingUpdates[sessionId] = true
            activeStatusOverrideUpdates[sessionId] = 'review'
          }
          if (session.waiting_for_input) {
            activeWaitingUpdates[sessionId] = true
          }

          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old => {
              if (!old) return session
              const init = session
              if (old.messages.length > init.messages.length) {
                logger.warn('[seedCache] preserving cached messages', {
                  sessionId,
                  cachedCount: old.messages.length,
                  initCount: init.messages.length,
                })
                return { ...init, messages: old.messages }
              }
              return init
            }
          )

          const seededSession = queryClient.getQueryData<Session>(
            chatQueryKeys.session(sessionId)
          )
          const lastMsg = seededSession?.messages.at(-1)
          if (
            lastMsg?.role === 'assistant' &&
            lastMsg.id.startsWith('running-')
          ) {
            runningSnapshotMessages.push({ sessionId, message: lastMsg })
          }
        }

        if (
          Object.keys(activeReviewingUpdates).length > 0 ||
          Object.keys(activeStatusOverrideUpdates).length > 0 ||
          Object.keys(activeWaitingUpdates).length > 0
        ) {
          beginSessionStateHydration()
          try {
            useChatStore.setState(state => ({
              reviewingSessions:
                data.sessionsByWorktree === undefined
                  ? activeReviewingUpdates
                  : state.reviewingSessions,
              sessionStatusOverrides:
                data.sessionsByWorktree === undefined
                  ? activeStatusOverrideUpdates
                  : state.sessionStatusOverrides,
              waitingForInputSessionIds:
                data.sessionsByWorktree === undefined
                  ? activeWaitingUpdates
                  : state.waitingForInputSessionIds,
            }))
          } finally {
            endSessionStateHydration()
          }
        }
      }
      // The backend is the source of truth for what is running. This clears
      // sessions that finished while the page was closed and restores the
      // ones still running, with their persisted start times.
      beginSessionStateHydration()
      try {
        useChatStore.getState().applyRunStateSnapshot(data.runStates ?? [], {
          ownsSession: () => true,
          requestedAt: Date.now(),
        })
      } finally {
        endSessionStateHydration()
      }
      const runningSendingIds = useChatStore.getState().sendingSessionIds

      for (const { sessionId, message } of runningSnapshotMessages) {
        // Only lift the snapshot into the live stream when this client already
        // knows the turn is sending. A Resumable run (Jean restarted, host
        // still alive) is not in that set yet. Leave its partial reply in the
        // transcript until resume starts, or the text disappears.
        if (!runningSendingIds[sessionId]) continue
        hydrateRunningSnapshot(sessionId, message, {
          allowWhileSending: true,
          dedupeReplayedOutput: true,
        })
        queryClient.setQueryData<Session>(
          chatQueryKeys.session(sessionId),
          old =>
            old
              ? {
                  ...old,
                  messages: old.messages.filter(m => m.id !== message.id),
                }
              : old
        )
      }
      // Note: Git status is included in worktree cached_* fields, no separate cache needed
      // Seed preferences into cache
      if (data.preferences) {
        queryClient.setQueryData(['preferences'], data.preferences)
      }
      // Seed UI state into cache
      if (data.uiState) {
        queryClient.setQueryData(['ui-state'], data.uiState)
        const uiState = data.uiState as { active_project_id?: string | null }
        const activeProjectId =
          peekWebReloadState()?.projectId ?? uiState.active_project_id
        if (activeProjectId) {
          const { selectedProjectId, expandProject, selectProject } =
            useProjectsStore.getState()
          const { activeWorktreePath } = useChatStore.getState()
          const projects = Array.isArray(data.projects) ? data.projects : []
          const projectExists = projects.some(
            project =>
              typeof project === 'object' &&
              project !== null &&
              'id' in project &&
              project.id === activeProjectId &&
              (!('is_folder' in project) || !project.is_folder)
          )
          if (!selectedProjectId && !activeWorktreePath && projectExists) {
            logger.info('Restoring active project from initial UI state', {
              activeProjectId,
            })
            selectProject(activeProjectId)
            expandProject(activeProjectId)
          }
        }
      }
      // Cache app data dir for browser-mode file URL conversion
      if (data.appDataDir) {
        setAppDataDir(data.appDataDir)
      }
    },
    [queryClient]
  )

  // Preload initial data via HTTP while opening the WebSocket in parallel.
  // Previously these were sequential (HTTP → then WS), which doubled the
  // "Loading Jean..." wall time on web access.
  useEffect(() => {
    if (!webBackend) return

    if (!hasStartedTransportRef.current) {
      hasStartedTransportRef.current = true
      connectTransport()
    }

    const initialSelectedProjectId =
      peekWebReloadState()?.projectId ??
      useProjectsStore.getState().selectedProjectId
    preloadInitialData(initialSelectedProjectId)
      .then(data => {
        if (data) {
          logger.info('Preloaded initial data via HTTP', {
            projects: Array.isArray(data.projects) ? data.projects.length : 0,
          })
          checkWebClientVersion(data)
          seedCache(data)
          ingestBootstrapEvents(data.replayEvents ?? [])
        }
      })
      .catch(err => {
        logger.warn('Failed to preload initial data', { error: err })
      })
      .finally(() => {
        setIsPreloading(false)
      })
  }, [queryClient, seedCache, webBackend])

  // Global safety net for uncaught async errors / promise rejections.
  // Without this, a thrown invoke() (e.g. auth/network failure) can leave the
  // app in a half-broken state until the next ErrorBoundary catches it.
  useEffect(() => {
    const truncate = (s: string, n: number) =>
      s.length > n ? `${s.slice(0, n)}…` : s

    const isAlreadySurfacedAuthError = (msg: string): boolean => {
      const lower = msg.toLowerCase()
      return (
        lower.includes('not authenticated') ||
        lower.includes('unauthorized') ||
        lower.includes('connection failed')
      )
    }

    const isTransientTransportError = (msg: string): boolean => {
      return msg.includes('WebSocket disconnected')
    }

    const handleRejection = (event: PromiseRejectionEvent) => {
      const reason = event.reason
      const message =
        reason instanceof Error
          ? reason.message
          : typeof reason === 'string'
            ? reason
            : 'Unknown error'
      logger.error('Unhandled promise rejection', {
        message,
        stack: reason instanceof Error ? reason.stack : undefined,
      })
      if (
        shouldSurfaceGlobalError(message) &&
        !isAlreadySurfacedAuthError(message) &&
        !isTransientTransportError(message)
      ) {
        toast.error(`Unexpected error: ${truncate(message, 200)}`)
      }
      event.preventDefault()
    }

    const handleError = (event: ErrorEvent) => {
      const message = event.error?.message ?? event.message ?? 'Unknown error'
      logger.error('Uncaught window error', {
        message,
        stack: event.error?.stack,
        filename: event.filename,
      })
      if (
        shouldSurfaceGlobalError(message) &&
        !isAlreadySurfacedAuthError(message) &&
        !isTransientTransportError(message)
      ) {
        toast.error(`Unexpected error: ${truncate(message, 200)}`)
      }
    }

    window.addEventListener('unhandledrejection', handleRejection)
    window.addEventListener('error', handleError)
    return () => {
      window.removeEventListener('unhandledrejection', handleRejection)
      window.removeEventListener('error', handleError)
    }
  }, [])

  // Ensure external anchors open in the OS/default browser instead of the current WebView.
  useExternalLinkInterceptor()

  // Apply font settings from preferences
  useFontSettings()

  // Apply zoom level from preferences + keyboard shortcuts
  useZoom()

  // One-time tip when non-100% zoom is used on a 1× external-style display
  useExternalDisplayZoomTip()

  // Save reviewing/waiting state immediately (no debounce) to ensure persistence on reload
  useImmediateSessionStateSave()

  // List the CLI updates of each connected server in the updates indicator
  useCliVersionCheck()

  // Ask before updating the required Agent Browser integration.
  useAgentBrowserUpdateCheck()

  // Offer pstack and Caveman updates; the user starts each update.
  useSkillPackUpdateCheck()

  // Headless jean-server binary updates (Web Access only)
  useServerUpdateCheck()

  // Results of the tool updates that each server runs in the background
  useUpdateNotices()

  // Global streaming event listeners - must be at App level so they stay active
  // even when ChatWindow is unmounted (e.g., when viewing a different worktree)
  useStreamingEvents({ queryClient })

  // Keep Codex usage UI fresh when the app-server pushes account rate-limit updates.
  useCodexUsageUpdateListener()

  // Auto-continue armed sessions once their usage limit resets.
  useAutoResume()

  // Phone app: register for push notifications with every online machine.
  usePushRegistration()

  // Browser mode: WebSocket starts in parallel with HTTP preload (see above).
  // Bootstrap replay events are ingested into the transport buffer before live
  // listeners attach; WS buffers events until React listeners register.
  // Native remote clients keep the shell and show RemoteConnectionRecovery —
  // dismiss open overlays so they cannot trap pointer events (issue #623).
  // Pure web-access keeps the page: the transport reopens the socket and the
  // overlay stays up until the page has caught up with the server.
  useEffect(() => {
    if (!webBackend) return

    return onWsRecovery({
      disconnected: () => {
        if (isNativeApp()) {
          dismissTransientUi()
          return
        }
        logger.info('WebSocket disconnected, reconnecting')
        setWebReconnecting(true)
      },
      reconnected: async () => {
        logger.info('WebSocket reconnected, resyncing')
        try {
          await resyncAfterReconnect(queryClient)
        } finally {
          // A drop during the resync keeps the overlay for the next attempt.
          if (isTransportConnected()) setWebReconnecting(false)
        }
      },
      // A restarted or updated server cannot be resynced in this page.
      reloadRequired: () => {
        logger.info('Server changed while disconnected, reloading web app')
        captureWebReloadState()
        window.location.reload()
      },
    })
  }, [captureWebReloadState, queryClient, webBackend])

  // Headless background investigation - starts investigations on background
  // worktrees (CMD+Click) without opening the session modal
  useBackgroundInvestigation()

  // One-time: detect installed backends and set magic prompt defaults accordingly
  useMagicPromptAutoDefaults()

  const wsConnected = useWsConnectionStatus()
  const wsCheckingConnection = useWsConnectionChecking()
  const connectedOnceRef = useRef(false)
  useEffect(() => {
    if (!webBackend || !wsConnected) return
    const firstConnect = !connectedOnceRef.current
    connectedOnceRef.current = true
    // Web access resyncs a reconnect in the recovery handler above.
    if (!isNativeApp() && !firstConnect) return

    // First connect: invalidate non-preloaded queries. If the HTTP preload
    // failed, invalidate everything so it fetches over the open WebSocket.
    // Native reconnect: the preload is old and `cache:invalidate` events sent
    // during the gap were lost, so preferences and projects refetch too.
    // `cancelRefetch: false`: a query whose request waited for this socket is
    // already loading and is not sent twice.
    if (firstConnect && hasPreloadedData()) {
      logger.info('WebSocket connected, invalidating dynamic queries')
      queryClient.invalidateQueries(
        {
          predicate: query => {
            const key = query.queryKey[0]
            return (
              key !== 'projects' &&
              key !== 'preferences' &&
              key !== 'ui-state' &&
              key !== 'chat'
            )
          },
        },
        { cancelRefetch: false }
      )
    } else if (!firstConnect) {
      logger.info('WebSocket reconnected, invalidating server queries')
      // 'ui-state' is owned by this client; 'chat' is refreshed below.
      queryClient.invalidateQueries(
        {
          predicate: query => {
            const key = query.queryKey[0]
            return key !== 'ui-state' && key !== 'chat'
          },
        },
        { cancelRefetch: false }
      )
    } else {
      logger.warn(
        'WebSocket connected without preloaded data, invalidating all queries'
      )
      queryClient.invalidateQueries(undefined, { cancelRefetch: false })
    }

    // Native desktop keeps its shell across remote socket drops, so a run
    // that finished during the gap would stay "sending" (no reload resync).
    // Queued prompts that ran during the gap would stay listed too.
    if (isNativeApp()) {
      void refreshRunStates(queryClient, { invalidateSessions: true })
      if (!firstConnect) void refreshQueuedMessages()
    }
  }, [wsConnected, queryClient, webBackend])

  // Same resync for every enabled remote server in native multi-server mode.
  useEffect(
    () =>
      // The adapter holds this server's live events until the resync settles,
      // and the server shows as `syncing` meanwhile.
      serverConnectionManager.onRemoteReconnect(serverId =>
        resyncAfterReconnect(queryClient, serverId)
      ),
    [queryClient]
  )

  // A server sends ws:resync when this client lagged and events were skipped
  // on a socket that stays open, so the reconnect resync above never runs.
  useEffect(() => {
    let unlisten: (() => void) | undefined
    void listen('ws:resync', () => {
      void refreshRunStates(queryClient, { invalidateSessions: true })
      void refreshQueuedMessages()
    }).then(fn => {
      unlisten = fn
    })
    return () => unlisten?.()
  }, [queryClient])

  // Run-state events can be missed while the window is hidden or the socket
  // silently stalls. Resync from the backend snapshot when the user comes back.
  useEffect(() => {
    const onFocus = () => refreshRunStatesOnFocus(queryClient)
    const onVisibility = () => {
      if (document.visibilityState === 'visible') onFocus()
    }
    window.addEventListener('focus', onFocus)
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      window.removeEventListener('focus', onFocus)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [queryClient])

  // Add native-app class to body for desktop-only CSS (cursor, user-select, etc.)
  useEffect(() => {
    if (isDesktopWindow()) {
      document.body.classList.add('native-app')
    }
  }, [])

  // Pause animations when window loses focus to save GPU
  useEffect(() => {
    const onBlur = () =>
      document.documentElement.classList.add('window-blurred')
    const onFocus = () =>
      document.documentElement.classList.remove('window-blurred')
    window.addEventListener('blur', onBlur)
    window.addEventListener('focus', onFocus)
    return () => {
      window.removeEventListener('blur', onBlur)
      window.removeEventListener('focus', onFocus)
    }
  }, [])

  // MCP servers can change outside Jean (e.g. `claude mcp add` or `/mcp` sign-in
  // in an external terminal). Re-read the config files when the window gets focus.
  useEffect(() => {
    const onFocus = () => invalidateMcpServers()
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [])

  const [cliCheckReady, setCliCheckReady] = useState(false)
  useEffect(() => {
    // The phone app has no local machine whose CLIs could be checked.
    if (!isNativeApp() || !hasLocalMachine()) return
    return scheduleIdleWork(() => setCliCheckReady(true), 2000)
  }, [])

  // Check CLI installation status after the first paint.
  // Include every AI backend Jean supports so remote hosts that only have
  // Grok/Pi/etc. are not treated as "setup incomplete".
  const nativeCli = cliCheckReady && isNativeApp()
  const { data: claudeStatus, isLoading: isClaudeStatusLoading } =
    useClaudeCliStatus({ enabled: nativeCli })
  const { data: codexStatus, isLoading: isCodexStatusLoading } =
    useCodexCliStatus({ enabled: nativeCli })
  useCodexCodeModeHostRepair(nativeCli && !!codexStatus?.installed)
  const { data: opencodeStatus, isLoading: isOpencodeStatusLoading } =
    useOpencodeCliStatus({ enabled: nativeCli })
  const { data: cursorStatus, isLoading: isCursorStatusLoading } =
    useCursorCliStatus({ enabled: nativeCli })
  const { data: piStatus, isLoading: isPiStatusLoading } = usePiCliStatus({
    enabled: nativeCli,
  })
  const { data: commandcodeStatus, isLoading: isCommandcodeStatusLoading } =
    useCommandCodeCliStatus({ enabled: nativeCli })
  const { data: grokStatus, isLoading: isGrokStatusLoading } = useGrokCliStatus(
    { enabled: nativeCli }
  )
  const { data: kimiStatus, isLoading: isKimiStatusLoading } = useKimiCliStatus(
    { enabled: nativeCli }
  )
  const { data: ghStatus, isLoading: isGhStatusLoading } = useGhCliStatus({
    enabled: nativeCli,
  })

  // Check CLI authentication status (only when installed)
  const { data: claudeAuth, isLoading: isClaudeAuthLoading } = useClaudeCliAuth(
    { enabled: nativeCli && !!claudeStatus?.installed }
  )
  const { data: codexAuth, isLoading: isCodexAuthLoading } = useCodexCliAuth({
    enabled: nativeCli && !!codexStatus?.installed,
  })
  const { data: opencodeAuth, isLoading: isOpencodeAuthLoading } =
    useOpencodeCliAuth({
      enabled: nativeCli && !!opencodeStatus?.installed,
    })
  const { data: cursorAuth, isLoading: isCursorAuthLoading } = useCursorCliAuth(
    {
      enabled: nativeCli && !!cursorStatus?.installed,
    }
  )
  const { data: piAuth, isLoading: isPiAuthLoading } = usePiCliAuth({
    enabled: nativeCli && !!piStatus?.installed,
  })
  const { data: commandcodeAuth, isLoading: isCommandcodeAuthLoading } =
    useCommandCodeCliAuth({
      enabled: nativeCli && !!commandcodeStatus?.installed,
    })
  const { data: grokAuth, isLoading: isGrokAuthLoading } = useGrokCliAuth({
    enabled: nativeCli && !!grokStatus?.installed,
  })
  const { data: kimiAuth, isLoading: isKimiAuthLoading } = useKimiCliAuth({
    enabled: nativeCli && !!kimiStatus?.installed,
  })
  const { data: ghAuth, isLoading: isGhAuthLoading } = useGhCliAuth({
    enabled: nativeCli && !!ghStatus?.installed,
  })

  // Show onboarding if no AI backend is ready. GitHub CLI is optional.
  // Only in native app - pure web access uses the host's already-setup CLIs.
  useEffect(() => {
    if (!isNativeApp()) return
    if (!cliCheckReady) return

    const onboarding = useUIStore.getState()
    const prefs = queryClient.getQueryData<AppPreferences>(['preferences'])
    // WSL mode only applies to the local Windows shell, not remote servers.
    const requiresWslChoice = !!(
      isLocalBackend() &&
      isWindows &&
      prefs &&
      !prefs.wsl_mode_chosen
    )
    const action = getStartupOnboardingAction({
      aiStatuses: [
        claudeStatus,
        codexStatus,
        opencodeStatus,
        cursorStatus,
        piStatus,
        commandcodeStatus,
        grokStatus,
        kimiStatus,
      ],
      aiAuth: [
        claudeAuth,
        codexAuth,
        opencodeAuth,
        cursorAuth,
        piAuth,
        commandcodeAuth,
        grokAuth,
        kimiAuth,
      ],
      ghStatus,
      ghAuth,
      onboardingOpen: onboarding.onboardingOpen,
      onboardingDismissed: onboarding.onboardingDismissed,
      onboardingManuallyTriggered: onboarding.onboardingManuallyTriggered,
      requiresWslChoice,
      hasRemoteServer: getRemoteConnections().length > 0,
    })

    if (action === 'wait' || action === 'none') return

    if (action === 'ready') {
      if (prefs && !prefs.has_seen_feature_tour) {
        onboarding.setFeatureTourOpen(true)
      }
      return
    }

    if (action === 'close') {
      onboarding.setOnboardingOpen(false)
      if (prefs && !prefs.has_seen_feature_tour) {
        onboarding.setFeatureTourOpen(true)
      }
      return
    }

    if (requiresWslChoice) {
      logger.info('Windows WSL mode not chosen, showing onboarding')
      onboarding.setOnboardingOpen(true)
      return
    }

    logger.info('CLI setup needed, showing onboarding', {
      claudeInstalled: claudeStatus?.installed,
      codexInstalled: codexStatus?.installed,
      opencodeInstalled: opencodeStatus?.installed,
      cursorInstalled: cursorStatus?.installed,
      piInstalled: piStatus?.installed,
      commandcodeInstalled: commandcodeStatus?.installed,
      grokInstalled: grokStatus?.installed,
      kimiInstalled: kimiStatus?.installed,
      ghInstalled: ghStatus?.installed,
      claudeAuth: claudeAuth?.authenticated,
      codexAuth: codexAuth?.authenticated,
      opencodeAuth: opencodeAuth?.authenticated,
      cursorAuth: cursorAuth?.authenticated,
      piAuth: piAuth?.authenticated,
      commandcodeAuth: commandcodeAuth?.authenticated,
      grokAuth: grokAuth?.authenticated,
      kimiAuth: kimiAuth?.authenticated,
      ghAuth: ghAuth?.authenticated,
    })
    onboarding.setOnboardingOpen(true)
  }, [
    claudeStatus,
    codexStatus,
    opencodeStatus,
    cursorStatus,
    piStatus,
    commandcodeStatus,
    grokStatus,
    kimiStatus,
    ghStatus,
    claudeAuth,
    codexAuth,
    opencodeAuth,
    cursorAuth,
    piAuth,
    commandcodeAuth,
    grokAuth,
    kimiAuth,
    ghAuth,
    isClaudeStatusLoading,
    isCodexStatusLoading,
    isOpencodeStatusLoading,
    isCursorStatusLoading,
    isPiStatusLoading,
    isCommandcodeStatusLoading,
    isGrokStatusLoading,
    isKimiStatusLoading,
    isGhStatusLoading,
    isClaudeAuthLoading,
    isCodexAuthLoading,
    isOpencodeAuthLoading,
    isCursorAuthLoading,
    isPiAuthLoading,
    isCommandcodeAuthLoading,
    isGrokAuthLoading,
    isKimiAuthLoading,
    isGhAuthLoading,
    cliCheckReady,
    platformVersion,
    queryClient,
  ])

  // Show feature tour after CLI onboarding completes (first launch or manual trigger)
  // react-doctor-disable-next-line react-doctor/effect-needs-cleanup -- tourTimer is cleared in the returned cleanup
  useEffect(() => {
    let wasOpen = useUIStore.getState().onboardingOpen
    let tourTimer: ReturnType<typeof setTimeout> | undefined
    const unsub = useUIStore.subscribe(state => {
      const isOpen = state.onboardingOpen
      const prevWasOpen = wasOpen
      wasOpen = isOpen // Update FIRST to prevent re-entrant loops from synchronous setState
      if (prevWasOpen && !isOpen) {
        const store = useUIStore.getState()
        // Don't show feature tour if user dismissed onboarding without completing setup
        if (store.onboardingDismissed) {
          store.setOnboardingManuallyTriggered(false)
        } else {
          const manuallyTriggered = store.onboardingManuallyTriggered
          const prefs = queryClient.getQueryData<AppPreferences>([
            'preferences',
          ])
          if (manuallyTriggered || (prefs && !prefs.has_seen_feature_tour)) {
            store.setOnboardingManuallyTriggered(false)
            clearTimeout(tourTimer)
            tourTimer = setTimeout(() => {
              useUIStore.getState().setFeatureTourOpen(true)
            }, 300)
          }
        }
      }
    })
    return () => {
      unsub()
      clearTimeout(tourTimer)
    }
  }, [queryClient])

  // Kill all terminals on page refresh/close (backup for Rust-side cleanup)
  useEffect(() => {
    if (!isNativeApp() || webBackend || !hasLocalMachine()) return

    const handleBeforeUnload = () => {
      if (isConnectionSwitchPending()) return
      // Best-effort sync cleanup for refresh scenarios
      // Note: async operations may not complete, but Rust-side RunEvent::Exit
      // will handle proper cleanup on app quit
      invoke('kill_all_terminals').catch(() => {
        /* noop */
      })
    }
    window.addEventListener('beforeunload', handleBeforeUnload)
    return () => window.removeEventListener('beforeunload', handleBeforeUnload)
  }, [webBackend])

  // Stable install/relaunch for event listeners — always latest without re-subscribing.
  const onInstallAppUpdate = useEffectEvent(
    (update: NonNullable<typeof pendingUpdateRef.current>) => {
      void installAppUpdate(update)
    }
  )
  const onRelaunchApp = useEffectEvent(() => {
    void relaunchApp()
  })

  // Initialize command system and cleanup on app startup
  useEffect(() => {
    logger.info('🚀 Frontend application starting up')
    initializeCommandSystem()
    logger.debug('Command system initialized')

    // Example of logging with context
    logger.info('App environment', {
      isDev: import.meta.env.DEV,
      mode: import.meta.env.MODE,
    })

    // Auto-updater logic - check for updates 5 seconds after app loads
    // (native shell only; web clients use useServerUpdateCheck → host check)
    const checkForUpdates = async () => {
      // Phone apps update through their store.
      if (!isNativeApp() || !hasLocalMachine()) return
      const ui = useUIStore.getState()
      // Don't re-offer while deferred, downloading, or already installed (#507)
      if (
        !shouldOfferUpdateCheck({
          pendingUpdateVersion: ui.pendingUpdateVersion,
          updateReadyVersion: ui.updateReadyVersion,
          isUpdateInstalling: ui.isUpdateInstalling,
        })
      ) {
        return
      }

      try {
        const update = await nativeInvoke<AppUpdate | null>('updater_check')
        if (update) {
          // Re-check guards after the async network call — install may have started
          const after = useUIStore.getState()
          if (
            !shouldOfferUpdateCheck({
              pendingUpdateVersion: after.pendingUpdateVersion,
              updateReadyVersion: after.updateReadyVersion,
              isUpdateInstalling: after.isUpdateInstalling,
            })
          ) {
            return
          }

          logger.info(`Update available: ${update.version}`)
          pendingUpdateRef.current = update
          useUIStore
            .getState()
            .setUpdateModalVersion(
              update.version,
              normalizeReleaseNotes(update.notes),
              update.manual
            )
        }
      } catch (checkError) {
        logger.error(`Update check failed: ${String(checkError)}`)
        // Silent fail for update checks - don't bother user with network issues
      }
    }

    // Listen for install trigger from title bar indicator / modal
    const handleInstallPending = () => {
      const ui = useUIStore.getState()
      const action = resolveInstallPendingAction({
        updateReadyVersion: ui.updateReadyVersion,
        isUpdateInstalling: ui.isUpdateInstalling,
        hasPendingUpdateObject: Boolean(pendingUpdateRef.current),
      })
      if (action === 'relaunch') {
        onRelaunchApp()
        return
      }
      if (action === 'install' && pendingUpdateRef.current) {
        onInstallAppUpdate(pendingUpdateRef.current)
        return
      }
      // Already downloading — ignore duplicate install triggers (#507)
      if (ui.isUpdateInstalling) return

      // Web / remote: ask the host to install (desktop event or jean-server binary)
      const version = ui.pendingUpdateVersion || ui.updateModalVersion
      if (!version) {
        logger.warn(
          'install-pending-update fired with no version or update object'
        )
        return
      }
      void import('@/hooks/useServerUpdateCheck').then(
        ({ applyServerUpdate }) => applyServerUpdate(version)
      )
    }
    window.addEventListener('install-pending-update', handleInstallPending)

    // Listen for update object from manual "Check for Updates" menu
    const handleUpdateAvailable = (e: Event) => {
      pendingUpdateRef.current = (e as CustomEvent<AppUpdate>).detail
    }
    window.addEventListener('update-available', handleUpdateAvailable)

    interface ResumableSession {
      session_id: string
      worktree_id: string
      run_id: string
      user_message: string
      resumable: boolean
      execution_mode: string | null
      started_at: number
    }

    const cancelIdleStartupWork = scheduleIdleWork(() => {
      // Preload notification sounds after the shell is interactive.
      const prefs = queryClient.getQueryData<AppPreferences>(['preferences'])
      preloadAllSounds({
        webAccessSoundsEnabled: prefs?.web_access_sounds_enabled ?? true,
      })

      if (
        isNativeApp() &&
        !webBackend &&
        hasLocalMachine() &&
        !isConnectionSwitchPending()
      ) {
        // Kill any orphaned terminals from previous native app session/reload.
        // Web access clients must not kill server-owned terminals when their
        // browser tab reloads, sleeps, or is discarded.
        invoke<number>('kill_all_terminals')
          .then(killed => {
            if (killed > 0) {
              logger.info(
                `Cleaned up ${killed} orphaned terminal(s) from previous session`
              )
            }
          })
          .catch(error => {
            logger.warn('Failed to cleanup orphaned terminals', { error })
          })
      }

      // Recovery files and detached runs belong to a local machine.
      if (hasLocalMachine()) {
        // Clean up old recovery files on startup.
        cleanupOldFiles().catch(error => {
          logger.warn('Failed to cleanup old recovery files', { error })
        })

        // Check for and resume any detached sessions that are still running.
        invoke<ResumableSession[]>('check_resumable_sessions')
          .then(async resumable => {
            if (!hasPreloadedData()) {
              queryClient.invalidateQueries({ queryKey: chatQueryKeys.all })
            }

            if (resumable.length === 0) return

            logger.info('Found resumable sessions', { count: resumable.length })

            for (const session of resumable) {
              logger.info('Resuming session', {
                session_id: session.session_id,
                worktree_id: session.worktree_id,
              })
              const store = useChatStore.getState()
              store.addSendingSession(
                session.session_id,
                session.started_at * 1000,
                false
              )

              let sessionSnapshot = queryClient.getQueryData<Session>(
                chatQueryKeys.session(session.session_id)
              )
              let worktreePath = store.getWorktreePath(session.worktree_id)
              if (!worktreePath) {
                try {
                  const worktree = await invoke<{ path: string }>(
                    'get_worktree',
                    {
                      worktreeId: session.worktree_id,
                    }
                  )
                  if (worktree.path) {
                    worktreePath = worktree.path
                    store.registerWorktreePath(
                      session.worktree_id,
                      worktree.path
                    )
                  }
                } catch (error) {
                  logger.warn(
                    'Failed to resolve worktree path for resumable run',
                    {
                      session_id: session.session_id,
                      worktree_id: session.worktree_id,
                      error,
                    }
                  )
                }
              }
              if (worktreePath) {
                try {
                  sessionSnapshot = await invoke<Session>('get_session', {
                    sessionId: session.session_id,
                    worktreeId: session.worktree_id,
                    worktreePath,
                    previewToolOutputs: true,
                    holdBackSubagentCalls: true,
                  })
                  queryClient.setQueryData(
                    chatQueryKeys.session(session.session_id),
                    sessionSnapshot
                  )
                } catch (error) {
                  logger.warn(
                    'Failed to load session snapshot for resumable run',
                    {
                      session_id: session.session_id,
                      error,
                    }
                  )
                }
              }

              const lastMsg = sessionSnapshot?.messages.at(-1)
              if (
                lastMsg?.role === 'assistant' &&
                lastMsg.id.startsWith('running-')
              ) {
                let snapshotContent = lastMsg.content
                if (!snapshotContent && lastMsg.content_blocks?.length) {
                  const textParts: string[] = []
                  for (const block of lastMsg.content_blocks) {
                    if (block.type === 'text') {
                      textParts.push(block.text)
                    }
                  }
                  snapshotContent = textParts.join('')
                }

                // Before the seed, or the hydrate below appends it again.
                flushPendingStream(session.session_id)
                if (snapshotContent) {
                  const existingContent =
                    store.streamingContents[session.session_id] ?? ''
                  if (!existingContent.startsWith(snapshotContent)) {
                    store.setStreamingContent(
                      session.session_id,
                      snapshotContent + existingContent
                    )
                  }
                }

                // All backends need snapshot dedupe: Grok/Pi/Kimi re-emit tool
                // updates and resume tails from the start of the run log. Without
                // this, web reconnect while a turn is running doubles the stream.
                hydrateRunningSnapshot(session.session_id, lastMsg, {
                  allowWhileSending: true,
                  dedupeReplayedOutput: true,
                })

                queryClient.setQueryData<Session>(
                  chatQueryKeys.session(session.session_id),
                  old =>
                    old
                      ? {
                          ...old,
                          messages: old.messages.filter(
                            m => m.id !== lastMsg.id
                          ),
                        }
                      : old
                )
              }

              if (session.execution_mode) {
                store.setExecutingMode(
                  session.session_id,
                  session.execution_mode as 'plan' | 'build' | 'yolo'
                )
              }
              invoke('resume_session', {
                sessionId: session.session_id,
                worktreeId: session.worktree_id,
              }).catch(error => {
                logger.error('Failed to resume session', {
                  session_id: session.session_id,
                  error,
                })
                useChatStore.getState().removeSendingSession(session.session_id)
              })
            }
          })
          .catch(error => {
            logger.error('Failed to check resumable sessions', { error })
          })
      }

      clearConnectionSwitch()
    }, 2500)

    // Check for updates 5 seconds after app loads, then every 30 minutes
    const updateTimer = setTimeout(checkForUpdates, 5000)
    const updateInterval = setInterval(checkForUpdates, 30 * 60 * 1000)
    return () => {
      cancelIdleStartupWork()
      clearTimeout(updateTimer)
      clearInterval(updateInterval)
      window.removeEventListener('install-pending-update', handleInstallPending)
      window.removeEventListener('update-available', handleUpdateAvailable)
    }
  }, [webBackend, queryClient])

  // Web clients request desktop install via apply_server_update → this event.
  // Only the *host* native shell should run the desktop updater. listenLocal:
  // `listen` also receives this event from remote servers, and a desktop that
  // has another Jean desktop as a remote would then update itself.
  useEffect(() => {
    if (!isNativeApp()) return
    let unlisten: (() => void) | undefined
    listenLocal<{ version?: string }>('host:install-desktop-update', () => {
      if (!isLocalBackend() || !hasLocalMachine()) return
      void runNativeDesktopUpdateInstall()
    }).then(fn => {
      unlisten = fn
    })
    return () => unlisten?.()
  }, [runNativeDesktopUpdateInstall])

  // Show loading screen while preloading initial data (web view only).
  // QuitConfirmationDialog stays mounted so X/quit can still confirm or
  // destroy the native window while the overlay is up.
  //
  // When HTTP preload succeeds we render the shell immediately — invokes queue
  // until the WebSocket finishes connecting (started in parallel). Only block
  // on WS when preload failed and we have nothing to show.
  const blockOnWs =
    webBackend && !wsConnected && !wsAuthError && !hasPreloadedData()
  // A start with a saved cache renders the last known data at once; preload
  // and the socket update it when they arrive. Only a first run waits.
  const hasCachedProjects =
    queryClient.getQueryData(projectsQueryKeys.list()) !== undefined

  // A browser session that has not authenticated yet has nothing to show
  // behind the sign-in prompt. Render it alone instead of booting the whole
  // app underneath and covering it with an overlay. Native remote clients keep
  // the overlay: their local UI stays usable while a remote is unreachable.
  if (webBackend && wsAuthError && !getActiveRemoteConnection()) {
    return (
      <>
        <WsAuthErrorOverlay />
        <NetworkOfflineScreen />
      </>
    )
  }

  const waitingForStartupData =
    isRestoring || ((isPreloading || blockOnWs) && !hasCachedProjects)

  if (waitingForStartupData) {
    return (
      <>
        <JeanLoadingScreen />
        {webBackend && <WsAuthErrorOverlay />}
        <NetworkOfflineScreen />
        {isDesktopWindow() && <QuitConfirmationDialog />}
      </>
    )
  }

  return (
    <ErrorBoundary>
      <ThemeProvider>
        <MainWindow />
        {webBackend &&
          (webReconnecting || wsCheckingConnection) &&
          // A phone keeps the last data under a small sign; elsewhere the
          // logo screen, as at startup, so a reconnect looks the same.
          (isMobile || isJeanMobileShell() ? (
            <ReconnectingPill />
          ) : (
            <JeanLoadingScreen logo onTop />
          ))}
        {webBackend && <WsAuthErrorOverlay />}
        <NetworkOfflineScreen />
        {/* App-level dialog so quit confirmation wins over loading overlay
            even if MainWindow's copy is covered / not yet mounted. */}
        {isDesktopWindow() && <QuitConfirmationDialog />}
        {isJeanMobileShell() && <MobilePairing />}
      </ThemeProvider>
    </ErrorBoundary>
  )
}

export default App
