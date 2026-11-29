import { useState } from 'react'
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
  Minimize2,
  PanelLeft,
  PanelRight,
  Settings,
} from '@/components/icons/reicon'
import { Kbd } from '@/components/ui/kbd'
import { usePreferences } from '@/services/preferences'
import { formatShortcutDisplay, DEFAULT_KEYBINDINGS } from '@/types/keybindings'
import { isNativeApp, isRemoteOnlyShell } from '@/lib/environment'
import { RemoteConnectionsDialog } from '@/components/remote/RemoteConnectionsDialog'
import { UnreadBell } from '@/components/unread/UnreadBell'
import { useIsMobile } from '@/hooks/use-mobile'
import { LinuxWindowControls } from './LinuxWindowControls'
import {
  useActiveConnectionId,
  useRemoteConnections,
} from '@/lib/remote-connections'
import { useProjectsStore } from '@/store/projects-store'
import { resolveHeaderServerLabel } from './server-context'
import { UpdatesIndicator } from './UpdatesIndicator'
import {
  TITLEBAR_BREADCRUMB_SLOT_ID,
  TITLEBAR_CENTER_SLOT_ID,
  TITLEBAR_ACTIONS_SLOT_ID,
  TITLEBAR_MOBILE_GIT_SLOT_ID,
  TITLEBAR_PROJECT_MENU_SLOT_ID,
  TITLEBAR_RIGHT_PANEL_SLOT_ID,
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
  const settingsShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.open_preferences ||
      DEFAULT_KEYBINDINGS.open_preferences) as string
  )
  const fileBrowserShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.toggle_file_browser ||
      DEFAULT_KEYBINDINGS.toggle_file_browser) as string
  )
  const native = isNativeApp()
  const phoneShell = isRemoteOnlyShell()
  const [serversOpen, setServersOpen] = useState(false)
  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const remoteConnections = useRemoteConnections()
  const activeConnectionId = useActiveConnectionId()
  const activeServerName =
    remoteConnections.find(connection => connection.id === activeConnectionId)
      ?.name ?? 'Servers'
  const noDrag = phoneShell
    ? undefined
    : ({ WebkitAppRegion: 'no-drag' } as React.CSSProperties)
  // Same icon-xs size and gap as web access on a phone. The before box
  // grows the hit target to 44px without spreading the icons apart.
  const iconButtonClass = phoneShell
    ? 'relative rounded-md text-foreground/70 hover:text-foreground before:absolute before:-inset-2.5 before:content-[""]'
    : 'rounded-none text-foreground/70 hover:text-foreground'
  const serverLabel = resolveHeaderServerLabel(
    selectedProjectId,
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
      className={cn(
        phoneShell &&
          'border-b border-border/60 bg-background pt-[env(safe-area-inset-top)]',
        native && !phoneShell ? 'z-[60]' : 'z-50',
        className
      )}
    >
      <div
        {...(native && !phoneShell ? { 'data-tauri-drag-region': true } : {})}
        className={cn(
          'relative flex w-full shrink-0 items-center justify-between',
          'h-8',
          !phoneShell && 'bg-transparent md:px-2'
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
        <div className="flex items-center" style={noDrag}>
          {/* macOS traffic-light inset even when action buttons are hidden */}
          {zenMode && native && !phoneShell && isClientMacOS && (
            <div className="pl-[80px]" aria-hidden />
          )}
          {/* Left Action Buttons */}
          {!zenMode && (
            <div
              className={cn(
                'relative z-10 flex items-center gap-1',
                native && !phoneShell && isClientMacOS
                  ? 'mac-titlebar-actions'
                  : isMobile
                    ? phoneShell
                      ? 'pl-2'
                      : 'pl-2 pt-1'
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
                    className={iconButtonClass}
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
                    className={iconButtonClass}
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
              {phoneShell && (
                <Button
                  type="button"
                  variant="ghost"
                  aria-label="Switch Jean server"
                  className="relative h-6 max-w-[34vw] px-1.5 text-sm font-medium before:absolute before:-inset-2.5 before:content-['']"
                  onClick={() => setServersOpen(true)}
                >
                  <span className="truncate">{activeServerName}</span>
                </Button>
              )}
              {/* The project canvas / session view portals its actions menu here */}
              {!isMobile && (
                <div
                  ref={titleBarSlotRef(TITLEBAR_PROJECT_MENU_SLOT_ID)}
                  className="flex items-center"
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
                  {serverBadge}
                </span>
              )}
            </div>
          )}
        </div>

        {/* Center - Title / Unread indicator (inlined left in mobile zen) */}
        {mobileZen ? (
          <div
            className="relative z-10 flex min-w-0 flex-1 items-center pl-3 pr-1"
            style={noDrag}
          >
            <span className="truncate text-sm font-semibold text-foreground">
              {hideTitle ? '' : title}
            </span>
            {native && (
              <Badge
                variant="subtle"
                className={cn(SERVER_BADGE_CLASS, 'ml-2')}
              >
                {serverLabel}
              </Badge>
            )}
          </div>
        ) : (
          // Flex centering, not translate(-50%): a half-pixel transform blurs the title text
          <div
            className={
              phoneShell
                ? 'pointer-events-none absolute inset-0 flex items-center justify-center'
                : 'pointer-events-none absolute inset-0 flex items-center justify-center pt-1'
            }
            style={{ paddingLeft: contentInset }}
          >
            <div
              className="pointer-events-auto flex max-w-[50%] items-center gap-2 px-2"
              style={noDrag}
            >
              {native && (zenMode || isMobile) && serverBadge}
              {/* The project canvas portals its search box here */}
              {!isMobile && (
                <div
                  ref={titleBarSlotRef(TITLEBAR_CENTER_SLOT_ID)}
                  className="flex items-center empty:hidden"
                />
              )}
              <div className="min-w-0">
                <UnreadBell title={title} hideTitle={hideTitle} />
              </div>
            </div>
          </div>
        )}

        {/* Right side - Actions + Windows/Linux window controls (hidden in zen) */}
        <div
          className={cn(
            'flex items-center',
            !phoneShell && 'pt-1',
            isMobile && 'pr-2'
          )}
          style={noDrag}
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
              {/* The right panel portals its Open in / Add tab actions here */}
              {!isMobile && (
                <div
                  ref={titleBarSlotRef(TITLEBAR_RIGHT_PANEL_SLOT_ID)}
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
                      iconButtonClass,
                      fileBrowserVisible && 'bg-muted/50 text-foreground'
                    )}
                    aria-pressed={fileBrowserVisible}
                    aria-label={
                      fileBrowserVisible
                        ? 'Hide right panel'
                        : 'Show right panel'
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
          {native && !phoneShell && isClientLinux && <LinuxWindowControls />}
        </div>
      </div>
      {phoneShell && (
        <RemoteConnectionsDialog
          open={serversOpen}
          onOpenChange={setServersOpen}
          showTrigger={false}
        />
      )}
    </div>
  )
}

export default TitleBar
