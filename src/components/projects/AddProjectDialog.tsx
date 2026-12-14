import {
  useCallback,
  useEffect,
  useEffectEvent,
  useMemo,
  useState,
} from 'react'
import { toast } from 'sonner'
import { isNativeApp } from '@/lib/environment'
import { invokeForServer } from '@/lib/transport'
import {
  AlertCircle,
  Check,
  FolderOpen,
  FolderPlus,
  Globe,
  Loader2,
  type LucideIcon,
} from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { BetaBadge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Kbd } from '@/components/ui/kbd'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'
import { useProjectsStore } from '@/store/projects-store'
import {
  useAddProject,
  useCloneProject,
  useInitProject,
} from '@/services/projects'
import { ServerTargetSelect } from './ServerTargetSelect'
import { FolderPicker } from './FolderPicker'
import { FOLDER_DIALOG_CONTENT_CLASS } from './DirectoryBrowser'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { parseServerResourceKey } from '@/lib/server-resource'
import {
  useActiveConnectionId,
  useRemoteConnections,
} from '@/lib/remote-connections'
import { hasLocalMachine } from '@/lib/mobile-shell'
import {
  buildProjectDestination,
  getLastProjectDestination,
  rememberProjectDestination,
} from '@/lib/project-destination'
import {
  buildCloneUrl,
  stripProviderHost,
  type GitProvider,
} from '@/lib/git-provider'

type NewProjectTab = 'add' | 'init' | 'clone'

const TAB_INFO: Record<
  NewProjectTab,
  {
    label: string
    icon: LucideIcon
    shortcut: string
    description: string
    action: string
  }
> = {
  add: {
    label: 'Existing',
    icon: FolderOpen,
    shortcut: 'A',
    description: 'Open an existing git repository folder.',
    action: 'Add project',
  },
  init: {
    label: 'Initialize',
    icon: FolderPlus,
    shortcut: 'I',
    description: 'Create a new folder with git initialized.',
    action: 'Create project',
  },
  clone: {
    label: 'Clone',
    icon: Globe,
    shortcut: 'C',
    description: 'Clone a remote git repository into a folder.',
    action: 'Clone',
  },
}
const TABS = (Object.keys(TAB_INFO) as NewProjectTab[]).map(value => ({
  value,
  ...TAB_INFO[value],
}))

const DEFAULT_PROJECT_NAME = 'my-project'

/** Extract a repository name from a git URL (strips .git suffix) */
export function extractRepoName(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, '')
  const lastSegment = trimmed.split('/').pop() ?? trimmed.split(':').pop() ?? ''
  return lastSegment.replace(/\.git$/, '')
}

function errorText(error: unknown): string {
  if (typeof error === 'string') return error
  return error instanceof Error ? error.message : ''
}

function isNotGitRepositoryError(error: unknown): boolean {
  const message = errorText(error)
  return (
    message.includes('not a git repository') ||
    message.includes("ambiguous argument 'HEAD'")
  )
}

