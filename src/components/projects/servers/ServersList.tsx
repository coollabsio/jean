import { useCallback, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Pencil, Shield, Trash2 } from '@/components/icons/reicon'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { useIsMobile } from '@/hooks/use-mobile'
import { isNativeApp } from '@/lib/environment'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { DisclosureChevron } from '../DisclosureChevron'
import { cn } from '@/lib/utils'
import { openServerProject, useRemoveServerProject } from '@/services/projects'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import type { Project } from '@/types/projects'
import { ServerUserSetupDialog } from './ServerUserSetupDialog'
import { serverSubtitle } from './servers-view'
import {
  SECTION_HEADER_CLASS,
  SECTION_LABEL_CLASS,
  SECTION_TOGGLE_CLASS,
} from '../section-header'

/** No user means the ssh default, often root. */
function usesAdminUser(project: Project): boolean {
  if (project.server?.local) return false
  const user = project.server?.user
  return !user || user === 'root'
}

interface ServersListProps {
  /** Server projects only, already sorted (see serverProjectsForView) */
  servers: Project[]
}

const iconButtonClass =
  'flex size-6 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring'

/** Machines section at the top of the Workspace view. */
export function ServersList({ servers }: ServersListProps) {
  const queryClient = useQueryClient()
  const isMobile = useIsMobile()
  const native = isNativeApp()
  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const removeServer = useRemoveServerProject()
  const [removing, setRemoving] = useState<Project | null>(null)
  const [settingUp, setSettingUp] = useState<Project | null>(null)
  const collapsed = useProjectsStore(
    state => state.sidebarSectionCollapsed.servers ?? false
  )

  const handleOpen = useCallback(
    (project: Project) => {
      openServerProject(project.id, queryClient)
      if (isMobile) useUIStore.getState().setLeftSidebarVisible(false)
    },
    [isMobile, queryClient]
  )

  // The dialog lives outside the sidebar, so the mobile drawer can close.
  const openServerDialog = useCallback(
    (project?: Project) => {
      if (isMobile) useUIStore.getState().setLeftSidebarVisible(false)
      useProjectsStore.getState().setServerDialog({ project })
    },
    [isMobile]
  )

  const showServers = !collapsed

  return (
    <>
      {/* Nothing to show: the Add SSH machine action is in the Workspace "+" menu */}
      {servers.length > 0 && (
        <div className="py-1">
          <div className={SECTION_HEADER_CLASS}>
            <span className={SECTION_LABEL_CLASS}>Machines</span>
            <button
              type="button"
              className={SECTION_TOGGLE_CLASS}
              onClick={() =>
                useProjectsStore
                  .getState()
                  .setSidebarSectionCollapsed('servers', !collapsed)
              }
              aria-label={showServers ? 'Hide machines' : 'Show machines'}
              aria-expanded={showServers}
            >
              <DisclosureChevron open={showServers} />
            </button>
          </div>
          {showServers && (
            <ul className="flex flex-col gap-px px-2 pb-1">
              {servers.map(project => {
                return (
                  <li key={project.id} className="group relative">
                    <button
                      type="button"
                      onClick={() => handleOpen(project)}
                      className={cn(
                        'flex w-full items-center gap-2 rounded-md px-3 py-1.5 pr-20 text-left transition-colors hover:bg-muted/50',
                        selectedProjectId === project.id && 'bg-muted'
                      )}
                    >
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="truncate text-[13px]">
                          {project.name}
                        </span>
                        <span className="truncate text-2xs text-muted-foreground">
                          {serverSubtitle(project, native)}
                        </span>
                        {usesAdminUser(project) && (
                          <span className="truncate text-2xs text-warning">
                            Uses root · set up a restricted user
                          </span>
                        )}
                      </span>
                    </button>
                    {/* Touch devices cannot hover, so keep actions visible there. */}
                    <div
                      className={cn(
                        'absolute right-1.5 top-1/2 flex -translate-y-1/2 gap-0.5 opacity-0 transition-opacity focus-within:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100',
                        isMobile && 'opacity-100'
                      )}
                    >
                      {!project.server?.local && (
                        <Tooltip>
                          <TooltipTrigger asChild>
                            <button
                              type="button"
                              className={iconButtonClass}
                              onClick={() => setSettingUp(project)}
                              aria-label={`Set up restricted user on ${project.name}`}
                            >
                              <Shield className="size-3" />
                            </button>
                          </TooltipTrigger>
                          <TooltipContent>
                            Set up restricted user
                          </TooltipContent>
                        </Tooltip>
                      )}
                      <button
                        type="button"
                        className={iconButtonClass}
                        onClick={() => openServerDialog(project)}
                        aria-label={`Edit ${project.name}`}
                      >
                        <Pencil className="size-3" />
                      </button>
                      {/* The built-in local entry cannot be removed. */}
                      {!project.server?.local && (
                        <button
                          type="button"
                          className={iconButtonClass}
                          onClick={() => setRemoving(project)}
                          aria-label={`Remove ${project.name}`}
                        >
                          <Trash2 className="size-3" />
                        </button>
                      )}
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )}
      <ServerUserSetupDialog
        project={settingUp}
        onOpenChange={open => !open && setSettingUp(null)}
      />
      <AlertDialog
        open={removing !== null}
        onOpenChange={open => !open && setRemoving(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Remove {removing?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This deletes the machine entry and its chat sessions only. Your
              projects, worktrees and other machines stay. Nothing changes on
              the machine itself.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => removing && removeServer.mutate(removing.id)}
            >
              Remove
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
