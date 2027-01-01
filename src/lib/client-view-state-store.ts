import { useBrowserStore } from '@/store/browser-store'
import { useProjectsStore } from '@/store/projects-store'
import { useTerminalStore } from '@/store/terminal-store'
import { useUIStore } from '@/store/ui-store'
import { parseServerResourceKey, serverResourceKey } from './server-resource'
import {
  CLIENT_VIEW_STATE_VERSION,
  type ClientViewState,
} from './client-view-state'

export function captureClientViewState(): ClientViewState {
  const projects = useProjectsStore.getState()
  const ui = useUIStore.getState()
  const terminal = useTerminalStore.getState()
  const browser = useBrowserStore.getState()

  return {
    version: CLIENT_VIEW_STATE_VERSION,
    server_group_default_applied: true,
    project_canvas_settings: Object.fromEntries(
      Object.entries(projects.projectCanvasSettings).map(
        ([projectId, settings]) => [
          projectId,
          {
            worktree_sort_mode: settings.worktreeSortMode,
            worktree_group_mode: settings.worktreeGroupMode,
            server_group_order: settings.serverGroupOrder,
            pinned_labels: settings.pinnedLabels,
            labels: settings.labels,
          },
        ]
      )
    ),
    project_canvas_active_filters: projects.projectCanvasActiveFilters,
    expanded_project_ids: [...projects.expandedProjectIds],
    expanded_folder_ids: [...projects.expandedFolderIds],
    expanded_worktree_ids: [...projects.expandedWorktreeIds],
    project_access_timestamps: projects.projectAccessTimestamps,
    dashboard_worktree_collapse_overrides:
      projects.dashboardWorktreeCollapseOverrides,
    sidebar_server_filter: projects.sidebarServerFilter,
    sidebar_density: projects.sidebarDensity,
    sidebar_section_collapsed: projects.sidebarSectionCollapsed,
    recent_view_options: {
      show_pinned: projects.recentViewOptions.showPinned,
      show_needs_you: projects.recentViewOptions.showNeedsYou,
      show_recent: projects.recentViewOptions.showRecent,
      show_working: projects.recentViewOptions.showWorking,
      show_machines: projects.recentViewOptions.showMachines,
      show_projects: projects.recentViewOptions.showProjects,
      show_snoozed: projects.recentViewOptions.showSnoozed,
      show_status_text: projects.recentViewOptions.showStatusText,
    },
    pinned_recent_session_ids: projects.pinnedRecentSessionIds,
    snoozed_recent_sessions: projects.snoozedRecentSessions,
    github_view_project_ids: projects.githubViewProjectIds,
    left_sidebar_visible: ui.leftSidebarVisible,
    left_sidebar_size: ui.leftSidebarSize,
    file_browser_visible: ui.fileBrowserVisible,
    file_browser_size: ui.fileBrowserSize,
    right_sidebar_visible: ui.rightSidebarVisible,
    zen_mode: ui.zenMode,
    terminal_visible_by_worktree: terminal.terminalVisibleByWorktree,
    terminal_panel_open: terminal.terminalPanelOpen,
    terminal_visible: terminal.terminalVisible,
    terminal_height: terminal.terminalHeight,
    modal_terminal_open: terminal.modalTerminalOpen,
    browser_modal_open: browser.modalOpen,
  }
}

export function applyClientViewState(state: ClientViewState): void {
  const currentProjects = useProjectsStore.getState()
  useProjectsStore.setState({
    projectCanvasSettings: {
      ...currentProjects.projectCanvasSettings,
      ...Object.fromEntries(
        Object.entries(state.project_canvas_settings).map(
          ([projectId, settings]) => [
            projectId,
            {
              ...currentProjects.projectCanvasSettings[projectId],
              worktreeSortMode: settings.worktree_sort_mode,
              worktreeGroupMode: settings.worktree_group_mode,
              serverGroupOrder: settings.server_group_order,
              labels: settings.labels,
            },
          ]
        )
      ),
    },
    projectCanvasActiveFilters: state.project_canvas_active_filters,
    expandedProjectIds: new Set(state.expanded_project_ids),
    expandedFolderIds: new Set(state.expanded_folder_ids),
    expandedWorktreeIds: new Set(state.expanded_worktree_ids),
    projectAccessTimestamps: state.project_access_timestamps,
    dashboardWorktreeCollapseOverrides:
      state.dashboard_worktree_collapse_overrides,
    sidebarServerFilter: state.sidebar_server_filter,
    sidebarDensity: state.sidebar_density,
    sidebarSectionCollapsed: state.sidebar_section_collapsed,
    recentViewOptions: {
      showPinned: state.recent_view_options.show_pinned,
      showNeedsYou: state.recent_view_options.show_needs_you,
      showRecent: state.recent_view_options.show_recent,
      showWorking: state.recent_view_options.show_working,
      showMachines: state.recent_view_options.show_machines,
      showProjects: state.recent_view_options.show_projects,
      showSnoozed: state.recent_view_options.show_snoozed,
      showStatusText: state.recent_view_options.show_status_text,
    },
    pinnedRecentSessionIds: currentProjects.pinnedRecentSessionIds,
    snoozedRecentSessions: state.snoozed_recent_sessions,
    githubViewProjectIds: state.github_view_project_ids,
  })
  useUIStore.setState({
    leftSidebarVisible: state.left_sidebar_visible,
    leftSidebarSize: state.left_sidebar_size,
    fileBrowserVisible: state.file_browser_visible,
    fileBrowserSize: state.file_browser_size,
    rightSidebarVisible: state.right_sidebar_visible,
    zenMode: state.zen_mode,
  })
  useTerminalStore.setState({
    terminalVisibleByWorktree: state.terminal_visible_by_worktree,
    terminalPanelOpen: state.terminal_panel_open,
    terminalVisible: state.terminal_visible,
    terminalHeight: state.terminal_height,
    modalTerminalOpen: state.modal_terminal_open,
  })
  useBrowserStore.setState({ modalOpen: state.browser_modal_open })
}

/** Add the active server owner to raw IDs from legacy server UI state. */
export function scopeClientViewStateResources(
  state: ClientViewState,
  serverId: string
): ClientViewState {
  const scope = (id: string) =>
    parseServerResourceKey(id)
      ? id
      : serverResourceKey({ serverId, resourceId: id })
  const scopeKeys = <T>(record: Record<string, T>): Record<string, T> =>
    Object.fromEntries(
      Object.entries(record).map(([id, value]) => [scope(id), value])
    )

  return {
    ...state,
    project_canvas_settings: scopeKeys(state.project_canvas_settings),
    project_canvas_active_filters: scopeKeys(
      state.project_canvas_active_filters
    ),
    expanded_project_ids: state.expanded_project_ids.map(scope),
    expanded_folder_ids: state.expanded_folder_ids.map(scope),
    expanded_worktree_ids: state.expanded_worktree_ids.map(scope),
    project_access_timestamps: scopeKeys(state.project_access_timestamps),
    dashboard_worktree_collapse_overrides: scopeKeys(
      state.dashboard_worktree_collapse_overrides
    ),
    snoozed_recent_sessions: scopeKeys(state.snoozed_recent_sessions),
    github_view_project_ids: state.github_view_project_ids.map(scope),
    terminal_visible_by_worktree: scopeKeys(state.terminal_visible_by_worktree),
    terminal_panel_open: scopeKeys(state.terminal_panel_open),
    modal_terminal_open: scopeKeys(state.modal_terminal_open),
    browser_modal_open: scopeKeys(state.browser_modal_open),
  }
}