export function AddProjectDialog() {
  const {
    addProjectDialogOpen,
    addProjectParentFolderId,
    selectedProjectId,
    setAddProjectDialogOpen,
  } = useProjectsStore()
  const addProject = useAddProject()
  const initProject = useInitProject()
  const cloneProject = useCloneProject()

  const [tab, setTab] = useState<NewProjectTab>('add')
  const [currentPath, setCurrentPath] = useState<string | null>(null)
  const [initName, setInitName] = useState(DEFAULT_PROJECT_NAME)
  const [provider, setProvider] = useState<GitProvider>('github')
  const [url, setUrl] = useState('')
  // null = follow the repository name.
  const [cloneName, setCloneName] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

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
    // Re-read the saved destination each time the dialog opens.
    [addProjectDialogOpen, effectiveServerId]
  )

  useEffect(() => {
    if (!addProjectDialogOpen) return
    setTargetServerId(currentServerId)
    setTab('add')
    setCurrentPath(null)
    setInitName(DEFAULT_PROJECT_NAME)
    setProvider('github')
    setUrl('')
    setCloneName(null)
    setError(null)
  }, [addProjectDialogOpen, currentServerId])

  const repoName = useMemo(() => extractRepoName(url), [url])
  const cloneUrl = useMemo(() => buildCloneUrl(provider, url), [provider, url])
  const folderName = (
    tab === 'init' ? initName : tab === 'clone' ? (cloneName ?? repoName) : ''
  ).trim()
  const finalPath =
    currentPath && tab !== 'add'
      ? folderName
        ? buildProjectDestination(currentPath, folderName)
        : null
      : currentPath
  const isPending = addProject.isPending || initProject.isPending
  const canSubmit =
    !isPending && finalPath !== null && (tab !== 'clone' || Boolean(cloneUrl))
  const activeTab = TAB_INFO[tab]

  const selectTab = useCallback((next: NewProjectTab) => {
    setTab(next)
    setError(null)
  }, [])

  const close = useCallback(
    () => setAddProjectDialogOpen(false),
    [setAddProjectDialogOpen]
  )

  const handleSubmit = useCallback(async () => {
    if (!canSubmit || !finalPath) return
    setError(null)
    const parentId = addProjectParentFolderId ?? undefined
    const serverId = isNativeApp() ? effectiveServerId : undefined
    rememberProjectDestination(effectiveServerId, finalPath)

    if (tab === 'add') {
      try {
        await addProject.mutateAsync({ path: finalPath, parentId, serverId })
        close()
      } catch (err) {
        // A folder without git (or without commits) goes to the git init flow.
        // Other errors are shown by the mutation's onError toast.
        if (isNotGitRepositoryError(err)) {
          useProjectsStore
            .getState()
            .openGitInitModal(finalPath, effectiveServerId)
        }
      }
      return
    }

    if (tab === 'init') {
      try {
        const identity = await invokeForServer<{
          name: string | null
          email: string | null
        }>(effectiveServerId, 'check_git_identity')
        if (!identity.name || !identity.email) {
          // GitInitModal asks for the git identity that the first commit needs.
          useProjectsStore
            .getState()
            .openGitInitModal(finalPath, effectiveServerId)
          return
        }
      } catch {
        // If the check fails, try anyway and let the error surface naturally.
      }
      try {
        await initProject.mutateAsync({ path: finalPath, parentId, serverId })
        close()
      } catch {
        // Shown by the mutation's onError toast.
      }
      return
    }

    // Clone: close at once and show progress in a toast.
    close()
    const toastId = toast.loading(`Cloning ${folderName || 'repository'}...`)
    try {
      await cloneProject.mutateAsync({
        url: cloneUrl,
        path: finalPath,
        parentId,
        serverId,
      })
    } catch {
      // Shown by the mutation's onError toast.
    } finally {
      toast.dismiss(toastId)
    }
  }, [
    addProject,
    addProjectParentFolderId,
    canSubmit,
    close,
    cloneProject,
    cloneUrl,
    effectiveServerId,
    finalPath,
    folderName,
    initProject,
    tab,
  ])

  const submitOnEnter = (e: React.KeyboardEvent) => {
    if (e.key !== 'Enter') return
    e.preventDefault()
    if (tab === 'clone' && !cloneUrl) {
      setError('Please enter a repository.')
      return
    }
    void handleSubmit()
  }

  // Keyboard shortcuts: A = existing, I = initialize, C = clone
  const onKeyDown = useEffectEvent((e: KeyboardEvent) => {
    if (useProjectsStore.getState().gitInitModalOpen) return
    if (e.metaKey || e.ctrlKey || e.altKey) return
    const target = e.target as HTMLElement
    if (
      target.tagName === 'INPUT' ||
      target.tagName === 'TEXTAREA' ||
      target.isContentEditable ||
      target.closest('[role="menu"],[role="listbox"]')
    )
      return
    const next = TABS.find(t => t.shortcut === e.key.toUpperCase())
    if (!next) return
    e.preventDefault()
    selectTab(next.value)
  })

  useEffect(() => {
    if (!addProjectDialogOpen || isPending) return
    const handleKeyDown = (e: KeyboardEvent) => onKeyDown(e)
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [addProjectDialogOpen, isPending])

  return (
    <Dialog open={addProjectDialogOpen} onOpenChange={setAddProjectDialogOpen}>
      <DialogContent className={FOLDER_DIALOG_CONTENT_CLASS}>
        <DialogHeader>
          <DialogTitle>New Project</DialogTitle>
          <DialogDescription>{activeTab.description}</DialogDescription>
        </DialogHeader>

        <ServerTargetSelect
          value={effectiveServerId}
          onChange={setTargetServerId}
          disabled={isPending || parentServerId !== undefined}
        />

        <div
          role="tablist"
          aria-label="New project type"
          className="flex shrink-0 rounded-lg bg-muted p-1"
        >
          {TABS.map(item => {
            const Icon = item.icon
            const active = item.value === tab
            return (
              <button
                key={item.value}
                type="button"
                role="tab"
                aria-selected={active}
                disabled={isPending}
                onClick={() => selectTab(item.value)}
                className={cn(
                  'flex flex-1 items-center justify-center gap-2 rounded-md px-2 py-1.5 text-sm font-medium whitespace-nowrap transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none disabled:opacity-50',
                  active
                    ? 'bg-background text-foreground shadow-sm ring-1 ring-ring'
                    : 'text-muted-foreground hover:text-foreground'
                )}
              >
                <Icon className="h-4 w-4 shrink-0" />
                {item.label}
                <Kbd className="shrink-0">{item.shortcut}</Kbd>
              </button>
            )
          })}
        </div>

        {tab === 'clone' && (
          <div className="grid shrink-0 grid-cols-[minmax(0,8rem)_minmax(0,1fr)] gap-2">
            <div className="space-y-1.5">
              <Label htmlFor="clone-provider" className="text-xs">
                Provider
              </Label>
              <Select
                value={provider}
                onValueChange={value => {
                  const next = value as GitProvider
                  setProvider(next)
                  setUrl(current => stripProviderHost(next, current))
                }}
              >
                <SelectTrigger
                  id="clone-provider"
                  aria-label="Git provider"
                  className="w-full"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="github">GitHub</SelectItem>
                  <SelectItem value="gitlab">
                    <span className="inline-flex items-center gap-1.5">
                      GitLab
                      <BetaBadge />
                    </span>
                  </SelectItem>
                  <SelectItem value="gitea">
                    <span className="inline-flex items-center gap-1.5">
                      Gitea
                      <BetaBadge />
                    </span>
                  </SelectItem>
                  <SelectItem value="custom">Custom</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="clone-url" className="text-xs">
                {provider === 'custom' ? 'Repository URL' : 'Repository'}
              </Label>
              <Input
                id="clone-url"
                autoFocus
                placeholder={
                  provider === 'custom'
                    ? 'https://example.com/user/repo.git'
                    : 'user/repository'
                }
                value={url}
                onChange={e =>
                  setUrl(stripProviderHost(provider, e.target.value))
                }
                onKeyDown={submitOnEnter}
              />
            </div>
          </div>
        )}

        {tab !== 'add' && (
          <div className="shrink-0 space-y-1.5">
            <Label htmlFor="new-project-name" className="text-xs">
              Folder name
            </Label>
            <Input
              id="new-project-name"
              placeholder={
                tab === 'clone' ? 'repository' : DEFAULT_PROJECT_NAME
              }
              value={tab === 'init' ? initName : (cloneName ?? repoName)}
              onChange={e =>
                tab === 'init'
                  ? setInitName(e.target.value)
                  : setCloneName(e.target.value)
              }
              onKeyDown={submitOnEnter}
            />
          </div>
        )}

        <div className="flex min-h-72 flex-1 flex-col gap-1.5">
          <span className="text-xs font-medium">
            {tab === 'add' ? 'Repository folder' : 'Location'}
          </span>
          {addProjectDialogOpen && (
            <FolderPicker
              key={effectiveServerId}
              serverId={isNativeApp() ? effectiveServerId : undefined}
              initialPath={lastDestination}
              onPathChange={setCurrentPath}
            />
          )}
        </div>

        {error && (
          <div className="flex shrink-0 items-start gap-2 rounded-lg bg-destructive/10 p-3 text-destructive">
            <AlertCircle className="mt-0.5 h-5 w-5 shrink-0" />
            <div className="text-sm">{error}</div>
          </div>
        )}

        <DialogFooter className="items-center gap-2 sm:justify-between">
          <p
            className="min-w-0 max-w-full truncate font-mono text-xs text-muted-foreground"
            title={finalPath ?? undefined}
          >
            {finalPath}
          </p>
          <div className="flex shrink-0 justify-end gap-2">
            <Button variant="outline" onClick={close} disabled={isPending}>
              Cancel
            </Button>
            <Button onClick={() => void handleSubmit()} disabled={!canSubmit}>
              {isPending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Check className="h-4 w-4" />
              )}
              {activeTab.action}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
