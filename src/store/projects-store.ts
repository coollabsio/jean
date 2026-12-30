import { create } from 'zustand'
import { devtools } from 'zustand/middleware'
import { closeLeftSidebarOnMobile } from '@/store/ui-store'
import type { LabelData } from '@/types/chat'
import type {
  Project,
  WorktreeGroupMode,
  WorktreeSortMode,
} from '@/types/projects'
import type { CanvasServerFilter } from '@/lib/canvas-server-members'

/** Add or remove ids. Returns null when the set would not change. */
function withMembership(
  current: Set<string>,
  ids: readonly string[],
  expanded: boolean
): Set<string> | null {
  const next = new Set(current)
  let changed = false
  for (const id of ids) {
    if (expanded) {
      if (next.has(id)) continue
      next.add(id)
      changed = true
    } else if (next.delete(id)) {
      changed = true
    }
  }
  return changed ? next : null
}

export interface ProjectCanvasSettings {
  worktreeSortMode?: WorktreeSortMode
  /** Client-only: how the canvas groups rows. Absent = 'state'. */
  worktreeGroupMode?: WorktreeGroupMode
  /** Client-only: server ids in the order of their canvas groups. */
  serverGroupOrder?: string[]
  pinnedLabels?: LabelData[]
  labels?: LabelData[]
}

export type SidebarDensity = 'detailed' | 'compact'

/** Sidebar "Show" options. All but `showStatusText` hide a whole section. */
export interface RecentViewOptions {
  showPinned: boolean
  showNeedsYou: boolean
  showRecent: boolean
  showWorking: boolean
  showMachines: boolean
  showProjects: boolean
  showSnoozed: boolean
  showStatusText: boolean
}

export const DEFAULT_RECENT_VIEW_OPTIONS: RecentViewOptions = {
  showPinned: true,
  showNeedsYou: true,
  showRecent: true,
  showWorking: true,
  showMachines: true,
  showProjects: true,
  showSnoozed: true,
  showStatusText: true,
}

interface ProjectsUIState {
  // Selection state
  selectedProjectId: string | null
  selectedWorktreeId: string | null

  // Expansion state for tree view (projects)
  expandedProjectIds: Set<string>

  // Expansion state for worktrees (sidebar session list)
  expandedWorktreeIds: Set<string>

  // Dashboard worktree collapse overrides (list view): true=collapsed, false=expanded
  dashboardWorktreeCollapseOverrides: Record<string, boolean>

  // Expansion state for folders
  expandedFolderIds: Set<string>

  // Last-accessed timestamps per project (for recency sorting in command palette)
  projectAccessTimestamps: Record<string, number>

  // Project canvas settings per project
  projectCanvasSettings: Record<string, ProjectCanvasSettings>
  projectCanvasActiveFilters: Record<string, string>
  // Project canvas server filter per repo key (same repo on several servers).
  // Missing = 'all'. Keyed by repo, not project: every copy shares it.
  canvasServerFilters: Record<string, CanvasServerFilter>
  sidebarServerFilter: string | null
  sidebarDensity: SidebarDensity
  // Left sidebar section headers (Folders, Projects, Servers, Snoozed): true=collapsed
  sidebarSectionCollapsed: Record<string, boolean>
  // Projects the user added to the Issues & PRs view, in the order they were added
  githubViewProjectIds: string[]
  // Inbox rows reachable by Cmd/Ctrl+1-9 and Cmd/Ctrl+Shift+Arrow
  inboxHasRows: boolean
  recentViewOptions: RecentViewOptions
  pinnedRecentSessionIds: string[]
  /** Inbox sessions snoozed by hand: session ID → snooze time (Unix seconds). */
  snoozedRecentSessions: Record<string, number>

  // Add project dialog state
  addProjectDialogOpen: boolean
  addProjectParentFolderId: string | null

  // Add/edit server dialog state (null = closed, no project = add)
  serverDialog: { project?: Project } | null

  // Project settings dialog state
  projectSettingsDialogOpen: boolean
  projectSettingsProjectId: string | null
  projectSettingsInitialPane: string | null

  // Git init modal state
  gitInitModalOpen: boolean
  gitInitModalPath: string | null
  /** Server that owns gitInitModalPath (undefined = this Jean) */
  gitInitModalServerId: string | undefined

