import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
} from 'react'
import { groupProjectCopies } from '@/components/command-palette/project-copies'
import { GitHubItemPanel } from '@/components/github/GitHubItemPanel'
import {
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  GitIcon,
  Loader2,
  X,
} from '@/components/icons/reicon'
import { ProjectAvatar } from '@/components/projects/ProjectAvatar'
import { RunOnSelect } from '@/components/projects/RunOnSelect'
import { LinuxWindowControls } from '@/components/titlebar/LinuxWindowControls'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import { Kbd } from '@/components/ui/kbd'
import { ScrollArea } from '@/components/ui/scroll-area'
import { BulkInvestigateBar } from '@/components/worktree/BulkInvestigateBar'
import { SelectAllControl } from '@/components/worktree/ItemSelectCheckbox'
import { SessionTabBar } from '@/components/worktree/NewWorktreeItems'
import { BackgroundByDefaultContext } from '@/components/worktree/background-click'
import { ListToolbar, OpenAllToggle } from '@/components/worktree/compact-list'
import { useMultiSelect } from '@/components/worktree/hooks/useMultiSelect'
import { OrbitTaskPreviewDialog } from '@/components/worktree/OrbitTaskPreviewDialog'
import { TABS } from '@/components/worktree/new-worktree-tabs'
import { useIsMobile } from '@/hooks/use-mobile'
import { isDesktopWindow } from '@/lib/environment'
import { getModifierSymbol, isClientLinux, isClientMacOS } from '@/lib/platform'
import { SettingsTargetProvider } from '@/lib/settings-target'
import { cn } from '@/lib/utils'
import { useProjectRepoKeys } from '@/services/project-server-targets'
import { useProjects } from '@/services/projects'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore, type InvestigationOverride } from '@/store/ui-store'
import { isFolder, isServerProject, type Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { GitHubViewRow } from './GitHubViewRow'
import { GroupNote, NoSourceNote } from './GroupNote'
import { InvestigateWithPicker } from './InvestigateWithPicker'
import { ProjectsPicker } from './ProjectsPicker'
import {
  githubViewProjects,
  useShareDeviceProjects,
} from './github-view-projects'
import {
  TAB_KINDS,
  canInvestigate,
  canPreview,
  isTracker,
  pullRequestsLabel,
  uniqueEntries,
  type GitHubViewEntry,
  type GitHubViewGroup,
  type GitHubViewTab,
} from './github-view-items'
import { useGitHubViewData } from './useGitHubViewData'
import { useStartGitHubItems } from './useStartGitHubItems'

const VIEW_TABS = (Object.keys(TAB_KINDS) as GitHubViewTab[]).flatMap(id =>
  TABS.filter(tab => tab.id === id).map(tab => ({ ...tab, id }))
)

const SEARCH_PLACEHOLDER: Record<GitHubViewTab, string> = {
  issues: 'Search all projects by #number, title, label…',
  prs: 'Search all projects by #number, title, label…',
  discussions: 'Search all projects by #number, title, category…',
  security: 'Search all projects by #number, package, CVE, or GHSA ID…',
  linear: 'Search all projects by identifier, title…',
  sentry: 'Search all projects by ID, title, culprit…',
  plane: 'Search all projects by identifier, title…',
  orbit: 'Search all projects by identifier, title…',
}

const NO_PROJECTS: Project[] = []
const getEntryKey = (entry: GitHubViewEntry) => entry.key

/** Issues, PRs, security items, and tracker items of the added projects. */
export function GitHubView() {
  const open = useUIStore(state => state.githubViewOpen)
  const isMobile = useIsMobile()
  const { data: allProjects = NO_PROJECTS } = useProjects()
  const deviceIds = useProjectsStore(state => state.githubViewProjectIds)

  const [tab, setTab] = useState<GitHubViewTab>('issues')
  const [query, setQuery] = useState('')
  const [includeClosed, setIncludeClosed] = useState(false)
  const [selectedIndex, setSelectedIndex] = useState(0)
  const [collapsedIds, setCollapsedIds] = useState<ReadonlySet<string>>(
    new Set()
  )
  const [investigation, setInvestigation] = useState<InvestigationOverride>()
  const [preview, setPreview] = useState<GitHubViewEntry | null>(null)
  // Set while the projects menu is open: the first or last project must not
  // swap the page, because that removes the trigger and closes the menu.
  const [heldEmpty, setHeldEmpty] = useState<boolean | null>(null)
  const searchInputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)

  const available = useMemo(
    () =>
      allProjects.filter(
        project =>
          !isFolder(project) && !isServerProject(project) && project.path
      ),
    [allProjects]
  )
  // Copies of one repository on several Jean servers are one project here.
  const repoKeys = useProjectRepoKeys(available, open)
  // Read once per visit: a started session must not move its project to
  // another copy of the repository.
  const accessedAt = useMemo(
    () => useProjectsStore.getState().projectAccessTimestamps,
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [open]
  )
  const repos = useMemo(
    () => groupProjectCopies(available, repoKeys, accessedAt),
    [accessedAt, available, repoKeys]
  )
  useShareDeviceProjects(repos, open)
  const [runOnChanges, setRunOnChanges] = useState(0)
  const projects = useMemo(
    () => githubViewProjects(repos, deviceIds),
    // The server chosen in "Run on" is in localStorage, not in React state.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [deviceIds, open, repos, runOnChanges]
  )
  const projectIds = useMemo(
    () => projects.map(project => project.id),
    [projects]
  )

  const {
    groups,
    tabs: availableTabs,
    pullRequestProviders,
    counts,
    isSearching,
    isRefreshing,
    refresh,
  } = useGitHubViewData({
    enabled: open,
    projects,
    repos,
    tab,
    query,
    includeClosed,
  })
  // The settings or the projects changed: the open tab can be gone.
  const [firstTab] = availableTabs
  if (open && firstTab && !availableTabs.includes(tab)) {
    setTab(firstTab)
    setSelectedIndex(0)
  }
  const tabs = VIEW_TABS.filter(item => availableTabs.includes(item.id)).map(
    (item, index) => ({
      ...item,
      key: String(index + 1),
      ...(item.id === 'prs' && {
        label: pullRequestsLabel(pullRequestProviders),
      }),
    })
  )
  const { start, investigateAll, startingKeys, isBulkStarting } =
    useStartGitHubItems(investigation)

  // Keyboard, "Select all", and the row indexes use only the visible rows.
  const { entries, startIndexes } = useMemo(() => {
    const visible: GitHubViewEntry[] = []
    const indexes = new Map<string, number>()
    for (const group of groups) {
      indexes.set(group.project.id, visible.length)
      if (!collapsedIds.has(group.project.id)) visible.push(...group.entries)
    }
    return { entries: visible, startIndexes: indexes }
  }, [collapsedIds, groups])
  const activeIndex = Math.min(selectedIndex, Math.max(entries.length - 1, 0))
  const selectAllEntries = useMemo(() => uniqueEntries(entries), [entries])
  const multi = useMultiSelect(
    entries,
    getEntryKey,
    activeIndex,
    selectAllEntries
  )

  const hasCheckboxes = TAB_KINDS[tab].every(canInvestigate)

  const resetList = () => {
    setSelectedIndex(0)
    multi.clear()
  }
  const changeTab = (next: GitHubViewTab) => {
    if (next === tab) return
    setTab(next)
    setQuery('')
    resetList()
  }

  const addLabelFilter = useCallback((label: string) => {
    const token = `label:"${label}"`
    setQuery(current =>
      current.includes(token) ? current : `${current} ${token}`.trim()
    )
  }, [])

  const moveSelection = (index: number) => {
    setSelectedIndex(index)
    listRef.current
      ?.querySelector(`[data-item-index="${index}"]`)
      ?.scrollIntoView({ block: 'nearest' })
  }

  const handleKeyDown = (e: KeyboardEvent) => {
    if (preview) return
    if (hasCheckboxes) multi.onKeyDown(e)
    if (e.defaultPrevented) return
    const key = e.key.toLowerCase()
    const mod = e.metaKey || e.ctrlKey
    const entry = entries[activeIndex]

    const shortcutTab = mod && tabs.find(item => item.key === key)
    if (shortcutTab) {
      e.preventDefault()
      changeTab(shortcutTab.id)
    } else if (key === 'arrowdown' || key === 'arrowup') {
      e.preventDefault()
      const next = activeIndex + (key === 'arrowdown' ? 1 : -1)
      if (entries[next]) moveSelection(next)
    } else if (!entry) {
      return
    } else if (key === 'enter') {
      // A focused button handles Enter itself.
      if ((e.target as HTMLElement).closest('button')) return
      e.preventDefault()
      void start(entry, 'start', !mod)
    } else if (mod && key === 'o' && canPreview(entry.item.kind)) {
      e.preventDefault()
      setPreview(entry)
    } else if (mod && key === 'm' && canInvestigate(entry.item.kind)) {
      e.preventDefault()
      void start(entry, 'investigate', true)
    }
  }

  // Start each visit with an empty search and no selection.
  const { clear: clearChecked } = multi
  useEffect(() => {
    if (open) return
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setQuery('')
    setSelectedIndex(0)
    setPreview(null)
    setHeldEmpty(null)
    clearChecked()
  }, [open, clearChecked])

  const serverId = projects[0]?.serverId
  const native = isDesktopWindow()
  const checkedProjects = new Set(
    multi.selectedItems.map(entry => entry.project.id)
  ).size

  const isEmpty = heldEmpty ?? projects.length === 0
  const handlePickerOpenChange = (next: boolean) =>
    setHeldEmpty(next ? isEmpty : null)
  const projectsButton = (
    <ProjectsPicker
      repos={repos}
      addedIds={projectIds}
      align="end"
      onOpenChange={handlePickerOpenChange}
    >
      <button
        type="button"
        className="flex h-6 shrink-0 items-center gap-1.5 rounded-md border border-border/70 px-2 text-xs transition-colors hover:bg-accent focus:outline-none focus-visible:ring-2 focus-visible:ring-ring data-[state=open]:bg-accent"
      >
        <span className="font-medium">Projects</span>
        <span className="tabular-nums text-muted-foreground">
          {projects.length}
        </span>
        <ChevronsUpDown className="size-3 opacity-50" />
      </button>
    </ProjectsPicker>
  )

  return (
    <Dialog
      open={open}
      onOpenChange={next => useUIStore.getState().setGitHubViewOpen(next)}
    >
      <DialogContent
        showCloseButton={false}
        aria-describedby={undefined}
        // App.css moves the toasts above the bulk bar.
        data-github-view-bulk={multi.showBulkBar || undefined}
        className={cn(
          '!m-0 !h-dvh !max-h-none !w-screen !max-w-none !gap-0 !overflow-hidden !rounded-none !border-0 !p-0',
          MOBILE_FULLSCREEN_SAFE_AREA_CLASS
        )}
        onKeyDown={handleKeyDown}
        onOpenAutoFocus={e => {
          // On a phone, focus would open the keyboard over the list.
          if (isMobile || !searchInputRef.current) return
          e.preventDefault()
          searchInputRef.current.focus()
        }}
        // The view fills the window: "outside" is only a toast or a layer
        // above it, and those must not close it.
        onInteractOutside={e => e.preventDefault()}
        onEscapeKeyDown={e => {
          if (preview) e.preventDefault()
        }}
      >
        <SettingsTargetProvider serverId={serverId ?? LOCAL_SERVER_ID}>
          <BackgroundByDefaultContext.Provider value={true}>
            <div
              // The view covers the title bar, so its header moves the window
              // and keeps the space of the window controls.
              {...(native ? { 'data-drag-region': true } : {})}
              className={cn(
                'flex h-10 shrink-0 items-center gap-3 border-b border-border px-3',
                native && isClientLinux && 'pr-0',
                native &&
                  isClientMacOS &&
                  'pl-[calc(var(--mac-titlebar-action-left-inset,68px)+20px)]'
              )}
            >
              <DialogTitle className="flex shrink-0 items-center gap-2 text-sm font-medium max-sm:sr-only">
                <GitIcon className="size-3.5" />
                Issues & PRs
              </DialogTitle>
              <div
                className="flex min-w-0 flex-1 items-center gap-3"
                style={{ WebkitAppRegion: 'no-drag' } as CSSProperties}
              >
                <SessionTabBar
                  activeTab={tab}
                  onTabChange={next => changeTab(next as GitHubViewTab)}
                  tabs={tabs}
                  counts={counts}
                />
                {!isMobile && !isEmpty && projectsButton}
                <DialogClose
                  aria-label="Close"
                  className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <X className="size-3.5" />
                </DialogClose>
              </div>
              {native && isClientLinux && <LinuxWindowControls />}
            </div>

            {isEmpty ? (
              <EmptyView>
                <ProjectsPicker
                  repos={repos}
                  addedIds={projectIds}
                  align="center"
                  onOpenChange={handlePickerOpenChange}
                >
                  <Button size="sm">
                    Add projects
                    <ChevronDown className="size-3.5" />
                  </Button>
                </ProjectsPicker>
              </EmptyView>
            ) : (
              <>
                <ListToolbar
                  searchInputRef={searchInputRef}
                  searchQuery={query}
                  setSearchQuery={next => {
                    setQuery(next)
                    setSelectedIndex(0)
                  }}
                  placeholder={SEARCH_PLACEHOLDER[tab]}
                  onRefresh={refresh}
                  isRefreshing={isRefreshing || isSearching}
                  refreshLabel="Refresh"
                >
                  {isMobile && projectsButton}
                  {/* The trackers list only open items. */}
                  {!isTracker(tab) && (
                    <OpenAllToggle
                      includeClosed={includeClosed}
                      setIncludeClosed={setIncludeClosed}
                      ariaLabel="Item state"
                      allTitle="Include closed items"
                    />
                  )}
                  {hasCheckboxes && entries.length > 0 && (
                    <SelectAllControl
                      id="select-all-github-view"
                      allChecked={multi.allVisibleChecked}
                      someChecked={multi.someVisibleChecked}
                      onToggleAll={multi.toggleAllVisible}
                      ariaLabel="Select all visible items"
                      showSeparator={false}
                    />
                  )}
                  {(tab === 'issues' || tab === 'prs') && (
                    <InvestigateWithPicker
                      kind={tab === 'prs' ? 'pr' : 'issue'}
                      serverId={serverId}
                      value={investigation}
                      onChange={setInvestigation}
                    />
                  )}
                </ListToolbar>

                <ScrollArea className="min-h-0 flex-1" viewportRef={listRef}>
                  <div className="px-2 py-1">
                    {groups.length === 0 && <NoSourceNote />}
                    {groups.map(group => {
                      const { id } = group.project
                      const collapsed = collapsedIds.has(id)
                      const startIndex = startIndexes.get(id) ?? 0
                      const idColumnChars =
                        tab === 'sentry'
                          ? sentryIdChars(group.entries)
                          : undefined
                      return (
                        <section key={id} aria-label={group.project.name}>
                          <GroupHeader
                            group={group}
                            collapsed={collapsed}
                            onToggle={() =>
                              setCollapsedIds(current => {
                                const next = new Set(current)
                                if (!next.delete(id)) next.add(id)
                                return next
                              })
                            }
                            onRunOnChange={() =>
                              setRunOnChanges(count => count + 1)
                            }
                          />
                          {!collapsed && (
                            <>
                              {group.entries.map((entry, offset) => (
                                <GitHubViewRow
                                  key={entry.key}
                                  entry={entry}
                                  index={startIndex + offset}
                                  isSelected={
                                    startIndex + offset === activeIndex
                                  }
                                  isChecked={multi.isChecked(entry.key)}
                                  isStarting={startingKeys.has(entry.key)}
                                  showSource={group.showSource}
                                  idColumnChars={idColumnChars}
                                  onHover={setSelectedIndex}
                                  onCheck={multi.toggle}
                                  onStart={start}
                                  onPreview={setPreview}
                                  onLabelClick={addLabelFilter}
                                />
                              ))}
                              <GroupNote
                                group={group}
                                tab={tab}
                                hasQuery={query.trim() !== ''}
                              />
                            </>
                          )}
                        </section>
                      )
                    })}
                  </div>
                </ScrollArea>

                {multi.showBulkBar && (
                  <BulkInvestigateBar
                    count={multi.checkedCount}
                    isLoading={isBulkStarting}
                    actionLabel={`Investigate ${multi.checkedCount} ${
                      multi.checkedCount === 1 ? 'item' : 'items'
                    } in ${checkedProjects} ${
                      checkedProjects === 1 ? 'project' : 'projects'
                    }`}
                    onClear={multi.clear}
                    onInvestigate={() =>
                      void investigateAll(multi.selectedItems).then(multi.clear)
                    }
                  />
                )}
                {!isMobile && (
                  <div className="flex h-7 shrink-0 items-center border-t border-border px-3 text-2xs text-muted-foreground">
                    Sessions start in the background. Hold{' '}
                    <Kbd data-web-visible className="mx-1 py-0">
                      {getModifierSymbol()}
                    </Kbd>{' '}
                    to open the session.
                  </div>
                )}
              </>
            )}
            {preview && (
              <ItemPreview entry={preview} onClose={() => setPreview(null)} />
            )}
          </BackgroundByDefaultContext.Provider>
        </SettingsTargetProvider>
      </DialogContent>
    </Dialog>
  )
}

