import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  ExternalLink,
  Eye,
  Loader2,
  RefreshCw,
  Wand2,
} from '@/components/icons/reicon'
import { Kbd } from '@/components/ui/kbd'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useIsMobile } from '@/hooks/use-mobile'
import { isNativeApp } from '@/lib/environment'
import { getModifierSymbol } from '@/lib/platform'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { Popover, PopoverContent, PopoverAnchor } from '@/components/ui/popover'
import { cn } from '@/lib/utils'
import { BOTTOM_UP_LIST_CLASS } from './mention-list'
import { isLinearAuthError } from '@/services/linear'
import {
  ADVISORY_STATE_COLORS,
  IssuePreviewModal,
} from '@/components/worktree/IssuePreviewModal'
import { ContextLinkBadge } from '@/components/worktree/ContextLinkBadge'
import { BulkInvestigateBar } from '@/components/worktree/BulkInvestigateBar'
import { ItemSelectCheckbox } from '@/components/worktree/ItemSelectCheckbox'
import {
  contextLinkMatchLabel,
  openContextLinkMatch,
  useContextLinkUsage,
  type ContextLinkRef,
} from '@/hooks/useContextLinkUsage'
import {
  type ContextMentionItem,
  type ContextMentionType,
  useContextMentionData,
} from './hooks/useContextMentionData'
import { Badge } from '@/components/ui/badge'
import { COMPOSER_SURFACE_CLASS } from './composer-surface'
import { isInvestigableContextItem } from './context-mention-investigation'

const githubContextQueries = new Set([
  'issues',
  'prs',
  'issue-search',
  'pr-search',
  'issue-by-number',
  'pr-by-number',
  'discussions',
  'discussion-search',
  'discussion',
  'security-alerts',
  'security-alert',
  'advisories',
  'advisory',
])
const linearContextQueries = new Set([
  'issues',
  'issue-search',
  'issue-by-number',
])

const DEFAULT_LIST_LIMIT = 8
type ContextMentionTab = ContextMentionType | 'all'

const tabLabels: Record<ContextMentionTab, string> = {
  all: 'All',
  issue: 'Issues',
  pr: 'PRs',
  discussion: 'Discussions',
  security: 'Dependabot',
  advisory: 'Advisories',
  linear: 'Linear',
}

const loadMoreLabels: Partial<Record<ContextMentionType, string>> = {
  issue: 'issues',
  pr: 'pull requests',
  discussion: 'discussions',
}
/**
 * "Load more" limits per project, filter, and search. Kept at module level so
 * they survive closing the menu; cleared only by refresh or an app restart.
 */
const loadedLimits = new Map<string, number>()

function limitKeyPrefix(projectPath: string | null, projectId: string | null) {
  return `${projectPath ?? ''}\0${projectId ?? ''}\0`
}

interface PreviewTarget {
  type: 'issue' | 'pr' | 'security' | 'advisory'
  number: number
  ghsaId?: string
}

function getPreviewTarget(item: ContextMentionItem): PreviewTarget | null {
  if (item.issue) return { type: 'issue', number: item.issue.number }
  if (item.pr) return { type: 'pr', number: item.pr.number }
  if (item.securityAlert)
    return { type: 'security', number: item.securityAlert.number }
  if (item.advisory)
    return { type: 'advisory', number: 0, ghsaId: item.advisory.ghsaId }
  return null
}

function getLinkRef(item: ContextMentionItem): ContextLinkRef | null {
  if (item.issue) return { type: 'issue', id: item.issue.number }
  if (item.pr) return { type: 'pr', id: item.pr.number }
  if (item.discussion) return { type: 'discussion', id: item.discussion.number }
  if (item.securityAlert)
    return { type: 'security', id: item.securityAlert.number }
  if (item.advisory) return { type: 'advisory', id: item.advisory.ghsaId }
  if (item.linearIssue)
    return { type: 'linear', id: item.linearIssue.identifier }
  return null
}

