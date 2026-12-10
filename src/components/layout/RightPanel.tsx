import { useEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import {
  TITLEBAR_RIGHT_PANEL_SLOT_ID,
  useTitleBarSlot,
} from '@/components/titlebar/breadcrumb-slot'
import {
  CircleDot,
  Folder,
  GitPullRequest,
  Globe,
  Plus,
  ShieldAlert,
  Terminal,
  X,
} from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { TerminalView } from '@/components/chat/TerminalView'
import { BrowserView } from '@/components/browser/BrowserView'
import { FileBrowserSidebar } from '@/components/file-browser/FileBrowserSidebar'
import { GitHubItemView } from '@/components/github/GitHubItemPanel'
import { useAttachedGitHubItems } from '@/components/github/use-attached-github-items'
import { cn } from '@/lib/utils'
import { isNativeApp } from '@/lib/environment'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { useIsMobile } from '@/hooks/use-mobile'
import { resolveRightPanelWorktreeId } from '@/lib/right-panel'
import { useUIStore, type RightPanelTab } from '@/store/ui-store'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useTerminalStore } from '@/store/terminal-store'
import { useBrowserStore } from '@/store/browser-store'
import { useProjects, useWorktree } from '@/services/projects'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import {
  githubItemKey,
  githubItemLabel,
  useGitHubItemPanelStore,
  type GitHubItemType,
} from '@/store/github-item-panel-store'

interface PanelTab {
  id: RightPanelTab
  label: string
  icon: typeof Folder
}

// The menu's first-letter typeahead matches each shortcut letter.
const TABS: (PanelTab & { shortcut: string })[] = [
  { id: 'files', label: 'Files', icon: Folder, shortcut: 'F' },
  { id: 'terminal', label: 'Terminal', icon: Terminal, shortcut: 'T' },
  { id: 'browser', label: 'Browser', icon: Globe, shortcut: 'B' },
]

const GITHUB_ITEM_ICONS: Record<GitHubItemType, typeof Folder> = {
  pr: GitPullRequest,
  issue: CircleDot,
  security: ShieldAlert,
  advisory: ShieldAlert,
}

function useRightPanelWorktreeId(): string | null {
  const sessionChatModalOpen = useUIStore(state => state.sessionChatModalOpen)
  const sessionChatModalWorktreeId = useUIStore(
    state => state.sessionChatModalWorktreeId
  )
  const activeWorktreeId = useChatStore(state => state.activeWorktreeId)
  const selectedWorktreeId = useProjectsStore(state => state.selectedWorktreeId)
  return resolveRightPanelWorktreeId({
    sessionChatModalOpen,
    sessionChatModalWorktreeId,
    activeWorktreeId,
    selectedWorktreeId,
  })
}

/** Open a tab. Terminal and browser go through their stores so every
 * open path (menu, shortcut, script run) behaves the same. */
function selectTab(tab: RightPanelTab, worktreeId: string | null) {
  if (tab === 'terminal' && worktreeId) {
    useTerminalStore.getState().setModalTerminalOpen(worktreeId, true)
  } else if (tab === 'browser' && worktreeId) {
    useBrowserStore.getState().setModalOpen(worktreeId, true)
  } else {
    useUIStore.getState().openRightPanelTab(tab)
  }
}

function EmptyState({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex h-full items-center justify-center p-4 text-center text-xs text-muted-foreground">
      {children}
    </div>
  )
}

/**
 * Right side panel with tabs for the worktree: files, terminal and browser.
 * Visibility is `fileBrowserVisible` in the UI store.
 */