/** Longest Sentry ID, so that the titles of a project start at one column. */
function sentryIdChars(entries: GitHubViewEntry[]) {
  return entries.reduce(
    (longest, { item }) =>
      item.kind === 'sentry'
        ? Math.max(longest, item.data.shortId.length)
        : longest,
    1
  )
}

function ItemPreview({
  entry: { item, project },
  onClose,
}: {
  entry: GitHubViewEntry
  onClose: () => void
}) {
  const onOpenChange = (next: boolean) => {
    if (!next) onClose()
  }
  switch (item.kind) {
    case 'issue':
    case 'pr':
    case 'security':
    case 'advisory':
      return (
        <GitHubItemPanel
          open
          onOpenChange={onOpenChange}
          projectPath={project.path}
          projectId={project.id}
          type={item.kind}
          {...(item.kind === 'advisory'
            ? { number: 0, ghsaId: item.data.ghsaId }
            : { number: item.data.number })}
          repo={
            item.kind === 'issue' || item.kind === 'pr'
              ? item.data.repo
              : undefined
          }
        />
      )
    case 'orbit':
      return (
        <OrbitTaskPreviewDialog
          projectId={project.id}
          task={item.data}
          onOpenChange={onOpenChange}
        />
      )
    default:
      return null
  }
}

