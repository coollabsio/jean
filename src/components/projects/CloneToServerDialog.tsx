import { useCallback, useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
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

export function CloneToServerDialog({
  target,
  onOpenChange,
  onCloned,
}: CloneToServerDialogProps) {
  const queryClient = useQueryClient()
  const [destination, setDestination] = useState('')
  const [browserOpen, setBrowserOpen] = useState(false)
  const lastDestination = target
    ? getLastProjectDestination(target.serverId)
    : undefined

  useEffect(() => {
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
      toast.success(`Cloned ${repoName} to ${serverName}`, { id: toastId })
      onCloned(serverId, project.id)
    } catch (error) {
      toast.error(`Failed to clone ${repoName} to ${serverName}`, {
        id: toastId,
        description: errorMessage(error),
      })
    }
  }, [destination, onCloned, onOpenChange, queryClient, target])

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
