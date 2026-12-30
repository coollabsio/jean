import type { ComponentType } from 'react'
import { BarChart3, PullRequestIcon, Settings } from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { UpdatesIndicator } from '@/components/titlebar/UpdatesIndicator'
import { closeLeftSidebarOnMobile, useUIStore } from '@/store/ui-store'
import { suppressSidebarChromeContextMenu } from './sidebar-context-menu'

function FooterButton({
  label,
  Icon,
  onClick,
}: {
  label: string
  Icon: ComponentType<{ className?: string }>
  onClick: () => void
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={label}
          onClick={onClick}
          className="flex size-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
        >
          <Icon className="size-4" />
        </button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

/** Sidebar footer: app-level shortcuts and the update pill. */
export function SidebarFooter() {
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
        label="Issues & PRs of all projects"
        Icon={PullRequestIcon}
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
