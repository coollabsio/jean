import {
  Suspense,
  memo,
  useCallback,
  useEffect,
  useState,
  type RefObject,
} from 'react'
import { cn } from '@/lib/utils'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useProjects } from '@/services/projects'
import { useUIState } from '@/services/ui-state'
import { useUIStore } from '@/store/ui-store'
import { Button } from '@/components/ui/button'
import { Kbd } from '@/components/ui/kbd'
import { Plus } from '@/components/icons/reicon'
import { WelcomeProjectGrid } from './WelcomeProjectGrid'
import { isFolder } from '@/types/projects'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { scheduleIdleWork } from '@/lib/idle'
import { lazyWithPreload, preloadWhenIdle } from '@/lib/lazy-preload'
import { useIsMobile } from '@/hooks/use-mobile'
import { isDesktopWindow } from '@/lib/environment'
import { hasLocalMachine, isJeanMobileShell } from '@/lib/mobile-shell'
import { reconnectRemoteServer } from '@/lib/server-connections'
import { useRemoteConnections } from '@/lib/remote-connections'
import { RemoteConnectionsDialog } from '@/components/remote/RemoteConnectionsDialog'
import { JeanLoadingScreen } from '@/components/shared/JeanLoadingScreen'
import { ReconnectingPill } from './ReconnectingPill'
import {
  ServerOfflineView,
  useSyncingServer,
  useUnreachableServer,
} from './ServerOfflineView'

const ChatWindow = lazyWithPreload(() =>
  import('@/components/chat/ChatWindow').then(mod => ({
    default: mod.ChatWindow,
  }))
)

const ProjectCanvasView = lazyWithPreload(() => {
  const canvas = import('@/components/dashboard/ProjectCanvasView')
  // The canvas opens sessions in this modal. Request it right after the
  // canvas so it arrives next, without delaying the canvas.
  void import('@/components/chat/SessionChatModal').catch(() => undefined)
  return canvas.then(mod => ({ default: mod.ProjectCanvasView }))
})

const NewWorktreeDraftView = lazyWithPreload(() =>
  import('@/components/chat/NewWorktreeDraftView').then(mod => ({
    default: mod.NewWorktreeDraftView,
  }))
)

interface MainWindowContentProps {
  children?: React.ReactNode
  className?: string
  sidebarSwipeContainerRef?: RefObject<HTMLDivElement | null>
  sidebarSwipeIndicator?: {
    isSwiping: boolean
    translateX: number
    progress: number
  }
}