  // Jean.json config wizard state
  jeanConfigWizardOpen: boolean
  jeanConfigWizardProjectId: string | null

  // Folder editing state (for auto-rename on create)
  editingFolderId: string | null

  // Actions
  selectProject: (id: string | null) => void
  selectWorktree: (id: string | null) => void
  toggleProjectExpanded: (id: string) => void
  setProjectExpanded: (id: string, expanded: boolean) => void
  expandProject: (id: string) => void
  collapseProject: (id: string) => void

  // Worktree expansion actions
  toggleWorktreeExpanded: (id: string) => void

  // Dashboard collapse actions
  toggleDashboardWorktreeCollapsed: (
    id: string,
    defaultCollapsed: boolean
  ) => void
  setDashboardWorktreeCollapseOverrides: (
    overrides: Record<string, boolean>
  ) => void

  // Folder expansion actions
  toggleFolderExpanded: (id: string) => void
  expandFolder: (id: string) => void
  collapseFolder: (id: string) => void

  // Bulk expansion actions
  expandAllFolders: (ids: string[]) => void
  collapseAllFolders: () => void
  expandAllProjects: (ids: string[]) => void
  collapseAllProjects: () => void
  setFoldersExpanded: (ids: readonly string[], expanded: boolean) => void
  setProjectsExpanded: (ids: readonly string[], expanded: boolean) => void
  setWorktreesExpanded: (ids: readonly string[], expanded: boolean) => void
  setSidebarSectionCollapsed: (id: string, collapsed: boolean) => void
  /** Removes every copy of a repository, or adds the first one. */
  toggleGitHubViewProject: (copyIds: string[]) => void
  /** Moves a repository of the view to its copy on another Jean server. */
  replaceGitHubViewProject: (projectId: string, nextId: string) => void

  setAddProjectDialogOpen: (
    open: boolean,
    parentFolderId?: string | null
  ) => void
  setServerDialog: (serverDialog: { project?: Project } | null) => void
  setSidebarDensity: (density: SidebarDensity) => void
  setInboxHasRows: (hasRows: boolean) => void
  setRecentViewOption: <K extends keyof RecentViewOptions>(
    key: K,
    value: RecentViewOptions[K]
  ) => void
  openProjectSettings: (projectId: string, pane?: string) => void
  closeProjectSettings: () => void
  openGitInitModal: (path: string, serverId?: string) => void
  closeGitInitModal: () => void
  openJeanConfigWizard: (projectId: string) => void
  closeJeanConfigWizard: () => void
  setEditingFolderId: (id: string | null) => void
  setProjectAccessTimestamps: (timestamps: Record<string, number>) => void
  setProjectCanvasSettings: (
    settings: Record<string, ProjectCanvasSettings>
  ) => void
  setProjectCanvasWorktreeSortMode: (
    projectId: string,
    sortMode: WorktreeSortMode
  ) => void
  setProjectCanvasWorktreeGroupMode: (
    projectId: string,
    groupMode: WorktreeGroupMode
  ) => void
  setProjectCanvasServerGroupOrder: (
    projectId: string,
    serverIds: string[]
  ) => void
  setProjectCanvasPinnedLabels: (
    projectId: string,
    pinnedLabels: LabelData[]
  ) => void
  setProjectCanvasLabels: (projectId: string, labels: LabelData[]) => void
  setProjectCanvasActiveFilter: (projectId: string, filter: string) => void
  setCanvasServerFilter: (repoKey: string, filter: CanvasServerFilter) => void
  setSidebarServerFilter: (serverId: string | null) => void
  setPinnedRecentSessionIds: (sessionIds: string[]) => void
  /** Snooze an Inbox session until its next activity, or clear the snooze. */
  setRecentSessionSnoozed: (sessionId: string, snoozed: boolean) => void
}

