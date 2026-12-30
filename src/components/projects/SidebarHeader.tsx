import type { ReactNode } from 'react'
import {
  ChevronsDownUp,
  FolderPlus,
  GitBranch,
  MessageSquarePlus,
  MoreHorizontal,
  Plus,
  Qr,
  Search,
  Server,
  Settings2,
  X,
} from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { Kbd } from '@/components/ui/kbd'
import { useIsMobile } from '@/hooks/use-mobile'
import { isNativeApp } from '@/lib/environment'
import { isJeanMobileShell } from '@/lib/mobile-shell'
import { SCAN_PAIR_CODE_EVENT } from '@/components/remote/MobilePairing'
import { usePreferences } from '@/services/preferences'
import {
  useProjectsStore,
  type RecentViewOptions,
} from '@/store/projects-store'
import { closeLeftSidebarOnMobile, useUIStore } from '@/store/ui-store'
import {
  DEFAULT_KEYBINDINGS,
  formatShortcutDisplay,
  type KeybindingAction,
} from '@/types/keybindings'
import { suppressSidebarChromeContextMenu } from './sidebar-context-menu'

const SHOW_OPTIONS: { key: keyof RecentViewOptions; label: string }[] = [
  // Sections, in sidebar order
  { key: 'showPinned', label: 'Pinned' },
  { key: 'showNeedsYou', label: 'Needs you' },
  { key: 'showRecent', label: 'Recent' },
  { key: 'showWorking', label: 'Working' },
  { key: 'showMachines', label: 'Machines' },
  { key: 'showProjects', label: 'Projects' },
  { key: 'showSnoozed', label: 'Snoozed' },
  { key: 'showStatusText', label: 'Status text' },
]

const iconButtonClassName =
  'flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring data-[state=open]:bg-muted/50 data-[state=open]:text-foreground'

interface SidebarHeaderProps {
  onAddProject: () => void
  addProjectDisabled: boolean
  onNewFolder: () => void
  newFolderDisabled: boolean
  /** Opens server connection management; absent where there is none. */
  onOpenServers?: () => void
}

function useShortcutLabel() {
  const { data: preferences } = usePreferences()
  const isMobile = useIsMobile()
  if (!isNativeApp() || isMobile) return () => null
  return (action: KeybindingAction) =>
    formatShortcutDisplay(
      (preferences?.keybindings?.[action] ||
        DEFAULT_KEYBINDINGS[action]) as string
    )
}

function HeaderTooltip({
  label,
  shortcut,
  children,
}: {
  label: string
  shortcut: string | null
  children: ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent>
        {label}
        {shortcut && <Kbd className="ml-1">{shortcut}</Kbd>}
      </TooltipContent>
    </Tooltip>
  )
}

/** Sidebar title row: Inbox, search, create menu, and view options. */
export function SidebarHeader({
  onAddProject,
  addProjectDisabled,
  onNewFolder,
  newFolderDisabled,
  onOpenServers,
}: SidebarHeaderProps) {
  const isMobile = useIsMobile()
  const shortcutOf = useShortcutLabel()
  const density = useProjectsStore(state => state.sidebarDensity)
  const recentOptions = useProjectsStore(state => state.recentViewOptions)
  const hasProject = useProjectsStore(state => !!state.selectedProjectId)
  const newSessionShortcut = shortcutOf('new_session')
  const newWorktreeShortcut = shortcutOf('new_worktree')

  return (
    <div
      className="flex h-10 shrink-0 items-center gap-0.5 pl-3 pr-2"
      onContextMenu={suppressSidebarChromeContextMenu}
    >
      <span className="min-w-0 flex-1 truncate text-xs font-medium text-muted-foreground">
        Inbox
      </span>
      <HeaderTooltip
        label="Search"
        shortcut={shortcutOf('open_command_palette')}
      >
        <button
          type="button"
          aria-label="Search"
          className={iconButtonClassName}
          onClick={() => {
            closeLeftSidebarOnMobile()
            useUIStore.getState().setCommandPaletteOpen(true)
          }}
        >
          <Search className="size-4" />
        </button>
      </HeaderTooltip>
      <DropdownMenu>
        <HeaderTooltip label="New session" shortcut={newSessionShortcut}>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              aria-label="New"
              className={iconButtonClassName}
            >
              <Plus className="size-4" />
            </button>
          </DropdownMenuTrigger>
        </HeaderTooltip>
        <DropdownMenuContent align="end" className="w-52">
          <DropdownMenuItem
            disabled={!hasProject}
            onSelect={() => {
              closeLeftSidebarOnMobile()
              window.dispatchEvent(
                new CustomEvent('create-new-session', {
                  detail: { intent: 'default' },
                })
              )
            }}
          >
            <MessageSquarePlus />
            New session
            {newSessionShortcut && (
              <DropdownMenuShortcut>{newSessionShortcut}</DropdownMenuShortcut>
            )}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!hasProject}
            onSelect={() =>
              window.dispatchEvent(new CustomEvent('create-new-worktree'))
            }
          >
            <GitBranch />
            New worktree
            {newWorktreeShortcut && (
              <DropdownMenuShortcut>{newWorktreeShortcut}</DropdownMenuShortcut>
            )}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            disabled={addProjectDisabled}
            onSelect={onAddProject}
          >
            <Plus />
            Add project
          </DropdownMenuItem>
          <DropdownMenuItem
            onSelect={() => useProjectsStore.getState().setServerDialog({})}
          >
            <Server />
            Add SSH machine
          </DropdownMenuItem>
          {isJeanMobileShell() && (
            <DropdownMenuItem
              onSelect={() =>
                window.dispatchEvent(new CustomEvent(SCAN_PAIR_CODE_EVENT))
              }
            >
              <Qr />
              Scan QR code
            </DropdownMenuItem>
          )}
          {onOpenServers && (
            <DropdownMenuItem onSelect={onOpenServers}>
              <Settings2 />
              Connections
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            aria-label="Sidebar options"
            className={iconButtonClassName}
          >
            <MoreHorizontal className="size-4" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          <DropdownMenuLabel className="text-2xs text-muted-foreground">
            View
          </DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={density}
            onValueChange={value => {
              if (value === 'detailed' || value === 'compact')
                useProjectsStore.getState().setSidebarDensity(value)
            }}
          >
            <DropdownMenuRadioItem value="detailed">
              Detailed
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="compact">
              Compact
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuLabel className="text-2xs text-muted-foreground">
            Show
          </DropdownMenuLabel>
          {SHOW_OPTIONS.map(({ key, label }) => (
            <DropdownMenuCheckboxItem
              key={key}
              checked={recentOptions[key]}
              onCheckedChange={checked =>
                useProjectsStore
                  .getState()
                  .setRecentViewOption(key, checked === true)
              }
              onSelect={event => event.preventDefault()}
            >
              {label}
            </DropdownMenuCheckboxItem>
          ))}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            onSelect={() => useProjectsStore.getState().collapseAllProjects()}
          >
            <ChevronsDownUp />
            Collapse all projects
          </DropdownMenuItem>
          {onOpenServers && (
            <DropdownMenuItem onSelect={onOpenServers}>
              <Settings2 />
              Connections
            </DropdownMenuItem>
          )}
          <DropdownMenuItem disabled={newFolderDisabled} onSelect={onNewFolder}>
            <FolderPlus />
            New folder
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {isMobile && (
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="Close sidebar"
          className="text-muted-foreground"
          onClick={() => useUIStore.getState().setLeftSidebarVisible(false)}
        >
          <X className="size-4" />
        </Button>
      )}
    </div>
  )
}
