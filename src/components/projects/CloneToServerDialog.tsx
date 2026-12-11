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
  type EnvFilesSource,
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
  content: string
}

/**
 * Copy the source project's env files to a fresh clone. The target keeps
 * files it already has. Contents pass through this client only.
 */
async function copyEnvFiles(
  source: EnvFilesSource,
  targetServerId: string,
  targetProjectId: string
): Promise<{ written: string[]; skipped: string[] }> {
  const files = await invokeForServer<EnvFile[]>(
    source.serverId,
    'read_project_env_files',
    { projectId: source.projectId }
  )
  if (files.length === 0) return { written: [], skipped: [] }
  return invokeForServer(targetServerId, 'write_project_env_files', {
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
  // Names only: contents are read after the user opts in and clones.
  const { data: envFileNames = [] } = useQuery({
    queryKey: ['project-env-files', envSource?.serverId, envSource?.projectId],
    queryFn: () =>
      invokeForServer<string[]>(
        envSource?.serverId ?? '',
        'list_project_env_files',
        { projectId: envSource?.projectId }
      ),
    enabled: envSource !== null,
    staleTime: 0,
    retry: false,
  })
  const offerEnvCopy = envSource !== null && envFileNames.length > 0
  const lastDestination = target
    ? getLastProjectDestination(target.serverId)
    : undefined

  useEffect(() => {
    // Copying secrets is opt-in for each clone.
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

    // Close at once; the toast reports progress (background operation).
    onOpenChange(false)
    const toastId = toast.loading(`Cloning ${repoName} to ${serverName}...`)
    let project: Project
    try {
      // `invokeForServer` scopes the returned id for remote servers. Not
      // `useCloneProject`: it selects the project and opens its base session,
      // which would navigate away from the worktree being created.
      project = await invokeForServer<Project>(serverId, 'clone_project', {
        url: cloneUrl,
        path,
      })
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
      toast.success(`Cloned ${repoName} to ${serverName}`, { id: toastId })
    } catch (error) {
      toast.error(`Failed to clone ${repoName} to ${serverName}`, {
        id: toastId,
        description: errorMessage(error),
      })
      return
    }

    if (copyEnv && offerEnvCopy && envSource) {
      const envToastId = toast.loading(`Copying env files to ${serverName}...`)
      try {
        const { written, skipped } = await copyEnvFiles(
          envSource,
          serverId,
          project.id
        )
        toast.success(
          written.length > 0
            ? `Copied ${written.join(', ')} to ${serverName}`
            : `No env files copied to ${serverName}`,
          {
            id: envToastId,
            description:
              skipped.length > 0
                ? `Kept the existing ${skipped.join(', ')}`
                : undefined,
          }
        )
      } catch (error) {
        toast.error(`Failed to copy env files to ${serverName}`, {
          id: envToastId,
          description: errorMessage(error),
        })
      }
    }
    onCloned(serverId, project.id)
  }, [
    copyEnv,
    destination,
    envSource,
    offerEnvCopy,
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

          {offerEnvCopy && (
            <div className="flex items-start gap-2 rounded-md border border-border/70 p-3">
              <Checkbox
                id="clone-to-server-copy-env"
                checked={copyEnv}
                onCheckedChange={checked => setCopyEnv(checked === true)}
                className="mt-0.5"
              />
              <div className="min-w-0 space-y-1">
                <Label
                  htmlFor="clone-to-server-copy-env"
                  className="text-xs font-medium"
                >
                  Copy env files from {envSource?.serverName}
                </Label>
                <p className="truncate font-mono text-2xs text-muted-foreground">
                  {envFileNames.join(', ')}
                </p>
                <p className="text-2xs text-muted-foreground">
                  These files can contain secrets. Jean copies them once, after
                  the clone, and keeps files that exist on {target?.serverName}.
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