export const useProjectsStore = create<ProjectsUIState>()(
  devtools(
    set => ({
      // Initial state
      selectedProjectId: null,
      selectedWorktreeId: null,
      expandedProjectIds: new Set<string>(),
      expandedWorktreeIds: new Set<string>(),
      dashboardWorktreeCollapseOverrides: {},
      expandedFolderIds: new Set<string>(),
      projectAccessTimestamps: {},
      projectCanvasSettings: {},
      projectCanvasActiveFilters: {},
      canvasServerFilters: {},
      sidebarServerFilter: null,
      sidebarDensity: 'compact',
      sidebarSectionCollapsed: {},
      githubViewProjectIds: [],
      inboxHasRows: false,
      recentViewOptions: DEFAULT_RECENT_VIEW_OPTIONS,
      pinnedRecentSessionIds: [],
      snoozedRecentSessions: {},
      addProjectDialogOpen: false,
      addProjectParentFolderId: null,
      serverDialog: null,
      projectSettingsDialogOpen: false,
      projectSettingsProjectId: null,
      projectSettingsInitialPane: null,
      gitInitModalOpen: false,
      gitInitModalPath: null,
      gitInitModalServerId: undefined,
      jeanConfigWizardOpen: false,
      jeanConfigWizardProjectId: null,
      editingFolderId: null,

      // Selection actions
      selectProject: id =>
        set(
          state => ({
            selectedProjectId: id,
            selectedWorktreeId: null,
            projectAccessTimestamps: id
              ? { ...state.projectAccessTimestamps, [id]: Date.now() }
              : state.projectAccessTimestamps,
          }),
          undefined,
          'selectProject'
        ),

      selectWorktree: id =>
        set(
          state =>
            state.selectedWorktreeId === id
              ? state
              : { selectedWorktreeId: id },
          undefined,
          'selectWorktree'
        ),

      // Expansion actions
      toggleProjectExpanded: id =>
        set(
          state => {
            const newSet = new Set(state.expandedProjectIds)
            if (newSet.has(id)) {
              newSet.delete(id)
            } else {
              newSet.add(id)
            }
            return { expandedProjectIds: newSet }
          },
          undefined,
          'toggleProjectExpanded'
        ),

      setProjectExpanded: (id, expanded) =>
        set(
          state => {
            if (state.expandedProjectIds.has(id) === expanded) return state
            const newSet = new Set(state.expandedProjectIds)
            if (expanded) {
              newSet.add(id)
            } else {
              newSet.delete(id)
            }
            return { expandedProjectIds: newSet }
          },
          undefined,
          'setProjectExpanded'
        ),

      expandProject: id =>
        set(
          state => {
            if (state.expandedProjectIds.has(id)) return state
            const newSet = new Set(state.expandedProjectIds)
            newSet.add(id)
            return { expandedProjectIds: newSet }
          },
          undefined,
          'expandProject'
        ),

      collapseProject: id =>
        set(
          state => {
            if (!state.expandedProjectIds.has(id)) return state
            const newSet = new Set(state.expandedProjectIds)
            newSet.delete(id)
            return { expandedProjectIds: newSet }
          },
          undefined,
          'collapseProject'
        ),

      // Worktree expansion actions
      toggleWorktreeExpanded: id =>
        set(
          state => {
            const newSet = new Set(state.expandedWorktreeIds)
            if (newSet.has(id)) {
              newSet.delete(id)
            } else {
              newSet.add(id)
            }
            return { expandedWorktreeIds: newSet }
          },
          undefined,
          'toggleWorktreeExpanded'
        ),

      // Dashboard collapse actions
      toggleDashboardWorktreeCollapsed: (id, defaultCollapsed) =>
        set(
          state => {
            const current = state.dashboardWorktreeCollapseOverrides[id]
            const isCurrentlyCollapsed = current ?? defaultCollapsed
            return {
              dashboardWorktreeCollapseOverrides: {
                ...state.dashboardWorktreeCollapseOverrides,
                [id]: !isCurrentlyCollapsed,
              },
            }
          },
          undefined,
          'toggleDashboardWorktreeCollapsed'
        ),

      setDashboardWorktreeCollapseOverrides: overrides =>
        set(
          state =>
            state.dashboardWorktreeCollapseOverrides === overrides
              ? state
              : { dashboardWorktreeCollapseOverrides: overrides },
          undefined,
          'setDashboardWorktreeCollapseOverrides'
        ),

      setProjectCanvasSettings: settings =>
        set(
          state => {
            const mergedSettings: Record<string, ProjectCanvasSettings> =
              Object.fromEntries(
                Object.entries(settings).map(([projectId, projectSettings]) => [
                  projectId,
                  {
                    ...projectSettings,
                    worktreeSortMode:
                      state.projectCanvasSettings[projectId]
                        ?.worktreeSortMode ?? projectSettings.worktreeSortMode,
                    worktreeGroupMode:
                      state.projectCanvasSettings[projectId]?.worktreeGroupMode,
                    serverGroupOrder:
                      state.projectCanvasSettings[projectId]?.serverGroupOrder,
                  },
                ])
              )
            for (const [projectId, projectSettings] of Object.entries(
              state.projectCanvasSettings
            )) {
              if (!(projectId in mergedSettings)) {
                mergedSettings[projectId] = projectSettings
              }
            }
            return { projectCanvasSettings: mergedSettings }
          },
          undefined,
          'setProjectCanvasSettings'
        ),

      setProjectCanvasWorktreeSortMode: (projectId, sortMode) =>
        set(
          state => {
            const currentSortMode =
              state.projectCanvasSettings[projectId]?.worktreeSortMode
            if (currentSortMode === sortMode) return state

            return {
              projectCanvasSettings: {
                ...state.projectCanvasSettings,
                [projectId]: {
                  ...state.projectCanvasSettings[projectId],
                  worktreeSortMode: sortMode,
                },
              },
            }
          },
          undefined,
          'setProjectCanvasWorktreeSortMode'
        ),

      setProjectCanvasWorktreeGroupMode: (projectId, groupMode) =>
        set(
          state => {
            const current =
              state.projectCanvasSettings[projectId]?.worktreeGroupMode ??
              'state'
            if (current === groupMode) return state
            return {
              projectCanvasSettings: {
                ...state.projectCanvasSettings,
                [projectId]: {
                  ...state.projectCanvasSettings[projectId],
                  worktreeGroupMode: groupMode,
                },
              },
            }
          },
          undefined,
          'setProjectCanvasWorktreeGroupMode'
        ),

      setProjectCanvasServerGroupOrder: (projectId, serverIds) =>
        set(
          state => {
            const current =
              state.projectCanvasSettings[projectId]?.serverGroupOrder ?? []
            if (
              current.length === serverIds.length &&
              current.every((id, index) => id === serverIds[index])
            ) {
              return state
            }
            return {
              projectCanvasSettings: {
                ...state.projectCanvasSettings,
                [projectId]: {
                  ...state.projectCanvasSettings[projectId],
                  serverGroupOrder: serverIds,
                },
              },
            }
          },
          undefined,
          'setProjectCanvasServerGroupOrder'
        ),

      setProjectCanvasPinnedLabels: (projectId, pinnedLabels) =>
        set(
          state => {
            const currentPinnedLabels =
              state.projectCanvasSettings[projectId]?.pinnedLabels ?? []
            if (
              JSON.stringify(currentPinnedLabels) ===
              JSON.stringify(pinnedLabels)
            ) {
              return state
            }

            return {
              projectCanvasSettings: {
                ...state.projectCanvasSettings,
                [projectId]: {
                  ...state.projectCanvasSettings[projectId],
                  pinnedLabels,
                },
              },
            }
          },
          undefined,
          'setProjectCanvasPinnedLabels'
        ),

      setProjectCanvasLabels: (projectId, labels) =>
        set(
          state => {
            const currentLabels =
              state.projectCanvasSettings[projectId]?.labels ?? []
            if (JSON.stringify(currentLabels) === JSON.stringify(labels)) {
              return state
            }

            return {
              projectCanvasSettings: {
                ...state.projectCanvasSettings,
                [projectId]: {
                  ...state.projectCanvasSettings[projectId],
                  labels,
                },
              },
            }
          },
          undefined,
          'setProjectCanvasLabels'
        ),

      setProjectCanvasActiveFilter: (projectId, filter) =>
        set(
          state =>
            state.projectCanvasActiveFilters[projectId] === filter
              ? state
              : {
                  projectCanvasActiveFilters: {
                    ...state.projectCanvasActiveFilters,
                    [projectId]: filter,
                  },
                },
          undefined,
          'setProjectCanvasActiveFilter'
        ),

      setCanvasServerFilter: (repoKey, filter) =>
        set(
          state =>
            (state.canvasServerFilters[repoKey] ?? 'all') === filter
              ? state
              : {
                  canvasServerFilters: {
                    ...state.canvasServerFilters,
                    [repoKey]: filter,
                  },
                },
          undefined,
          'setCanvasServerFilter'
        ),

      setSidebarServerFilter: serverId =>
        set(
          state =>
            state.sidebarServerFilter === serverId
              ? state
              : { sidebarServerFilter: serverId },
          undefined,
          'setSidebarServerFilter'
        ),

      setSidebarDensity: density =>
        set(
          state =>
            state.sidebarDensity === density
              ? state
              : { sidebarDensity: density },
          undefined,
          'setSidebarDensity'
        ),

      setInboxHasRows: hasRows =>
        set(
          state =>
            state.inboxHasRows === hasRows ? state : { inboxHasRows: hasRows },
          undefined,
          'setInboxHasRows'
        ),

      setRecentViewOption: (key, value) =>
        set(
          state =>
            state.recentViewOptions[key] === value
              ? state
              : {
                  recentViewOptions: {
                    ...state.recentViewOptions,
                    [key]: value,
                  },
                },
          undefined,
          'setRecentViewOption'
        ),

      setPinnedRecentSessionIds: sessionIds =>
        set(
          state =>
            JSON.stringify(state.pinnedRecentSessionIds) ===
            JSON.stringify(sessionIds)
              ? state
              : { pinnedRecentSessionIds: sessionIds },
          undefined,
          'setPinnedRecentSessionIds'
        ),

      setRecentSessionSnoozed: (sessionId, snoozed) =>
        set(
          state => {
            if (!snoozed && !(sessionId in state.snoozedRecentSessions))
              return state
            const { [sessionId]: _removed, ...rest } =
              state.snoozedRecentSessions
            return {
              snoozedRecentSessions: snoozed
                ? { ...rest, [sessionId]: Math.floor(Date.now() / 1000) }
                : rest,
            }
          },
          undefined,
          'setRecentSessionSnoozed'
        ),

      // Folder expansion actions
      toggleFolderExpanded: id =>
        set(
          state => {
            const newSet = new Set(state.expandedFolderIds)
            if (newSet.has(id)) {
              newSet.delete(id)
            } else {
              newSet.add(id)
            }
            return { expandedFolderIds: newSet }
          },
          undefined,
          'toggleFolderExpanded'
        ),

      expandFolder: id =>
        set(
          state => {
            if (state.expandedFolderIds.has(id)) return state
            const newSet = new Set(state.expandedFolderIds)
            newSet.add(id)
            return { expandedFolderIds: newSet }
          },
          undefined,
          'expandFolder'
        ),

      collapseFolder: id =>
        set(
          state => {
            if (!state.expandedFolderIds.has(id)) return state
            const newSet = new Set(state.expandedFolderIds)
            newSet.delete(id)
            return { expandedFolderIds: newSet }
          },
          undefined,
          'collapseFolder'
        ),

      // Bulk expansion actions
      expandAllFolders: ids =>
        set(
          () => ({ expandedFolderIds: new Set(ids) }),
          undefined,
          'expandAllFolders'
        ),

      collapseAllFolders: () =>
        set(
          state =>
            state.expandedFolderIds.size === 0
              ? state
              : { expandedFolderIds: new Set<string>() },
          undefined,
          'collapseAllFolders'
        ),

      expandAllProjects: ids =>
        set(
          () => ({ expandedProjectIds: new Set(ids) }),
          undefined,
          'expandAllProjects'
        ),

      collapseAllProjects: () =>
        set(
          state =>
            state.expandedProjectIds.size === 0
              ? state
              : { expandedProjectIds: new Set<string>() },
          undefined,
          'collapseAllProjects'
        ),

      setFoldersExpanded: (ids, expanded) =>
        set(
          state => {
            const expandedFolderIds = withMembership(
              state.expandedFolderIds,
              ids,
              expanded
            )
            return expandedFolderIds ? { expandedFolderIds } : state
          },
          undefined,
          'setFoldersExpanded'
        ),

      setProjectsExpanded: (ids, expanded) =>
        set(
          state => {
            const expandedProjectIds = withMembership(
              state.expandedProjectIds,
              ids,
              expanded
            )
            return expandedProjectIds ? { expandedProjectIds } : state
          },
          undefined,
          'setProjectsExpanded'
        ),

      setWorktreesExpanded: (ids, expanded) =>
        set(
          state => {
            const expandedWorktreeIds = withMembership(
              state.expandedWorktreeIds,
              ids,
              expanded
            )
            return expandedWorktreeIds ? { expandedWorktreeIds } : state
          },
          undefined,
          'setWorktreesExpanded'
        ),

      setSidebarSectionCollapsed: (id, collapsed) =>
        set(
          state =>
            state.sidebarSectionCollapsed[id] === collapsed
              ? state
              : {
                  sidebarSectionCollapsed: {
                    ...state.sidebarSectionCollapsed,
                    [id]: collapsed,
                  },
                },
          undefined,
          'setSidebarSectionCollapsed'
        ),

      toggleGitHubViewProject: copyIds =>
        set(
          state => {
            const others = state.githubViewProjectIds.filter(
              id => !copyIds.includes(id)
            )
            const wasAdded = others.length < state.githubViewProjectIds.length
            return {
              githubViewProjectIds: wasAdded
                ? others
                : [...others, ...copyIds.slice(0, 1)],
            }
          },
          undefined,
          'toggleGitHubViewProject'
        ),

      replaceGitHubViewProject: (projectId, nextId) =>
        set(
          state =>
            projectId === nextId
              ? state
              : {
                  githubViewProjectIds: state.githubViewProjectIds
                    .filter(id => id !== nextId)
                    .map(id => (id === projectId ? nextId : id)),
                },
          undefined,
          'replaceGitHubViewProject'
        ),

      // Dialog actions
      setAddProjectDialogOpen: (open, parentFolderId) => {
        if (open) closeLeftSidebarOnMobile()
        set(
          {
            addProjectDialogOpen: open,
            addProjectParentFolderId: open ? (parentFolderId ?? null) : null,
          },
          undefined,
          'setAddProjectDialogOpen'
        )
      },

      setServerDialog: serverDialog => {
        if (serverDialog) closeLeftSidebarOnMobile()
        set({ serverDialog }, undefined, 'setServerDialog')
      },

      openProjectSettings: (projectId, pane) => {
        closeLeftSidebarOnMobile()
        set(
          {
            projectSettingsDialogOpen: true,
            projectSettingsProjectId: projectId,
            projectSettingsInitialPane: pane ?? null,
          },
          undefined,
          'openProjectSettings'
        )
      },

      closeProjectSettings: () =>
        set(
          {
            projectSettingsDialogOpen: false,
            projectSettingsProjectId: null,
            projectSettingsInitialPane: null,
          },
          undefined,
          'closeProjectSettings'
        ),

      openGitInitModal: (path, serverId) =>
        set(
          {
            gitInitModalOpen: true,
            gitInitModalPath: path,
            gitInitModalServerId: serverId,
          },
          undefined,
          'openGitInitModal'
        ),

      closeGitInitModal: () =>
        set(
          {
            gitInitModalOpen: false,
            gitInitModalPath: null,
            gitInitModalServerId: undefined,
          },
          undefined,
          'closeGitInitModal'
        ),

      openJeanConfigWizard: projectId =>
        set(
          { jeanConfigWizardOpen: true, jeanConfigWizardProjectId: projectId },
          undefined,
          'openJeanConfigWizard'
        ),

      closeJeanConfigWizard: () =>
        set(
          { jeanConfigWizardOpen: false, jeanConfigWizardProjectId: null },
          undefined,
          'closeJeanConfigWizard'
        ),

      setEditingFolderId: id =>
        set(
          state =>
            state.editingFolderId === id ? state : { editingFolderId: id },
          undefined,
          'setEditingFolderId'
        ),

      setProjectAccessTimestamps: timestamps =>
        set(
          state =>
            state.projectAccessTimestamps === timestamps
              ? state
              : { projectAccessTimestamps: timestamps },
          undefined,
          'setProjectAccessTimestamps'
        ),
    }),
    {
      name: 'projects-store',
    }
  )
)
