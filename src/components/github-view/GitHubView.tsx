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
  AlertCircle,
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  Github,
  Loader2,
  X,
} from '@/components/icons/reicon'
import { ProjectAvatar } from '@/components/projects/ProjectAvatar'
import { RunOnSelect } from '@/components/projects/RunOnSelect'
import { ForgeCliAuthError } from '@/components/shared/ForgeCliAuthError'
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
import { TABS } from '@/components/worktree/new-worktree-tabs'
import { useGhLogin } from '@/hooks/useGhLogin'
import { useIsMobile } from '@/hooks/use-mobile'
import { isDesktopWindow } from '@/lib/environment'
import { getModifierSymbol, isClientLinux, isClientMacOS } from '@/lib/platform'
import { SettingsTargetProvider } from '@/lib/settings-target'
import { cn } from '@/lib/utils'
import { isGhAuthError, isUnsupportedGitHubRepoError } from '@/services/github'
import { useProjectRepoKeys } from '@/services/project-server-targets'
import { useProjects } from '@/services/projects'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore, type InvestigationOverride } from '@/store/ui-store'
import { isFolder, isServerProject, type Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { GitHubViewRow } from './GitHubViewRow'
import { InvestigateWithPicker } from './InvestigateWithPicker'
import { ProjectsPicker } from './ProjectsPicker'
import type {
  GitHubViewEntry,
  GitHubViewGroup,
  GitHubViewTab,
} from './github-view-items'
import { useGitHubViewData } from './useGitHubViewData'
import { useStartGitHubItems } from './useStartGitHubItems'

const VIEW_TABS = (
  ['issues', 'prs', 'discussions', 'security'] satisfies GitHubViewTab[]
).flatMap((id, index) =>
  TABS.filter(tab => tab.id === id).map(tab => ({
    ...tab,
    id,
    key: String(index + 1),
  }))
)

const SEARCH_PLACEHOLDER: Record<GitHubViewTab, string> = {
  issues: 'Search all projects by #number, title, label…',
  prs: 'Search all projects by #number, title, label…',
  discussions: 'Search all projects by #number, title, category…',
  security: 'Search all projects by #number, package, CVE, or GHSA ID…',
}

const NO_PROJECTS: Project[] = []
const getEntryKey = (entry: GitHubViewEntry) => entry.key

/** Issues, PRs, discussions, and security items of the added projects. */
export function GitHubView() {
  const open = useUIStore(state => state.githubViewOpen)
  const isMobile = useIsMobile()
  const { triggerLogin, isGhInstalled } = useGhLogin()
  const { data: allProjects = NO_PROJECTS } = useProjects()
  const addedIds = useProjectsStore(state => state.githubViewProjectIds)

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
  const accessedAt = useProjectsStore(state => state.projectAccessTimestamps)
  const repos = useMemo(
    () => groupProjectCopies(available, repoKeys, accessedAt),
    [accessedAt, available, repoKeys]
  )
  const projects = useMemo(() => {
    const added = addedIds.flatMap(id =>
      available.filter(project => project.id === id)
    )
    const keyOf = (project: Project) => repoKeys.get(project.id) ?? project.id
    return added.filter(
      (project, index) =>
        added.findIndex(other => keyOf(other) === keyOf(project)) === index
    )
  }, [addedIds, available, repoKeys])
  const projectIds = useMemo(
    () => projects.map(project => project.id),
    [projects]
  )

  const { groups, counts, isSearching, isRefreshing, refresh } =
    useGitHubViewData({
      enabled: open,
      projects,
      repos,
      tab,
      query,
      includeClosed,
    })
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
  const multi = useMultiSelect(entries, getEntryKey, activeIndex)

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
    // Discussions have no checkboxes.
    if (tab !== 'discussions') multi.onKeyDown(e)
    if (e.defaultPrevented) return
    const key = e.key.toLowerCase()
    const mod = e.metaKey || e.ctrlKey
    const entry = entries[activeIndex]

    const shortcutTab = mod && VIEW_TABS.find(item => item.key === key)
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
    } else if (mod && key === 'o' && entry.item.kind !== 'discussion') {
      e.preventDefault()
      setPreview(entry)
    } else if (mod && key === 'm' && entry.item.kind !== 'discussion') {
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

  const authError = groups.some(group => isGhAuthError(group.error))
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
                <Github className="size-3.5" />
                GitHub
              </DialogTitle>
              <div
                className="flex min-w-0 flex-1 items-center gap-3"
                style={{ WebkitAppRegion: 'no-drag' } as CSSProperties}
              >
                <SessionTabBar
                  activeTab={tab}
                  onTabChange={next => changeTab(next as GitHubViewTab)}
                  tabs={VIEW_TABS}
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
                  <OpenAllToggle
                    includeClosed={includeClosed}
                    setIncludeClosed={setIncludeClosed}
                    ariaLabel="Item state"
                    allTitle="Include closed items"
                  />
                  {tab !== 'discussions' && entries.length > 0 && (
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
                  {authError && (
                    <ForgeCliAuthError
                      provider="github"
                      onLogin={triggerLogin}
                      isCliInstalled={isGhInstalled}
                    />
                  )}
                  <div className="px-2 py-1">
                    {groups.map(group => {
                      const { id } = group.project
                      const collapsed = collapsedIds.has(id)
                      const startIndex = startIndexes.get(id) ?? 0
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
                                  onHover={setSelectedIndex}
                                  onCheck={multi.toggle}
                                  onStart={start}
                                  onPreview={setPreview}
                                  onLabelClick={addLabelFilter}
                                />
                              ))}
                              <GroupNote
                                group={group}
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
            {preview && preview.item.kind !== 'discussion' && (
              <GitHubItemPanel
                open
                onOpenChange={next => {
                  if (!next) setPreview(null)
                }}
                projectPath={preview.project.path}
                projectId={preview.project.id}
                type={preview.item.kind}
                {...(preview.item.kind === 'advisory'
                  ? { number: 0, ghsaId: preview.item.data.ghsaId }
                  : { number: preview.item.data.number })}
                repo={
                  preview.item.kind === 'issue' || preview.item.kind === 'pr'
                    ? preview.item.data.repo
                    : undefined
                }
              />
            )}
          </BackgroundByDefaultContext.Provider>
        </SettingsTargetProvider>
      </DialogContent>
    </Dialog>
  )
}

function EmptyView({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
      <Github className="size-8 text-muted-foreground" />
      <div>
        <div className="text-sm font-medium">No projects in this view</div>
        <div className="mt-1 max-w-sm text-sm text-muted-foreground">
          Add projects to see their issues, pull requests, discussions, and
          security alerts in one list.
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
}: {
  group: GitHubViewGroup
  collapsed: boolean
  onToggle: () => void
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
          onChange={nextId =>
            useProjectsStore
              .getState()
              .replaceGitHubViewProject(group.project.id, nextId)
          }
          variant="strip"
        />
      </div>
    </div>
  )
}

/** Why a project has no rows, or that its list is not complete. */
function GroupNote({
  group,
  hasQuery,
}: {
  group: GitHubViewGroup
  hasQuery: boolean
}) {
  const { error, entries, isLoading, hasMore } = group
  let text: string | null = null
  if (error)
    text = isUnsupportedGitHubRepoError(error)
      ? 'This project has no GitHub repository'
      : isGhAuthError(error)
        ? 'Sign in to GitHub to load this project'
        : String(error.message || error)
  else if (isLoading) return null
  else if (entries.length === 0)
    text = hasQuery ? 'No items match your search' : 'No open items'
  else if (hasMore && !hasQuery)
    text = 'Only the newest items are shown. Search to find older ones.'
  if (!text) return null
  return (
    <div className="flex min-h-8 items-center gap-2 px-2 py-1 text-xs text-muted-foreground">
      {error && <AlertCircle className="size-3.5 shrink-0 text-destructive" />}
      {text}
    </div>
  )
}