export function RightPanel() {
  const tab = useUIStore(state => state.rightPanelTab)
  const openTabs = useUIStore(state => state.rightPanelOpenTabs)
  const isMobile = useIsMobile()
  const zenMode = useUIStore(state => state.zenMode)
  // Desktop: Add tab lives in the window title bar
  const titleBarSlot = useTitleBarSlot(
    TITLEBAR_RIGHT_PANEL_SLOT_ID,
    !isMobile && !zenMode
  )
  const panelWidth = useUIStore(state => state.fileBrowserSize)
  const worktreeId = useRightPanelWorktreeId()
  const { data: worktree } = useWorktree(worktreeId)
  const { data: projects = [] } = useProjects()
  const registeredPath = useChatStore(state =>
    worktreeId ? state.worktreePaths[worktreeId] : undefined
  )
  const worktreePath = worktree?.path ?? registeredPath ?? null
  const project = worktree
    ? projects.find(p => p.id === worktree.project_id)
    : undefined
  const isServer = !!project?.server
  const openedItem = useGitHubItemPanelStore(state =>
    worktreeId ? state.items[worktreeId] : undefined
  )
  const attachedItems = useAttachedGitHubItems(worktreeId)
  // Every attached item gets its own tab, plus an opened item that is not attached
  const githubItems =
    openedItem &&
    !attachedItems.some(i => githubItemKey(i) === githubItemKey(openedItem))
      ? [...attachedItems, openedItem]
      : attachedItems
  // A worktree with an attached issue/PR always shows it, even if none was opened
  const githubItem = openedItem ?? githubItems[0]
  const githubItemSelectedKey = githubItem ? githubItemKey(githubItem) : null
  const { data: gitProviderInfo } = useProjectGitProvider(worktreePath, {
    projectId: worktree?.project_id,
  })
  const prShort = providerLabels(
    gitProviderInfo?.provider ?? 'github'
  ).pullRequestShort

  const canShowWorktreeTab = !!worktreeId && !!worktreePath
  const available = TABS.filter(t => {
    // The phone app has no web view for the browser tab.
    if (t.id === 'browser')
      return isNativeApp() && hasLocalMachine() && !isServer
    if (t.id === 'terminal') return !isServer
    return true
  })
  // GitHub tabs are pinned first and cannot be closed
  const tabs: PanelTab[] = openTabs.flatMap(id =>
    available.filter(t => t.id === id)
  )
  const hasGitHubTab = githubItems.length > 0
  const activeTab =
    (tab === 'github' && hasGitHubTab) || tabs.some(t => t.id === tab)
      ? tab
      : hasGitHubTab
        ? 'github'
        : (tabs[0]?.id ?? null)

  // Show the item each time the panel opens or moves to another worktree,
  // but keep the tab the panel was opened on (e.g. terminal via ⌘`)
  const autoSelectedFor = useRef<string | null>(null)
  const mountWorktreeId = useRef(worktreeId)
  useEffect(() => {
    if (!hasGitHubTab || !worktreeId) return
    if (autoSelectedFor.current === worktreeId) return
    autoSelectedFor.current = worktreeId
    const ui = useUIStore.getState()
    if (worktreeId === mountWorktreeId.current && ui.rightPanelOpenedOnTab) {
      return
    }
    ui.openRightPanelTab('github')
  }, [hasGitHubTab, worktreeId])

  const closeTab = (id: RightPanelTab) => {
    const ui = useUIStore.getState()
    ui.closeRightPanelTab(id)
    // Closing the last other tab must not hide the pinned GitHub tab
    if (hasGitHubTab && !useUIStore.getState().fileBrowserVisible) {
      ui.openRightPanelTab('github')
    }
  }

  const addTabMenu = (
    <DropdownMenu>
      <Tooltip>
        <TooltipTrigger asChild>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label="Add tab"
              data-testid="right-panel-add-tab"
              className={cn(
                'shrink-0',
                titleBarSlot
                  ? 'rounded-none text-foreground/70 hover:text-foreground'
                  : 'text-muted-foreground hover:text-foreground'
              )}
            >
              <Plus className="size-3.5" />
            </Button>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent side="bottom">Add tab</TooltipContent>
      </Tooltip>
      <DropdownMenuContent align="start" className="min-w-44">
        {available.map(({ id, label, icon: Icon, shortcut }) => (
          <DropdownMenuItem
            key={id}
            disabled={id !== 'files' && !canShowWorktreeTab}
            onSelect={() => selectTab(id, worktreeId)}
          >
            <Icon className="size-4" />
            {label}
            <DropdownMenuShortcut>{shortcut}</DropdownMenuShortcut>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
  return (
    <div className="flex h-full min-h-0 flex-col">
      {titleBarSlot && createPortal(addTabMenu, titleBarSlot)}
      {/* h-10: same height as the chat session tabs and the canvas filter
          row so their bottom borders line up */}
      <div className="flex h-10 shrink-0 items-center gap-0.5 border-b border-border/20 px-1">
        <div
          role="tablist"
          aria-label="Right panel"
          className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto scrollbar-hide"
        >
          {githubItems.map(item => {
            const key = githubItemKey(item)
            const Icon = GITHUB_ITEM_ICONS[item.type]
            const selected =
              activeTab === 'github' && key === githubItemSelectedKey
            return (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={selected}
                data-testid={`right-panel-tab-github-${key}`}
                onClick={() =>
                  worktreeId &&
                  useGitHubItemPanelStore.getState().openItem(worktreeId, item)
                }
                className={cn(
                  'flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:bg-muted/50 hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring',
                  selected && 'bg-muted text-foreground'
                )}
              >
                <Icon className="size-3.5" />
                {githubItemLabel(item, prShort)}
              </button>
            )
          })}
          {tabs.map(({ id, label, icon: Icon }) => (
            <div
              key={id}
              className={cn(
                'group/tab flex h-7 shrink-0 items-center rounded-md text-muted-foreground hover:bg-muted/50 hover:text-foreground',
                activeTab === id && 'bg-muted text-foreground'
              )}
            >
              <button
                type="button"
                role="tab"
                aria-selected={activeTab === id}
                data-testid={`right-panel-tab-${id}`}
                onClick={() => selectTab(id, worktreeId)}
                className="flex h-full items-center gap-1.5 pl-2 text-xs focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              >
                <Icon className="size-3.5" />
                {label}
              </button>
              <button
                type="button"
                aria-label={`Close ${label} tab`}
                onClick={() => closeTab(id)}
                className="ml-0.5 mr-1 flex size-4 items-center justify-center rounded opacity-60 hover:bg-accent-foreground/10 hover:opacity-100 [@media(pointer:fine)]:opacity-0 [@media(pointer:fine)]:group-hover/tab:opacity-60 focus-visible:opacity-100"
              >
                <X className="size-3" />
              </button>
            </div>
          ))}
          {!titleBarSlot && addTabMenu}
        </div>
        {isMobile && (
          <Button
            variant="ghost"
            size="icon"
            className="h-8 w-8 shrink-0"
            onClick={() => useUIStore.getState().setFileBrowserVisible(false)}
            aria-label="Close right panel"
          >
            <X className="size-4" />
          </Button>
        )}
      </div>

      <div role="tabpanel" className="min-h-0 flex-1 overflow-hidden">
        {activeTab === null && (
          <EmptyState>Add a tab with the + button.</EmptyState>
        )}
        {activeTab === 'files' && <FileBrowserSidebar />}
        {activeTab === 'github' && githubItem && (
          <GitHubItemView key={JSON.stringify(githubItem)} {...githubItem} />
        )}
        {(activeTab === 'terminal' || activeTab === 'browser') &&
          !canShowWorktreeTab && (
            <EmptyState>Open a worktree to use this tab.</EmptyState>
          )}
        {activeTab === 'terminal' && worktreeId && worktreePath && (
          // data-terminal-root keeps Escape inside the terminal from closing
          // the session view.
          <div data-terminal-root="true" className="h-full">
            <TerminalView
              key={worktreeId}
              worktreeId={worktreeId}
              worktreePath={worktreePath}
              isWorktreeActive
              variant="panel"
            />
          </div>
        )}
        {activeTab === 'browser' && worktreeId && worktreePath && (
          <div className="h-full pl-1">
            <BrowserView
              key={worktreeId}
              worktreeId={worktreeId}
              isVisible
              relayoutNonce={panelWidth}
            />
          </div>
        )}
      </div>
    </div>
  )
}