function isTextInput(target: EventTarget) {
  return (
    target instanceof HTMLElement &&
    (target.tagName === 'INPUT' ||
      target.tagName === 'TEXTAREA' ||
      target.isContentEditable)
  )
}

/**
 * Bulk button labels. PRs always get one new worktree each; other items
 * share one new session, or (separate) get one session each.
 */
export function getInvestigateLabels(items: ContextMentionItem[]): {
  action: string
  separate?: string
} {
  const prs = items.filter(item => item.type === 'pr').length
  const others = items.length - prs
  const worktrees = `${prs} new ${prs === 1 ? 'worktree' : 'worktrees'}`
  if (others === 0) return { action: `Investigate in ${worktrees}` }
  if (prs === 0) {
    return {
      action: `Investigate ${others} in one session`,
      separate:
        others > 1 ? `Investigate ${others} in separate sessions` : undefined,
    }
  }
  return {
    action: `Investigate in one session + ${worktrees}`,
    separate:
      others > 1
        ? `Investigate in separate sessions + ${worktrees}`
        : undefined,
  }
}

export interface ContextMentionPopoverHandle {
  moveUp: () => void
  moveDown: () => void
  selectCurrent: (investigate?: boolean) => void
  /** Toggles the highlighted row's checkbox; returns false when it has none. */
  toggleCurrent: () => boolean
  /**
   * Investigates the checked items; returns false when none are checked.
   * Mod+Enter starts one session per item; Mod+Shift+Enter (`oneSession`)
   * starts one session for all of them.
   */
  investigateChecked: (oneSession: boolean) => boolean
}

interface ContextMentionPopoverProps {
  projectPath: string | null
  projectId: string | null
  /** Current session; its own links are not reported as duplicates */
  sessionId?: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onSelectContext: (item: ContextMentionItem, investigate?: boolean) => void
  /**
   * Enables multi-select of issues, PRs, security alerts, and advisories.
   * Each PR gets its own new worktree. For other items, `separate` starts one
   * new session per item; otherwise one new session investigates all of them.
   */
  onInvestigateInNewSession?: (
    items: ContextMentionItem[],
    separate: boolean
  ) => void
  searchQuery: string
  anchorPosition: { top: number; left: number } | null
  containerWidth?: number
  handleRef?: React.RefObject<ContextMentionPopoverHandle | null>
}