export const MainWindowContent = memo(function MainWindowContent({
  children,
  className,
  sidebarSwipeContainerRef,
  sidebarSwipeIndicator,
}: MainWindowContentProps) {
  const activeWorktreePath = useChatStore(state => state.activeWorktreePath)
  const activeWorktreeId = useChatStore(state => state.activeWorktreeId)
  const isMobile = useIsMobile()
  // The draft composer is desktop only; web access and the phone app never open it.
  const worktreeDraft = useUIStore(state =>
    isDesktopWindow() ? state.worktreeDraft : null
  )

  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const setAddProjectDialogOpen = useProjectsStore(
    state => state.setAddProjectDialogOpen
  )
  const { data: projects = [], isError: projectsLoadError } = useProjects()
  const { isError: uiStateLoadError } = useUIState()
  const uiStateInitialized = useUIStore(state => state.uiStateInitialized)
  const selectedProject = projects.find(
    project => project.id === selectedProjectId
  )
  // A remote server that is not reachable owns the open chat or project:
  // hide its cached data and show the server status instead.
  const shownResourceKey = activeWorktreePath
    ? activeWorktreeId
    : selectedProjectId
  const unreachable = useUnreachableServer(shownResourceKey)
  const syncing = useSyncingServer(shownResourceKey)
  // A phone keeps the last data, with a small sign, while a server that it
  // reached before reconnects (it drops on every resume). A first connect,
  // auth error or incompatible server still takes the whole view.
  const reconnectingServer =
    (isMobile || isJeanMobileShell()) &&
    unreachable?.status === 'connecting' &&
    unreachable.lastConnectedAt !== null
      ? unreachable
      : null
  const unreachableServer = reconnectingServer ? null : unreachable
  // Online again, but the open chat may still show data from before the drop.
  const syncingServer = isMobile || isJeanMobileShell() ? syncing : null
  const [backendCheckReady, setBackendCheckReady] = useState(false)
  const connections = useRemoteConnections()
  const [machinesOpen, setMachinesOpen] = useState(false)
  useEffect(() => scheduleIdleWork(() => setBackendCheckReady(true), 1500), [])
  // Switching between canvas and chat must not wait for the other view's chunk.
  useEffect(
    () => preloadWhenIdle([ChatWindow.preload, ProjectCanvasView.preload]),
    []
  )

  const realProjects = projects.filter(p => !isFolder(p))

  const showWelcome = !activeWorktreePath && !selectedProjectId && !children
  const shouldCheckBackends = backendCheckReady && showWelcome
  const { installedBackends, isLoading: backendsLoading } =
    useInstalledBackends({
      enabled: shouldCheckBackends,
    })
  const awaitingBackendCheck = showWelcome && !backendCheckReady
  // The phone app has no local machine whose agent CLIs it could set up.
  const setupIncomplete =
    hasLocalMachine() &&
    shouldCheckBackends &&
    !backendsLoading &&
    installedBackends.length === 0
  const needsMachine = !hasLocalMachine() && connections.length === 0
  // Startup restores the last project and session. Until that is done, the
  // welcome screen and project grid would only flash before the restored view.
  const restoringView =
    !uiStateInitialized &&
    !uiStateLoadError &&
    !projectsLoadError &&
    !needsMachine
  const showAddButton =
    showWelcome &&
    projects.length === 0 &&
    !projectsLoadError &&
    !setupIncomplete

  const handleProjectClick = useCallback((projectId: string) => {
    const { selectProject, expandProject } = useProjectsStore.getState()
    selectProject(projectId)
    expandProject(projectId)
  }, [])

  // Enter key opens add project dialog on welcome screen
  useEffect(() => {
    if (!showAddButton) return
    const handleKeyDown = (e: KeyboardEvent) => {
      // Don't intercept if a modal is open
      if (useUIStore.getState().featureTourOpen) return
      // Don't intercept Enter from input elements (e.g. preferences font size)
      const tag = (e.target as HTMLElement)?.tagName
      if (
        tag === 'INPUT' ||
        tag === 'TEXTAREA' ||
        (e.target as HTMLElement)?.isContentEditable
      )
        return
      if (e.key === 'Enter') {
        e.preventDefault()
        setAddProjectDialogOpen(true)
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [showAddButton, setAddProjectDialogOpen])

  const nonChatContent = unreachableServer ? (
    <ServerOfflineView server={unreachableServer} />
  ) : selectedProjectId && selectedProject ? (
    <Suspense
      fallback={
        <JeanLoadingScreen message={`Loading ${selectedProject.name}...`} />
      }
    >
      <ProjectCanvasView
        key={selectedProjectId}
        projectId={selectedProjectId}
        project={selectedProject}
      />
    </Suspense>
  ) : selectedProjectId ? (
    <JeanLoadingScreen />
  ) : children ? (
    children
  ) : restoringView ? (
    <JeanLoadingScreen />
  ) : projectsLoadError && projects.length === 0 ? (
    <div
      className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center font-sans"
      role="alert"
    >
      <h1 className="text-2xl font-bold text-foreground">
        Unable to load Jean projects
      </h1>
      <p className="text-sm text-muted-foreground">
        Check the projects sidebar for recovery details.
      </p>
    </div>
  ) : realProjects.length > 0 ? (
    <WelcomeProjectGrid
      projects={realProjects}
      onProjectClick={handleProjectClick}
      onAddProject={() => setAddProjectDialogOpen(true)}
    />
  ) : awaitingBackendCheck || backendsLoading ? (
    <JeanLoadingScreen />
  ) : (
    <div className="flex flex-1 flex-col items-center justify-center gap-6 font-sans">
      <h1 className="text-4xl font-bold text-foreground">Welcome to Jean!</h1>
      {needsMachine ? (
        <div className="flex flex-col items-center gap-3 px-6 text-center">
          <p className="text-sm text-muted-foreground">
            Add the Jean server on your computer to start. Find its address and
            token in Jean › Settings › Web Access.
          </p>
          <Button
            variant="outline"
            size="lg"
            onClick={() => setMachinesOpen(true)}
          >
            Add a machine
          </Button>
          <RemoteConnectionsDialog
            open={machinesOpen}
            onOpenChange={setMachinesOpen}
            showTrigger={false}
          />
        </div>
      ) : setupIncomplete ? (
        <div className="flex flex-col items-center gap-3">
          <p className="text-sm text-muted-foreground">
            Complete setup to start adding projects.
          </p>
          <Button
            variant="outline"
            size="lg"
            onClick={() =>
              useUIStore.setState({
                onboardingManuallyTriggered: true,
                onboardingDismissed: false,
                onboardingOpen: true,
              })
            }
          >
            Complete Setup
          </Button>
        </div>
      ) : (
        <Button
          variant="outline"
          size="lg"
          onClick={() => setAddProjectDialogOpen(true)}
        >
          <Plus className="mr-2 h-4 w-4" />
          Add Your First Project
          <Kbd className="ml-2">↵</Kbd>
        </Button>
      )}
    </div>
  )

  return (
    <div
      className={cn(
        'relative flex h-full w-full min-w-0 flex-col overflow-hidden bg-background',
        className
      )}
    >
      {sidebarSwipeIndicator?.isSwiping && (
        <div
          className="pointer-events-none absolute top-1/2 z-[60] flex -translate-y-1/2 items-center justify-center"
          style={{ left: sidebarSwipeIndicator.translateX - 8 }}
          data-testid="mobile-sidebar-swipe-indicator"
        >
          <div
            className="rounded-full bg-muted-foreground/30 transition-transform"
            style={{
              width: 8 + sidebarSwipeIndicator.progress * 24,
              height: 8 + sidebarSwipeIndicator.progress * 24,
              opacity: 0.3 + sidebarSwipeIndicator.progress * 0.7,
            }}
          />
        </div>
      )}
      {worktreeDraft ? (
        <div
          className="relative flex h-full w-full min-w-0 flex-col bg-background"
          data-testid="worktree-draft"
        >
          <Suspense fallback={<JeanLoadingScreen />}>
            <NewWorktreeDraftView
              key={worktreeDraft.projectId}
              sourceProjectId={worktreeDraft.projectId}
            />
          </Suspense>
        </div>
      ) : activeWorktreePath && !unreachableServer ? (
        <div
          ref={isMobile ? sidebarSwipeContainerRef : undefined}
          className="relative h-full w-full"
          data-testid="mobile-swipe-chat"
        >
          <div className="relative h-full min-h-0 w-full">
            <Suspense
              fallback={
                <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
                  Loading chat…
                </div>
              }
            >
              <ChatWindow />
            </Suspense>
          </div>
        </div>
      ) : (
        <div
          ref={isMobile ? sidebarSwipeContainerRef : undefined}
          className="relative flex h-full w-full min-w-0 flex-col bg-background"
          data-testid="mobile-swipe-open-sidebar"
        >
          {nonChatContent}
        </div>
      )}
      {reconnectingServer ? (
        <ReconnectingPill
          key={reconnectingServer.serverId}
          name={reconnectingServer.name}
          onRetry={() => reconnectRemoteServer(reconnectingServer.serverId)}
        />
      ) : syncingServer ? (
        <ReconnectingPill
          key={syncingServer.serverId}
          name={syncingServer.name}
          syncing
        />
      ) : null}
    </div>
  )
})

export default MainWindowContent