function EmptyView({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
      <GitIcon className="size-8 text-muted-foreground" />
      <div>
        <div className="text-sm font-medium">No projects in this view</div>
        <div className="mt-1 max-w-sm text-sm text-muted-foreground">
          Add projects to see their issues, pull requests, security alerts, and
          tracker items in one list.
        </div>
      </div>
      {children}
    </div>
  )
}

function GroupHeader({
  group,
  collapsed,
  onToggle,
  onRunOnChange,
}: {
  group: GitHubViewGroup
  collapsed: boolean
  onToggle: () => void
  /** "Run on" saved another server for the repository */
  onRunOnChange: () => void
}) {
  const Chevron = collapsed ? ChevronRight : ChevronDown
  return (
    <div className="mt-1 mb-0.5 flex h-7 items-center rounded-md bg-muted/50 text-xs transition-colors hover:bg-muted">
      <button
        type="button"
        aria-expanded={!collapsed}
        onClick={onToggle}
        className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-md px-2 text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <Chevron className="size-3 shrink-0 text-muted-foreground" />
        <ProjectAvatar project={group.project} />
        <span className="truncate font-medium">{group.project.name}</span>
        {group.isLoading ? (
          <Loader2 className="size-3 animate-spin text-muted-foreground" />
        ) : (
          <span className="tabular-nums text-muted-foreground">
            {group.entries.length}
            {group.hasMore && '+'}
          </span>
        )}
      </button>
      {/* The view must not use keys typed in this menu or its clone dialog. */}
      <div onKeyDown={event => event.stopPropagation()}>
        <RunOnSelect
          sourceProjectId={group.project.id}
          value={group.project.id}
          onChange={onRunOnChange}
          variant="strip"
        />
      </div>
    </div>
  )
}