export function ContextMentionPopover({
  projectPath,
  projectId,
  sessionId,
  open,
  onOpenChange,
  onSelectContext,
  onInvestigateInNewSession,
  searchQuery,
  anchorPosition,
  containerWidth,
  handleRef,
}: ContextMentionPopoverProps) {
  const queryClient = useQueryClient()
  const isMobile = useIsMobile()
  const showKeyboardHints = isNativeApp() && !isMobile
  const actionButtonClass = cn(
    'inline-flex shrink-0 items-center justify-center self-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground',
    isMobile ? 'size-8' : 'size-6'
  )
  const [includeClosed, setIncludeClosed] = useState(false)
  const [menuSearch, setMenuSearch] = useState('')
  const [activeTab, setActiveTab] = useState<ContextMentionTab>('all')
  const [, setLimitsVersion] = useState(0)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const [previewTarget, setPreviewTarget] = useState<PreviewTarget | null>(null)
  // Keyed by item id; kept across searches so items from several searches
  // can be investigated together
  const [checkedItems, setCheckedItems] = useState<
    Map<string, ContextMentionItem>
  >(() => new Map())
  const query = menuSearch || searchQuery
  const limitKey = (group: ContextMentionType) =>
    `${limitKeyPrefix(projectPath, projectId)}${includeClosed}\0${group}\0${query}`
  const limitFor = (group: ContextMentionType) =>
    loadedLimits.get(limitKey(group)) ?? DEFAULT_LIST_LIMIT
  const { groups, sections, isFetching, loadMoreDiscussions } =
    useContextMentionData({
      open,
      projectPath,
      projectId,
      query,
      includeClosed,
      issueLimit: limitFor('issue'),
      prLimit: limitFor('pr'),
      discussionLimit: limitFor('discussion'),
    })
  const loadMore = (group: ContextMentionType) => {
    const limit = limitFor(group) + DEFAULT_LIST_LIMIT
    loadedLimits.set(limitKey(group), limit)
    setLimitsVersion(version => version + 1)
    if (group === 'discussion') loadMoreDiscussions(limit)
  }
  const { getMatches, currentWorktreeId } = useContextLinkUsage({
    enabled: open,
    projectId,
    projectPath,
    currentSessionId: sessionId,
  })
  const listRef = useRef<HTMLDivElement>(null)
  const [selectedIndex, setSelectedIndex] = useState(0)

  // Prop-driven resets, adjusted during render so the stale list position
  // never paints. Local filter changes (menuSearch, includeClosed) reset in
  // their own event handlers.
  const [resetDeps, setResetDeps] = useState({ open, searchQuery, projectPath })
  if (
    resetDeps.open !== open ||
    resetDeps.searchQuery !== searchQuery ||
    resetDeps.projectPath !== projectPath
  ) {
    setResetDeps({ open, searchQuery, projectPath })
    if (open) {
      setSelectedIndex(0)
      setActiveTab('all')
      if (!resetDeps.open) {
        setMenuSearch('')
        setCheckedItems(new Map())
      }
    }
  }

  // Tabs narrow the list to one section. Search always covers every
  // section: typing switches back to "All".
  const currentTab = sections.some(group => group.id === activeTab)
    ? activeTab
    : 'all'
  const visibleGroups = useMemo(
    () =>
      currentTab === 'all'
        ? groups
        : groups.filter(group => group.id === currentTab),
    [currentTab, groups]
  )
  const flatItems = useMemo(
    () => visibleGroups.flatMap(group => group.items),
    [visibleGroups]
  )

  const clampedSelectedIndex = Math.min(
    selectedIndex,
    Math.max(0, flatItems.length - 1)
  )

  // A PR is investigated on its own branch, in a new worktree
  const investigatesInNewWorktree = (item: ContextMentionItem) =>
    item.type === 'pr' && Boolean(onInvestigateInNewSession)
  const investigateRowLabel = (item: ContextMentionItem) =>
    investigatesInNewWorktree(item)
      ? `Investigate ${item.label} in a new worktree`
      : `Add ${item.label} and start investigating`

  const handleSelect = useCallback(
    (item: ContextMentionItem, investigate = false) => {
      onOpenChange(false)
      // Do not start a second investigation of an item that already has one
      const linkRef = investigate ? getLinkRef(item) : null
      const existing = linkRef ? getMatches(linkRef)[0] : undefined
      if (existing) {
        openContextLinkMatch(existing)
        toast.info(
          `${item.label} is already in ${contextLinkMatchLabel(existing, currentWorktreeId)} — opened it`
        )
        return
      }
      if (investigate && item.type === 'pr' && onInvestigateInNewSession) {
        onInvestigateInNewSession([item], false)
        return
      }
      onSelectContext(item, investigate)
    },
    [
      currentWorktreeId,
      getMatches,
      onInvestigateInNewSession,
      onOpenChange,
      onSelectContext,
    ]
  )

  const handleRefresh = useCallback(async () => {
    if (!projectPath && !projectId) return
    setIsRefreshing(true)
    const prefix = limitKeyPrefix(projectPath, projectId)
    for (const key of loadedLimits.keys()) {
      if (key.startsWith(prefix)) loadedLimits.delete(key)
    }
    setLimitsVersion(version => version + 1)
    try {
      const results = await Promise.allSettled([
        queryClient.invalidateQueries(
          {
            predicate: ({ queryKey }) =>
              Boolean(projectPath) &&
              queryKey[0] === 'github' &&
              queryKey[2] === projectPath &&
              githubContextQueries.has(String(queryKey[1])),
          },
          { throwOnError: true }
        ),
        queryClient.invalidateQueries(
          {
            predicate: ({ queryKey }) =>
              Boolean(projectId) &&
              queryKey[0] === 'linear' &&
              queryKey[2] === projectId &&
              linearContextQueries.has(String(queryKey[1])),
          },
          { throwOnError: true }
        ),
      ])
      // Linear is optional: a missing/invalid key is not a refresh failure
      const failure = results.find(
        (result): result is PromiseRejectedResult =>
          result.status === 'rejected' && !isLinearAuthError(result.reason)
      )
      if (failure) {
        toast.error(`Failed to refresh context links: ${failure.reason}`)
      }
    } finally {
      setIsRefreshing(false)
    }
  }, [projectId, projectPath, queryClient])

  const resetListPosition = useCallback(() => setSelectedIndex(0), [])

  const isCheckable = (item: ContextMentionItem) =>
    Boolean(onInvestigateInNewSession) && isInvestigableContextItem(item)

  const toggleChecked = useCallback(
    (item: ContextMentionItem, checked: boolean) => {
      setCheckedItems(prev => {
        const next = new Map(prev)
        if (checked) next.set(item.id, item)
        else next.delete(item.id)
        return next
      })
    },
    []
  )

  const handleInvestigateChecked = useCallback(
    (separate: boolean) => {
      if (!onInvestigateInNewSession) return
      // Skip items that already have an investigation, like single Investigate
      const items = [...checkedItems.values()]
      const fresh = items.filter(item => {
        const linkRef = getLinkRef(item)
        return !linkRef || getMatches(linkRef).length === 0
      })
      const skipped = items.length - fresh.length
      if (skipped > 0) {
        toast.info(
          `Skipped ${skipped} already investigated ${skipped === 1 ? 'item' : 'items'}`
        )
      }
      if (fresh.length === 0) return
      onOpenChange(false)
      onInvestigateInNewSession(fresh, separate)
    },
    [checkedItems, getMatches, onInvestigateInNewSession, onOpenChange]
  )

  const investigateLabels = getInvestigateLabels([...checkedItems.values()])

  // Mod+Enter: one session per item; Mod+Shift+Enter: one new session
  const investigateChecked = useCallback(
    (oneSession: boolean) => {
      if (!onInvestigateInNewSession || checkedItems.size === 0) return false
      handleInvestigateChecked(!oneSession && checkedItems.size > 1)
      return true
    },
    [checkedItems.size, handleInvestigateChecked, onInvestigateInNewSession]
  )

  const toggleCurrent = useCallback(() => {
    const item = flatItems[clampedSelectedIndex]
    if (!item || !onInvestigateInNewSession || !isInvestigableContextItem(item))
      return false
    toggleChecked(item, !checkedItems.has(item.id))
    return true
  }, [
    checkedItems,
    clampedSelectedIndex,
    flatItems,
    onInvestigateInNewSession,
    toggleChecked,
  ])

  const moveUp = useCallback(
    () =>
      setSelectedIndex(i => Math.min(i + 1, Math.max(0, flatItems.length - 1))),
    [flatItems.length]
  )
  const moveDown = useCallback(
    () => setSelectedIndex(i => Math.max(i - 1, 0)),
    []
  )

  // Keys while focus is inside the menu but not in a text field (for example
  // after a checkbox click). Capture phase: row checkboxes stop propagation.
  // Shift+Space toggles in text fields too, where plain Space types.
  const handleMenuKeyDownCapture = (event: React.KeyboardEvent) => {
    const isShiftSpace = event.key === ' ' && event.shiftKey
    if (isTextInput(event.target) && !isShiftSpace) return
    switch (event.key) {
      case 'ArrowUp':
        moveUp()
        break
      case 'ArrowDown':
        moveDown()
        break
      case ' ':
        if (!toggleCurrent()) return
        break
      case 'Enter':
        if (!(event.metaKey || event.ctrlKey)) return
        if (!investigateChecked(event.shiftKey)) return
        break
      default:
        return
    }
    event.preventDefault()
    event.stopPropagation()
  }

  useImperativeHandle(
    handleRef,
    () => ({
      // List renders bottom-up: ArrowUp moves to the next (worse) match.
      moveUp,
      moveDown,
      selectCurrent: (investigate = false) => {
        const item = flatItems[clampedSelectedIndex]
        if (item) handleSelect(item, investigate)
      },
      toggleCurrent,
      investigateChecked,
    }),
    [
      clampedSelectedIndex,
      flatItems,
      handleSelect,
      investigateChecked,
      moveDown,
      moveUp,
      toggleCurrent,
    ]
  )

  useEffect(() => {
    const list = listRef.current
    if (!list) return
    list
      .querySelector(`[data-flat-index="${clampedSelectedIndex}"]`)
      ?.scrollIntoView({ block: 'nearest' })
  }, [clampedSelectedIndex])

  if (!open || !anchorPosition) return null

  let flatIndex = -1

  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverAnchor
        className="-mx-4 md:-mx-6"
        style={{
          position: 'absolute',
          top: anchorPosition.top,
          left: 0,
          right: 0,
          pointerEvents: 'none',
        }}
      />
      <PopoverContent
        className={cn(
          'overflow-hidden rounded-lg p-0 shadow-lg',
          COMPOSER_SURFACE_CLASS
        )}
        style={containerWidth ? { width: containerWidth } : undefined}
        align="start"
        collisionPadding={0}
        side="top"
        sideOffset={20}
        onOpenAutoFocus={e => e.preventDefault()}
        onKeyDownCapture={handleMenuKeyDownCapture}
        onCloseAutoFocus={e => e.preventDefault()}
        // Keep the list open while the preview modal is on top of it
        onInteractOutside={e => {
          if (previewTarget) e.preventDefault()
        }}
      >
        <div className="flex items-center justify-between border-b border-border/30 px-3 py-1.5">
          <span className="text-xs font-medium text-muted-foreground">
            Context links
          </span>
          <div className="flex items-center gap-1">
            {showKeyboardHints && onInvestigateInNewSession && (
              <span className="mr-1 flex items-center gap-1 text-2xs text-muted-foreground">
                <Kbd>Shift+Space</Kbd> select
              </span>
            )}
            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  type="button"
                  aria-label="Refresh context links"
                  disabled={isRefreshing || (!projectPath && !projectId)}
                  onClick={() => void handleRefresh()}
                  className="flex size-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50"
                >
                  <RefreshCw
                    className={cn('size-3.5', isRefreshing && 'animate-spin')}
                  />
                </button>
              </TooltipTrigger>
              <TooltipContent>Refresh context links</TooltipContent>
            </Tooltip>
            <button
              type="button"
              onClick={() => {
                setIncludeClosed(value => !value)
                resetListPosition()
              }}
              className={cn(
                'rounded px-1.5 py-0.5 text-xs transition-colors',
                includeClosed
                  ? 'bg-muted text-foreground'
                  : 'text-muted-foreground hover:bg-muted hover:text-foreground'
              )}
            >
              {includeClosed
                ? 'Showing closed/merged'
                : 'Include closed/merged'}
            </button>
          </div>
        </div>
        {sections.length > 0 && (
          <div
            role="tablist"
            aria-label="Context link sections"
            className="scrollbar-hide flex gap-1 overflow-x-auto border-b border-border/30 px-2 py-1"
          >
            {(['all', ...sections.map(group => group.id)] as const).map(tab => {
              const tabGroup =
                tab === 'all' ? null : sections.find(group => group.id === tab)
              const isActive = tab === currentTab
              return (
                <button
                  key={tab}
                  type="button"
                  role="tab"
                  aria-selected={isActive}
                  onClick={() => {
                    setActiveTab(tab)
                    resetListPosition()
                  }}
                  className={cn(
                    'flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-xs transition-colors',
                    isActive
                      ? 'bg-muted text-foreground'
                      : 'text-muted-foreground hover:bg-muted hover:text-foreground'
                  )}
                >
                  {tabLabels[tab]}
                  {tabGroup && (
                    <span className="tabular-nums opacity-70">
                      {tabGroup.items.length}
                      {tabGroup.hasMore ? '+' : ''}
                    </span>
                  )}
                </button>
              )
            })}
          </div>
        )}
        <Command label="Search issues and context links" shouldFilter={false}>
          <CommandInput
            placeholder="Search all sections..."
            value={menuSearch}
            onValueChange={value => {
              setMenuSearch(value)
              setActiveTab('all')
              resetListPosition()
            }}
            onKeyDown={event => {
              event.stopPropagation()
              switch (event.key) {
                case 'ArrowUp':
                  event.preventDefault()
                  moveUp()
                  break
                case 'ArrowDown':
                  event.preventDefault()
                  moveDown()
                  break
                case 'Enter': {
                  event.preventDefault()
                  if (
                    (event.metaKey || event.ctrlKey) &&
                    investigateChecked(event.shiftKey)
                  )
                    break
                  const item = flatItems[clampedSelectedIndex]
                  if (item) handleSelect(item, event.shiftKey)
                  break
                }
                case 'Escape':
                  event.preventDefault()
                  onOpenChange(false)
                  break
              }
            }}
          />
          <CommandList
            ref={listRef}
            className={cn(
              'min-h-[280px] max-h-[min(420px,60vh)]',
              BOTTOM_UP_LIST_CLASS
            )}
          >
            {flatItems.length === 0 ? (
              <CommandEmpty>
                <div className="flex items-center justify-center gap-2">
                  {isFetching && (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  )}
                  <span>
                    {isFetching ? 'Searching contexts...' : 'No contexts found'}
                  </span>
                </div>
              </CommandEmpty>
            ) : (
              visibleGroups.map(group => (
                <CommandGroup key={group.id} aria-label={group.heading}>
                  {group.items.map(item => {
                    flatIndex += 1
                    const itemIndex = flatIndex
                    const preview = projectPath ? getPreviewTarget(item) : null
                    const linkRef = getLinkRef(item)
                    const matches = linkRef ? getMatches(linkRef) : []
                    const existing = matches[0]
                    const isSelected = itemIndex === clampedSelectedIndex
                    return (
                      <CommandItem
                        key={item.id}
                        data-flat-index={itemIndex}
                        value={`${item.type}:${item.label}:${item.title}`}
                        onSelect={() => handleSelect(item)}
                        className={cn(
                          'group/ctx flex cursor-pointer items-start gap-2 py-1.5',
                          'data-[selected=true]:bg-transparent data-[selected=true]:text-foreground',
                          isSelected && '!bg-accent !text-accent-foreground'
                        )}
                      >
                        {isCheckable(item) && (
                          <div className="self-center">
                            <ItemSelectCheckbox
                              checked={checkedItems.has(item.id)}
                              ariaLabel={`Select ${item.label}`}
                              onCheckedChange={checked => {
                                toggleChecked(item, checked)
                                setSelectedIndex(itemIndex)
                              }}
                            />
                          </div>
                        )}
                        <div className="min-w-0 flex-1 self-center line-clamp-2 break-words text-sm">
                          <span className="mr-2 font-mono text-xs text-muted-foreground">
                            {item.label}
                          </span>
                          <span>{item.title}</span>
                        </div>
                        <ContextLinkBadge
                          matches={matches}
                          currentWorktreeId={currentWorktreeId}
                          onOpen={match => {
                            onOpenChange(false)
                            openContextLinkMatch(match)
                          }}
                        />
                        {item.advisory && (
                          <span
                            className={cn(
                              'self-center text-2xs font-medium capitalize',
                              ADVISORY_STATE_COLORS[item.advisory.state] ??
                                'text-muted-foreground'
                            )}
                          >
                            {item.advisory.state}
                          </span>
                        )}
                        {item.badge && (
                          <Badge
                            variant="subtle"
                            className="self-center text-2xs uppercase"
                          >
                            {item.badge}
                          </Badge>
                        )}
                        {preview && (
                          <Tooltip>
                            <TooltipTrigger asChild>
                              <button
                                type="button"
                                aria-label={`Preview ${item.label}`}
                                className={actionButtonClass}
                                onClick={event => {
                                  event.stopPropagation()
                                  setPreviewTarget(preview)
                                }}
                              >
                                <Eye className="size-3.5" />
                              </button>
                            </TooltipTrigger>
                            <TooltipContent>
                              Preview {item.label}
                            </TooltipContent>
                          </Tooltip>
                        )}
                        {isInvestigableContextItem(item) && (
                          <Tooltip>
                            <TooltipTrigger asChild>
                              <button
                                type="button"
                                aria-label={
                                  existing
                                    ? `Open existing investigation of ${item.label}`
                                    : investigateRowLabel(item)
                                }
                                className={actionButtonClass}
                                onClick={event => {
                                  event.stopPropagation()
                                  handleSelect(item, true)
                                }}
                              >
                                {existing ? (
                                  <ExternalLink className="size-3.5" />
                                ) : (
                                  <Wand2 className="size-3" />
                                )}
                              </button>
                            </TooltipTrigger>
                            <TooltipContent className="flex items-center gap-2">
                              {existing
                                ? `Open ${contextLinkMatchLabel(existing, currentWorktreeId)}`
                                : investigateRowLabel(item)}
                              {showKeyboardHints && isSelected && (
                                <Kbd>Shift+Enter</Kbd>
                              )}
                            </TooltipContent>
                          </Tooltip>
                        )}
                      </CommandItem>
                    )
                  })}
                  {/* Last child renders on top (the list is flex-col-reverse) */}
                  <div className="flex items-center justify-between gap-2 px-2 py-1.5 text-xs font-medium text-muted-foreground">
                    <span>{group.heading}</span>
                    {group.hasMore && loadMoreLabels[group.id] && (
                      <button
                        type="button"
                        className="rounded px-1.5 py-0.5 text-2xs font-normal hover:bg-muted hover:text-foreground"
                        onClick={() => loadMore(group.id)}
                      >
                        Load more {loadMoreLabels[group.id]}
                      </button>
                    )}
                  </div>
                </CommandGroup>
              ))
            )}
          </CommandList>
        </Command>
        {onInvestigateInNewSession && checkedItems.size > 0 && (
          <BulkInvestigateBar
            count={checkedItems.size}
            actionLabel={investigateLabels.action}
            onClear={() => setCheckedItems(new Map())}
            secondaryActionLabel={investigateLabels.separate}
            onSecondaryAction={() => handleInvestigateChecked(true)}
            actionKbd={
              showKeyboardHints
                ? `${getModifierSymbol()}+Shift+Enter`
                : undefined
            }
            secondaryActionKbd={
              showKeyboardHints ? `${getModifierSymbol()}+Enter` : undefined
            }
            onInvestigate={() => handleInvestigateChecked(false)}
            className="pb-2.5"
          />
        )}
      </PopoverContent>
      {projectPath && previewTarget && (
        <IssuePreviewModal
          open
          onOpenChange={isOpen => {
            if (!isOpen) setPreviewTarget(null)
          }}
          projectPath={projectPath}
          projectId={projectId}
          type={previewTarget.type}
          number={previewTarget.number}
          ghsaId={previewTarget.ghsaId}
        />
      )}
    </Popover>
  )
}
