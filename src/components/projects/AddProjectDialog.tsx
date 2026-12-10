import {
  useCallback,
  useEffect,
  useEffectEvent,
  useMemo,
  useState,
} from 'react'
import { isLocalBackend, isNativeApp } from '@/lib/environment'
import { invokeForServer } from '@/lib/transport'
import { FolderOpen, FolderPlus, Globe } from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Kbd } from '@/components/ui/kbd'
import { useProjectsStore } from '@/store/projects-store'
import { useAddProject, useInitProject } from '@/services/projects'
import { DirectoryBrowser } from '@/components/projects/DirectoryBrowser'
import { ServerTargetSelect } from './ServerTargetSelect'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { parseServerResourceKey } from '@/lib/server-resource'
import {
  useActiveConnectionId,
  useRemoteConnections,
} from '@/lib/remote-connections'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { isClientMacOS } from '@/lib/platform'
import { shouldUseDirectoryBrowser } from './project-dialog-routing'
import {
  buildProjectDestination,
  getLastProjectDestination,
  rememberProjectDestination,
} from '@/lib/project-destination'

export function AddProjectDialog() {
  const {
    addProjectDialogOpen,
    addProjectParentFolderId,
    selectedProjectId,
    setAddProjectDialogOpen,
  } = useProjectsStore()
  const addProject = useAddProject()
  const initProject = useInitProject()
  const [browserMode, setBrowserMode] = useState<'select' | 'save' | null>(null)
  const parentServerId = addProjectParentFolderId
    ? parseServerResourceKey(addProjectParentFolderId)?.serverId
    : undefined
  const activeConnectionId = useActiveConnectionId()
  const selectedProjectServerId = selectedProjectId
    ? parseServerResourceKey(selectedProjectId)?.serverId
    : undefined
  // The phone app has no local machine: add projects to the first server.
  const firstRemoteId = useRemoteConnections()[0]?.id
  const currentServerId =
    parentServerId ??
    selectedProjectServerId ??
    (hasLocalMachine() ? activeConnectionId : firstRemoteId) ??
    LOCAL_SERVER_ID
  const [targetServerId, setTargetServerId] = useState(currentServerId)
  const effectiveServerId = parentServerId ?? targetServerId
  const lastDestination = useMemo(
    () => getLastProjectDestination(effectiveServerId),
    [addProjectDialogOpen, effectiveServerId]
  )

  useEffect(() => {
    if (addProjectDialogOpen) {
      setTargetServerId(currentServerId)
    }
  }, [addProjectDialogOpen, currentServerId])

  const handleCloneRemote = useCallback(() => {
    const { openCloneModal } = useProjectsStore.getState()
    openCloneModal()
  }, [])

  const isPending = addProject.isPending || initProject.isPending

  const handleAddExisting = useCallback(async () => {
    // The rfd-backed native folder picker aborted Jean on macOS in issue #734.
    // DirectoryBrowser provides the same selection without the AppKit path.
    if (
      shouldUseDirectoryBrowser({
        isLocalBackend: isLocalBackend(),
        isClientMacOS,
        isLocalTarget: effectiveServerId === LOCAL_SERVER_ID,
      })
    ) {
      setBrowserMode('select')
      return
    }

    try {
      const { nativeInvoke } = await import('@/lib/native-bridge')
      const selected = await nativeInvoke<string | null>('dialog_open', {
        directory: true,
        title: 'Select a git repository',
      })

      if (selected && typeof selected === 'string') {
        try {
          await addProject.mutateAsync({
            path: selected,
            parentId: addProjectParentFolderId ?? undefined,
            serverId: isNativeApp() ? effectiveServerId : undefined,
          })
          setAddProjectDialogOpen(false)
        } catch (error) {
          // Check if error is "not a git repository"
          const errorMessage =
            typeof error === 'string'
              ? error
              : error instanceof Error
                ? error.message
                : ''

          if (
            errorMessage.includes('not a git repository') ||
            errorMessage.includes("ambiguous argument 'HEAD'")
          ) {
            // Open the git init modal instead of showing toast
            // This handles both: folder without git, and git repo without commits
            const { openGitInitModal } = useProjectsStore.getState()
            openGitInitModal(selected, effectiveServerId)
          }
          // Other errors are handled by mutation's onError (shows toast)
        }
      }
    } catch (error) {
      // User cancelled - don't show error
      if (error instanceof Error && error.message.includes('cancel')) {
        return
      }
      // Other errors handled by mutation
    }
  }, [
    addProject,
    addProjectParentFolderId,
    effectiveServerId,
    setAddProjectDialogOpen,
  ])

  const handleInitNew = useCallback(async () => {
    if (
      shouldUseDirectoryBrowser({
        isLocalBackend: isLocalBackend(),
        isClientMacOS,
        isLocalTarget: effectiveServerId === LOCAL_SERVER_ID,
      })
    ) {
      setBrowserMode('save')
      return
    }

    try {
      // Use save dialog to let user pick location and name for new project
      const { nativeInvoke } = await import('@/lib/native-bridge')
      const selected = await nativeInvoke<string | null>('dialog_save', {
        title: 'Create new project',
        defaultPath: lastDestination
          ? buildProjectDestination(lastDestination, 'my-project')
          : 'my-project',
      })

      if (selected && typeof selected === 'string') {
        rememberProjectDestination(effectiveServerId, selected)
        // Check if git identity is configured before init (commit requires it)
        try {
          const identity = await invokeForServer<{
            name: string | null
            email: string | null
          }>(effectiveServerId, 'check_git_identity')
          if (!identity.name || !identity.email) {
            // Identity not configured - route through GitInitModal which handles identity setup
            const { openGitInitModal } = useProjectsStore.getState()
            openGitInitModal(selected, effectiveServerId)
            return
          }
        } catch {
          // If check fails, try anyway and let the error surface naturally
        }

        await initProject.mutateAsync({
          path: selected,
          parentId: addProjectParentFolderId ?? undefined,
          serverId: isNativeApp() ? effectiveServerId : undefined,
        })
        setAddProjectDialogOpen(false)
      }
    } catch (error) {
      // User cancelled - don't show error
      if (error instanceof Error && error.message.includes('cancel')) {
        return
      }
      // Other errors handled by mutation
    }
  }, [
    initProject,
    addProjectParentFolderId,
    effectiveServerId,
    lastDestination,
    setAddProjectDialogOpen,
  ])

  const handleBrowserOpenChange = useCallback((open: boolean) => {
    if (!open) setBrowserMode(null)
  }, [])

  const handleBrowserSelect = useCallback(
    async (selected: string) => {
      if (browserMode === 'select') {
        try {
          await addProject.mutateAsync({
            path: selected,
            parentId: addProjectParentFolderId ?? undefined,
            serverId: isNativeApp() ? effectiveServerId : undefined,
          })
          setAddProjectDialogOpen(false)
          setBrowserMode(null)
        } catch (error) {
          const errorMessage =
            typeof error === 'string'
              ? error
              : error instanceof Error
                ? error.message
                : ''

          if (
            errorMessage.includes('not a git repository') ||
            errorMessage.includes("ambiguous argument 'HEAD'")
          ) {
            const { openGitInitModal } = useProjectsStore.getState()
            openGitInitModal(selected, effectiveServerId)
            setBrowserMode(null)
          }
        }
        return
      }

      if (browserMode === 'save') {
        rememberProjectDestination(effectiveServerId, selected)
        try {
          const identity = await invokeForServer<{
            name: string | null
            email: string | null
          }>(effectiveServerId, 'check_git_identity')
          if (!identity.name || !identity.email) {
            const { openGitInitModal } = useProjectsStore.getState()
            openGitInitModal(selected, effectiveServerId)
            setBrowserMode(null)
            return
          }
        } catch {
          // Ignore and let init flow surface errors
        }

        await initProject.mutateAsync({
          path: selected,
          parentId: addProjectParentFolderId ?? undefined,
          serverId: isNativeApp() ? effectiveServerId : undefined,
        })
        setAddProjectDialogOpen(false)
        setBrowserMode(null)
      }
    },
    [
      addProject,
      addProjectParentFolderId,
      browserMode,
      effectiveServerId,
      initProject,
      setAddProjectDialogOpen,
    ]
  )

  // Keyboard shortcuts: A = add existing, I = initialize new, C = clone
  const onAddProjectKeyDown = useEffectEvent((e: KeyboardEvent) => {
    // Don't intercept when another modal is on top
    const { gitInitModalOpen, cloneModalOpen } = useProjectsStore.getState()
    if (gitInitModalOpen || cloneModalOpen || browserMode !== null) return

    // Don't intercept when typing in an input field
    const target = e.target as HTMLElement
    if (
      target.tagName === 'INPUT' ||
      target.tagName === 'TEXTAREA' ||
      target.isContentEditable
    )
      return

    if (e.key === 'a' || e.key === 'A') {
      e.preventDefault()
      handleAddExisting()
    } else if (e.key === 'i' || e.key === 'I') {
      e.preventDefault()
      handleInitNew()
    } else if (e.key === 'c' || e.key === 'C') {
      e.preventDefault()
      handleCloneRemote()
    }
  })

  useEffect(() => {
    if (!addProjectDialogOpen || isPending) return
    const handleKeyDown = (e: KeyboardEvent) => onAddProjectKeyDown(e)
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [addProjectDialogOpen, isPending])

  return (
    <>
      {/*
        DirectoryBrowser is a sibling Dialog, not nested under New Project.
        Nested Radix dialogs trap focus poorly and have been implicated in
        WebView2 freezes when alt-tabbing on Windows (issue #575).
      */}
      <Dialog
        open={addProjectDialogOpen}
        onOpenChange={setAddProjectDialogOpen}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>New Project</DialogTitle>
            <DialogDescription>
              Add an existing git repository or create a new one.
            </DialogDescription>
          </DialogHeader>

          <div className="grid gap-3 py-4">
            <ServerTargetSelect
              value={effectiveServerId}
              onChange={setTargetServerId}
              disabled={isPending || parentServerId !== undefined}
            />
            <button
              type="button"
              onClick={handleAddExisting}
              disabled={isPending}
              className="flex items-start gap-4 rounded-lg border border-border p-4 text-left transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50"
            >
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-muted">
                <FolderOpen className="h-5 w-5 text-muted-foreground" />
              </div>
              <div className="flex-1 space-y-1">
                <p className="text-sm font-medium leading-none">
                  Add Existing Project
                </p>
                <p className="text-sm text-muted-foreground">
                  Select a git repository from your computer
                </p>
              </div>
              <Kbd className="mt-1 shrink-0">A</Kbd>
            </button>

            <button
              type="button"
              onClick={handleInitNew}
              disabled={isPending}
              className="flex items-start gap-4 rounded-lg border border-border p-4 text-left transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50"
            >
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-muted">
                <FolderPlus className="h-5 w-5 text-muted-foreground" />
              </div>
              <div className="flex-1 space-y-1">
                <p className="text-sm font-medium leading-none">
                  Initialize New Project
                </p>
                <p className="text-sm text-muted-foreground">
                  Create a new directory with git initialized
                </p>
              </div>
              <Kbd className="mt-1 shrink-0">I</Kbd>
            </button>

            <button
              type="button"
              onClick={handleCloneRemote}
              disabled={isPending}
              className="flex items-start gap-4 rounded-lg border border-border p-4 text-left transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50"
            >
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-muted">
                <Globe className="h-5 w-5 text-muted-foreground" />
              </div>
              <div className="flex-1 space-y-1">
                <p className="text-sm font-medium leading-none">
                  Clone from Remote
                </p>
                <p className="text-sm text-muted-foreground">
                  Clone a repository from a git URL
                </p>
              </div>
              <Kbd className="mt-1 shrink-0">C</Kbd>
            </button>
          </div>
        </DialogContent>
      </Dialog>

      <DirectoryBrowser
        open={browserMode !== null}
        onOpenChange={handleBrowserOpenChange}
        onSelect={handleBrowserSelect}
        mode={browserMode ?? 'select'}
        title={
          browserMode === 'save'
            ? 'Create new project'
            : 'Select existing project'
        }
        description={
          browserMode === 'save'
            ? 'Choose a parent directory and enter a new project folder name.'
            : 'Choose an existing git repository folder.'
        }
        defaultName={browserMode === 'save' ? 'my-project' : undefined}
        initialPath={browserMode === 'save' ? lastDestination : undefined}
        serverId={isNativeApp() ? effectiveServerId : undefined}
      />
    </>
  )
}
