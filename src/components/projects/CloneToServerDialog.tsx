import { useCallback, useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { Download, FolderOpen } from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { DirectoryBrowser } from '@/components/projects/DirectoryBrowser'
import {
  buildProjectDestination,
  getLastProjectDestination,
  rememberProjectDestination,
} from '@/lib/project-destination'
import { invokeForServer } from '@/lib/transport'
import { projectsQueryKeys } from '@/services/projects'
import {
  projectOriginUrlsQueryKey,
  type EnvFileSource,
  type ProjectServerTarget,
} from '@/services/project-server-targets'
import type { Project } from '@/types/projects'

type CloneTarget = Extract<ProjectServerTarget, { kind: 'clone' }>

interface CloneToServerDialogProps {
  target: CloneTarget | null
  onOpenChange: (open: boolean) => void
  /** Called with the new project's server and scoped id once the clone finished. */
  onCloned: (serverId: string, projectId: string) => void
}

function errorMessage(error: unknown): string {
  if (typeof error === 'string') return error
  return error instanceof Error ? error.message : 'Unknown error occurred'
}

interface EnvFile {
  name: string
  contents: string
}

/** Copies env files to the new project. Returns the names it wrote: files that already exist on the target are kept. */
async function copyEnvFiles(
  source: EnvFileSource,
  targetServerId: string,
  targetProjectId: string,
  names: string[]
): Promise<string[]> {
  const files = await invokeForServer<EnvFile[]>(
    source.serverId,
    'read_project_env_files',
    { projectId: source.projectId, names }
  )
  return invokeForServer<string[]>(targetServerId, 'write_project_env_files', {
    projectId: targetProjectId,
    files,
  })
}

export function CloneToServerDialog({
  target,
  onOpenChange,
  onCloned,
}: CloneToServerDialogProps) {
  const queryClient = useQueryClient()
  const [destination, setDestination] = useState('')
  const [browserOpen, setBrowserOpen] = useState(false)
  const [copyEnv, setCopyEnv] = useState(false)
  const envSource = target?.envSource ?? null
  // Names only: contents are read after the user confirms the copy.
  const { data: envFileNames = [] } = useQuery({
    queryKey: [
      'project-env-files',
      envSource?.serverId,
      envSource?.projectId,
    ] as const,
    queryFn: () =>
      envSource
        ? invokeForServer<string[]>(
            envSource.serverId,
            'list_project_env_files',
            { projectId: envSource.projectId }
          )
        : Promise.resolve([]),
    enabled: envSource !== null,
    staleTime: 0,
    retry: false,
  })
  const lastDestination = target
    ? getLastProjectDestination(target.serverId)
    : undefined

  useEffect(() => {
    setCopyEnv(false)
    if (!target) {
      setBrowserOpen(false)
      return
    }
    const parent = getLastProjectDestination(target.serverId)
    setDestination(
      parent ? buildProjectDestination(parent, target.repoName) : ''
    )
  }, [target])

  const handleClone = useCallback(async () => {
    const path = destination.trim()
    if (!target || !path) return
    const { serverId, serverName, cloneUrl, repoName } = target
    const envNames = copyEnv && envSource ? envFileNames : []

    // Close at once; the toast reports progress (background operation).
    onOpenChange(false)
    const toastId = toast.loading(`Cloning ${repoName} to ${serverName}...`)
    try {
      // `invokeForServer` scopes the returned id for remote servers. Not
      // `useCloneProject`: it selects the project and opens its base session,
      // which would navigate away from the worktree being created.
      const project = await invokeForServer<Project>(
        serverId,
        'clone_project',
        {
          url: cloneUrl,
          path,
        }
      )
      rememberProjectDestination(serverId, path)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: projectsQueryKeys.list() }),
        queryClient.invalidateQueries({
          queryKey: ['multi-server', 'projects'],
        }),
        queryClient.invalidateQueries({
          queryKey: projectOriginUrlsQueryKey(serverId),
        }),
      ])
      if (envSource && envNames.length > 0) {
        toast.loading(
          `Copying env files from ${envSource.serverName} to ${serverName}...`,
          { id: toastId }
        )
        try {
          const written = await copyEnvFiles(
            envSource,
            serverId,
            project.id,
            envNames
          )
          const kept = envNames.filter(name => !written.includes(name))
          toast.success(`Cloned ${repoName} to ${serverName}`, {
            id: toastId,
            description: [
              written.length > 0 && `Copied ${written.join(', ')}.`,
              kept.length > 0 && `Kept existing ${kept.join(', ')}.`,
            ]
              .filter(Boolean)
              .join(' '),
          })
        } catch (error) {
          toast.warning(
            `Cloned ${repoName} to ${serverName}, but could not copy env files`,
            { id: toastId, description: errorMessage(error) }
          )
        }
      } else {
        toast.success(`Cloned ${repoName} to ${serverName}`, { id: toastId })
      }
      onCloned(serverId, project.id)
    } catch (error) {
      toast.error(`Failed to clone ${repoName} to ${serverName}`, {
        id: toastId,
        description: errorMessage(error),
      })
    }
  }, [
    copyEnv,
    destination,
    envFileNames,
    envSource,
    onCloned,
    onOpenChange,
    queryClient,
    target,
  ])

  return (
    <Dialog open={target !== null} onOpenChange={onOpenChange}>
      <DialogContent className="min-w-0 overflow-hidden sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Download className="h-5 w-5" />
            Clone to {target?.serverName}
          </DialogTitle>
          <DialogDescription>
            Clone {target?.repoName} on {target?.serverName} to create worktrees
            there.
          </DialogDescription>
        </DialogHeader>

        <div className="min-w-0 space-y-4 py-4">
          <div className="space-y-1.5">
            <Label htmlFor="clone-to-server-url" className="text-xs">
              Repository URL
            </Label>
            <Input
              id="clone-to-server-url"
              value={target?.cloneUrl ?? ''}
              readOnly
              className="font-mono text-xs"
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="clone-to-server-destination" className="text-xs">
              Destination on {target?.serverName}
            </Label>
            <div className="flex min-w-0 gap-2">
              <Input
                id="clone-to-server-destination"
                value={destination}
                placeholder={`/path/to/${target?.repoName ?? 'repo'}`}
                onChange={event => setDestination(event.target.value)}
                onKeyDown={event => {
                  if (event.key === 'Enter' && destination.trim()) {
                    event.preventDefault()
                    void handleClone()
                  }
                }}
                className="min-w-0 flex-1 font-mono text-xs"
                autoFocus
              />
              <Button
                variant="outline"
                onClick={() => setBrowserOpen(true)}
                className="shrink-0"
              >
                <FolderOpen className="h-4 w-4 text-muted-foreground" />
                Browse
              </Button>
            </div>
          </div>

          {envSource && envFileNames.length > 0 && (
            <div className="flex items-start gap-2 rounded-md border border-border/70 p-3">
              <span className="flex h-[1lh] shrink-0 items-center text-xs leading-snug">
                <Checkbox
                  id="clone-to-server-copy-env"
                  checked={copyEnv}
                  onCheckedChange={value => setCopyEnv(value === true)}
                />
              </span>
              <div className="min-w-0 space-y-1">
                <Label
                  htmlFor="clone-to-server-copy-env"
                  className="text-xs leading-snug"
                >
                  Copy env files from {envSource.serverName}
                </Label>
                <p className="truncate font-mono text-2xs text-muted-foreground">
                  {envFileNames.join(', ')}
                </p>
                <p className="text-2xs text-muted-foreground">
                  These files can contain secrets. Jean copies them from{' '}
                  {envSource.serverName} to {target?.serverName} after the
                  clone, and keeps files that already exist there.
                </p>
              </div>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={handleClone} disabled={!destination.trim()}>
            Clone
          </Button>
        </DialogFooter>
      </DialogContent>

      <DirectoryBrowser
        open={browserOpen}
        onOpenChange={setBrowserOpen}
        onSelect={setDestination}
        mode="save"
        title="Choose clone destination"
        description="Choose a parent folder and enter the cloned repository name."
        defaultName={target?.repoName ?? 'repo'}
        initialPath={lastDestination}
        serverId={target?.serverId}
      />
    </Dialog>
  )
}
