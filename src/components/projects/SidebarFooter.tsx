import type { ComponentType } from 'react'
import {
  BarChart3,
  CircleDot,
  LayoutList,
  GitPullRequestArrow,
  Settings,
} from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { UpdatesIndicator } from '@/components/titlebar/UpdatesIndicator'
import { useProjectsStore } from '@/store/projects-store'
import { closeLeftSidebarOnMobile, useUIStore } from '@/store/ui-store'
import { suppressSidebarChromeContextMenu } from './sidebar-context-menu'

function openNewWorktreeModalTab(tab: 'prs' | 'issues') {
  closeLeftSidebarOnMobile()
  const ui = useUIStore.getState()
  ui.setNewWorktreeModalDefaultTab(tab)
  ui.setNewWorktreeModalOpen(true)
}

function FooterButton({
  label,
  Icon,
  disabled,
  onClick,
}: {
  label: string
  Icon: ComponentType<{ className?: string }>
  disabled?: boolean
  onClick: () => void
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        {/* The span keeps the tooltip working on a disabled button */}
        <span className="inline-flex">
          <button
            type="button"
            aria-label={label}
            disabled={disabled}
            onClick={onClick}
            className="flex size-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-40"
          >
            <Icon className="size-4" />
          </button>
        </span>
      </TooltipTrigger>
      <TooltipContent>
        {disabled ? `${label}: select a project first` : label}
      </TooltipContent>
    </Tooltip>
  )
}

/** Sidebar footer: app-level shortcuts and the update pill. */
export function SidebarFooter() {
  // The New Worktree modal lists the selected project's PRs and issues.
  const hasProject = useProjectsStore(state => !!state.selectedProjectId)

  return (
    <div
      className="flex min-h-10 shrink-0 items-center gap-0.5 border-t border-border/30 px-2 pb-[env(safe-area-inset-bottom)]"
      onContextMenu={suppressSidebarChromeContextMenu}
    >
      <FooterButton
        label="Settings"
        Icon={Settings}
        onClick={() => {
          closeLeftSidebarOnMobile()
          useUIStore.getState().setPreferencesOpen(true)
        }}
      />
      <FooterButton
        label="Pull requests"
        Icon={GitPullRequestArrow}
        disabled={!hasProject}
        onClick={() => openNewWorktreeModalTab('prs')}
      />
      <FooterButton
        label="Issues"
        Icon={CircleDot}
        disabled={!hasProject}
        onClick={() => openNewWorktreeModalTab('issues')}
      />
      <FooterButton
        label="Issues & PRs of all projects"
        Icon={LayoutList}
        onClick={() => useUIStore.getState().setGitHubViewOpen(true)}
      />
      <FooterButton
        label="Usage"
        Icon={BarChart3}
        onClick={() => {
          closeLeftSidebarOnMobile()
          useUIStore.getState().openPreferencesPane('usage')
        }}
      />
      <span className="ml-auto flex">
        <UpdatesIndicator variant="pill" />
      </span>
    </div>
  )
}
