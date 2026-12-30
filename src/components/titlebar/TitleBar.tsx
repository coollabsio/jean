import type React from 'react'
import { cn } from '@/lib/utils'
import { isClientLinux, isClientMacOS } from '@/lib/platform'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useUIStore } from '@/store/ui-store'
import { Badge } from '@/components/ui/badge'
import {
  PullRequestIcon,
  Minimize2,
  PanelLeft,
  PanelRight,
  Settings,
} from '@/components/icons/reicon'
import { Kbd } from '@/components/ui/kbd'
import { usePreferences } from '@/services/preferences'
import { formatShortcutDisplay, DEFAULT_KEYBINDINGS } from '@/types/keybindings'
import { isDesktopWindow } from '@/lib/environment'
import { UnreadBell } from '@/components/unread/UnreadBell'
import { useIsMobile } from '@/hooks/use-mobile'
import { LinuxWindowControls } from './LinuxWindowControls'
import { useRemoteConnections } from '@/lib/remote-connections'
import { useProjectsStore } from '@/store/projects-store'
import { resolveHeaderServerLabel } from './server-context'
import { UpdatesIndicator } from './UpdatesIndicator'
import { ProjectServerSwitcher } from './ProjectServerSwitcher'
import {
  TITLEBAR_BREADCRUMB_SLOT_ID,
  TITLEBAR_CENTER_SLOT_ID,
  TITLEBAR_ACTIONS_SLOT_ID,
  TITLEBAR_MOBILE_GIT_SLOT_ID,
  TITLEBAR_PROJECT_MENU_SLOT_ID,
  TITLEBAR_THREAD_DETAILS_SLOT_ID,
  titleBarSlotRef,
} from './breadcrumb-slot'

// Dark pill that matches the toast surface (card bg + soft border).
const SERVER_BADGE_CLASS = 'border border-border/60 bg-card text-2xs'

interface TitleBarProps {
  className?: string
  title?: string
  hideTitle?: boolean
  /** Width (px) of the left rail + sidebar; the center group is centered over the remaining content area */
  contentInset?: number
}

export function TitleBar({
  className,
  title = 'Jean',
  hideTitle = false,
  contentInset = 0,
}: TitleBarProps) {
  const leftSidebarVisible = useUIStore(state => state.leftSidebarVisible)
  const toggleLeftSidebar = useUIStore(state => state.toggleLeftSidebar)
  const fileBrowserVisible = useUIStore(state => state.fileBrowserVisible)
  const toggleFileBrowser = useUIStore(state => state.toggleFileBrowser)
  const zenMode = useUIStore(state => state.zenMode)
  const toggleZenMode = useUIStore(state => state.toggleZenMode)
  const { data: preferences } = usePreferences()
  const isMobile = useIsMobile()
  /** Mobile zen: single header line in the title bar (name + exit). */
  const mobileZen = zenMode && isMobile

  const sidebarShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.toggle_left_sidebar ||
      DEFAULT_KEYBINDINGS.toggle_left_sidebar) as string
  )
  const githubViewShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.open_github_view ||
      DEFAULT_KEYBINDINGS.open_github_view) as string
  )
  const settingsShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.open_preferences ||
      DEFAULT_KEYBINDINGS.open_preferences) as string
  )
  const fileBrowserShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.toggle_file_browser ||
      DEFAULT_KEYBINDINGS.toggle_file_browser) as string
  )
  const native = isDesktopWindow()
  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const remoteConnections = useRemoteConnections()
  // In a session, the badge names the server of the open worktree: the
  // canvas can list worktrees of other servers' copies of the project.
  const sessionWorktreeId = useUIStore(state =>
    state.sessionChatModalOpen ? state.sessionChatModalWorktreeId : null
  )
  const serverLabel = resolveHeaderServerLabel(
    sessionWorktreeId ?? selectedProjectId,
    remoteConnections
  )

  const serverBadge = (
    <Badge
      variant="subtle"
      className={cn(SERVER_BADGE_CLASS, 'shrink-0')}
      aria-label={`Current Jean server: ${serverLabel}`}
    >
      {serverLabel}
    </Badge>
  )

  return (
    <div
      {...(native ? { 'data-drag-region': true } : {})}
      className={cn(
        'relative flex h-8 w-full shrink-0 items-center justify-between',
        'bg-transparent md:px-2',
        native ? 'z-[60]' : 'z-50',
        // iOS WebKit stops painting the title bar's SVG icons (text still
        // paints) after a while on the worktree list, until the bar
        // re-renders. Its own compositing layer keeps them painted.
        isMobile && 'will-change-transform',
        className
      )}
    >
      {/* Desktop: Jean logo in the left corner (macOS native uses this
          corner for the traffic lights) */}
      {!isMobile && !(native && isClientMacOS) && (
        <div className="pointer-events-none absolute inset-y-0 left-0 flex w-9 items-center justify-center pt-1">
          <img
            src="/logo.png"
            alt="Jean"
            width={18}
            height={18}
            className="size-[18px]"
            draggable={false}
          />
        </div>
      )}
      {/* Left side - Window Controls + Left Actions (hidden in zen mode) */}
      {/* Stop before the centered unread bell: a long title truncates instead
          of running under it */}
      <div
        className="flex min-w-0 max-w-[calc(50%-4rem)] items-center"
        style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
      >
        {/* macOS traffic-light inset even when action buttons are hidden */}
        {zenMode && native && isClientMacOS && (
          <div className="pl-[80px]" aria-hidden />
        )}
        {/* Left Action Buttons */}
        {!zenMode && (
          <div
            className={cn(
              'relative z-10 flex min-w-0 items-center gap-1',
              native && isClientMacOS
                ? 'mac-titlebar-actions'
                : isMobile
                  ? 'pl-2 pt-1'
                  : 'pl-9 pt-1' // Start after the 36px logo
            )}
          >
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  onClick={toggleLeftSidebar}
                  variant="ghost"
                  size="icon-xs"
                  aria-label={
                    leftSidebarVisible
                      ? 'Hide Left Sidebar'
                      : 'Show Left Sidebar'
                  }
                  className="rounded-none text-foreground/70 hover:text-foreground"
                >
                  {leftSidebarVisible ? (
                    <PanelRight className="size-3.5" />
                  ) : (
                    <PanelLeft className="size-3.5" />
                  )}
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                {leftSidebarVisible ? 'Hide' : 'Show'} Left Sidebar{' '}
                <Kbd className="ml-1">{sidebarShortcut}</Kbd>
              </TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  onClick={() => useUIStore.getState().togglePreferences()}
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Open Settings"
                  data-testid="titlebar-settings"
                  className="rounded-none text-foreground/70 hover:text-foreground"
                >
                  <Settings className="size-3.5" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                Settings{' '}
                <Kbd modHint className="ml-1">
                  {settingsShortcut}
                </Kbd>
              </TooltipContent>
            </Tooltip>
            {/* On mobile the sidebar footer has this button */}
            {!isMobile && (
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    onClick={() =>
                      useUIStore.getState().setGitHubViewOpen(true)
                    }
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Open Issues & PRs"
                    className="rounded-none text-foreground/70 hover:text-foreground"
                  >
                    <PullRequestIcon className="size-3.5" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>
                  Issues & PRs{' '}
                  <Kbd modHint className="ml-1">
                    {githubViewShortcut}
                  </Kbd>
                </TooltipContent>
              </Tooltip>
            )}
            {/* The project canvas / session view portals its actions menu here */}
            {!isMobile && (
              <div
                ref={titleBarSlotRef(TITLEBAR_PROJECT_MENU_SLOT_ID)}
                className="flex shrink-0 items-center"
              />
            )}
            {/* The session header is too narrow on mobile for the sync badge */}
            {isMobile && (
              <div
                ref={titleBarSlotRef(TITLEBAR_MOBILE_GIT_SLOT_ID)}
                className="ml-1 flex items-center empty:hidden"
              />
            )}
            {/* The session view portals its project / worktree title here */}
            {!isMobile && (
              <div
                ref={titleBarSlotRef(TITLEBAR_BREADCRUMB_SLOT_ID)}
                className="ml-2 flex min-w-0 max-w-[40vw] items-center"
              />
            )}
            {native && !isMobile && (
              <span className="ml-2 flex shrink-0 items-center">
                <ProjectServerSwitcher
                  label={serverLabel}
                  className={cn(SERVER_BADGE_CLASS, 'shrink-0')}
                />
              </span>
            )}
          </div>
        )}
      </div>

      {/* Center - Title / Unread indicator (inlined left in mobile zen) */}
      {mobileZen ? (
        <div
          className="relative z-10 flex min-w-0 flex-1 items-center pl-3 pr-1"
          style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
        >
          <span className="truncate text-sm font-semibold text-foreground">
            {hideTitle ? '' : title}
          </span>
          {native && (
            <Badge variant="subtle" className={cn(SERVER_BADGE_CLASS, 'ml-2')}>
              {serverLabel}
            </Badge>
          )}
        </div>
      ) : (
        // Flex centering, not translate(-50%): a half-pixel transform blurs the title text
        <div
          className="pointer-events-none absolute inset-0 flex items-center justify-center pt-1"
          style={{ paddingLeft: contentInset }}
        >
          <div
            className="pointer-events-auto flex max-w-[50%] items-center gap-2 px-2"
            style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
          >
            {native && (zenMode || isMobile) && serverBadge}
            {/* The project canvas portals its search box here */}
            {!isMobile && (
              <div
                ref={titleBarSlotRef(TITLEBAR_CENTER_SLOT_ID)}
                className="flex items-center empty:hidden"
              />
            )}
            {!hideTitle && (
              <span className="block min-w-0 truncate text-sm font-medium text-foreground/80">
                {title}
              </span>
            )}
          </div>
        </div>
      )}

      {/* Right side - Actions + Windows/Linux window controls (hidden in zen) */}
      <div
        className={cn('flex items-center pt-1', isMobile && 'pr-2')}
        style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
      >
        {mobileZen && (
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                onClick={toggleZenMode}
                variant="ghost"
                size="icon-xs"
                className="rounded-none text-foreground/70 hover:text-foreground"
                aria-label="Exit zen mode"
                data-testid="toggle-zen-mode"
              >
                <Minimize2 className="size-3.5" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              Exit zen mode{' '}
              <Kbd className="ml-1">
                {formatShortcutDisplay(
                  (preferences?.keybindings?.toggle_zen_mode ||
                    DEFAULT_KEYBINDINGS.toggle_zen_mode) as string
                )}
              </Kbd>
            </TooltipContent>
          </Tooltip>
        )}
        {!mobileZen && <UnreadBell />}
        {!zenMode && (
          <div className="flex items-center gap-1">
            <UpdatesIndicator />
            {/* The session view portals its actions and close button here */}
            {!isMobile && (
              <div
                ref={titleBarSlotRef(TITLEBAR_ACTIONS_SLOT_ID)}
                className="flex items-center empty:hidden gap-1"
              />
            )}
            {/* The chat toolbar portals its thread details menu here, next to
                the right panel toggle in the top right corner */}
            <div
              ref={titleBarSlotRef(TITLEBAR_THREAD_DETAILS_SLOT_ID)}
              className="flex items-center empty:hidden"
            />
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  onClick={toggleFileBrowser}
                  variant="ghost"
                  size="icon-xs"
                  className={cn(
                    'rounded-none text-foreground/70 hover:text-foreground',
                    fileBrowserVisible && 'bg-muted/50 text-foreground'
                  )}
                  aria-pressed={fileBrowserVisible}
                  aria-label={
                    fileBrowserVisible ? 'Hide right panel' : 'Show right panel'
                  }
                  data-testid="toggle-file-browser"
                >
                  <PanelRight className="size-3.5" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                {fileBrowserVisible ? 'Hide' : 'Show'} Right Panel{' '}
                <Kbd className="ml-1">{fileBrowserShortcut}</Kbd>
              </TooltipContent>
            </Tooltip>
          </div>
        )}
        {native && isClientLinux && <LinuxWindowControls />}
      </div>
    </div>
  )
}

export default TitleBar
