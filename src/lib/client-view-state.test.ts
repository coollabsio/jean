import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  CLIENT_VIEW_STATE_STORAGE_KEY,
  defaultClientViewState,
  loadClientViewState,
  loadStoredClientViewState,
  saveClientViewState,
} from './client-view-state'

describe('client view state', () => {
  const storage = new Map<string, string>()

  beforeEach(() => {
    storage.clear()
    vi.mocked(localStorage.getItem).mockImplementation(
      key => storage.get(key) ?? null
    )
    vi.mocked(localStorage.setItem).mockImplementation((key, value) => {
      storage.set(key, value)
    })
  })

  it('keeps a saved Linear canvas filter', () => {
    saveClientViewState({
      ...defaultClientViewState,
      project_canvas_active_filters: { 'server-a:project-1': 'linear' },
    })

    expect(loadClientViewState().project_canvas_active_filters).toEqual({
      'server-a:project-1': 'linear',
    })
  })

  it('round-trips client-owned view settings', () => {
    const state = {
      ...defaultClientViewState,
      expanded_project_ids: ['server-a:project-1'],
      expanded_folder_ids: ['server-a:folder-1'],
      expanded_worktree_ids: ['server-a:worktree-1'],
      project_access_timestamps: { 'server-a:project-1': 123 },
      dashboard_worktree_collapse_overrides: { 'server-a:worktree-1': true },
      project_canvas_settings: {
        'server-a:project-1': {
          worktree_sort_mode: 'manual' as const,
          pinned_labels: [{ name: 'Important', color: '#ff0000' }],
          labels: [{ name: 'Important', color: '#ff0000' }],
        },
      },
      project_canvas_active_filters: {
        'server-a:project-1': 'label:Important',
      },
      sidebar_server_filter: 'server-a',
      sidebar_density: 'detailed' as const,
      sidebar_section_collapsed: {
        folders: true,
        'projects:all': true,
        servers: false,
        snoozed: false,
      },
      recent_view_options: {
        show_pinned: false,
        show_needs_you: false,
        show_recent: false,
        show_working: false,
        show_machines: false,
        show_projects: false,
        show_snoozed: false,
        show_status_text: false,
      },
      pinned_recent_session_ids: ['server-a:session-1'],
      snoozed_recent_sessions: { 'server-a:session-2': 1_700_000_000 },
      left_sidebar_visible: true,
      left_sidebar_size: 320,
      file_browser_visible: true,
      file_browser_size: 360,
      right_sidebar_visible: true,
      zen_mode: true,
      terminal_visible_by_worktree: { 'server-a:worktree-1': true },
      terminal_height: 42,
      modal_terminal_open: { 'server-a:worktree-1': true },
      browser_modal_open: { 'server-a:worktree-1': false },
    }

    saveClientViewState(state)

    expect(loadClientViewState()).toEqual(state)
  })

  it('parses one sidebar density and migrates the old per-tab record', () => {
    const loadWith = (sidebarDensity: unknown) => {
      storage.set(
        CLIENT_VIEW_STATE_STORAGE_KEY,
        JSON.stringify({
          ...defaultClientViewState,
          sidebar_density: sidebarDensity,
        })
      )
      return loadClientViewState().sidebar_density
    }

    expect(loadWith('detailed')).toBe('detailed')
    expect(loadWith({ projects: 'detailed', recent: 'compact' })).toBe(
      'detailed'
    )
    expect(loadWith({ projects: 'compact', recent: 'detailed' })).toBe(
      'compact'
    )
    expect(loadWith({ recent: 'detailed' })).toBe('compact')
    expect(loadWith('huge')).toBe('compact')
    expect(loadWith(undefined)).toBe('compact')
  })

  it('parses each Recent view option on its own and drops Group by project', () => {
    const loadWith = (recentViewOptions: unknown) => {
      storage.set(
        CLIENT_VIEW_STATE_STORAGE_KEY,
        JSON.stringify({
          ...defaultClientViewState,
          recent_view_options: recentViewOptions,
        })
      )
      return loadClientViewState().recent_view_options
    }

    const defaults = defaultClientViewState.recent_view_options
    expect(
      loadWith({
        group_by_project: true,
        show_needs_you: false,
        show_snoozed: false,
        show_status_text: false,
      })
    ).toEqual({
      ...defaults,
      show_needs_you: false,
      show_snoozed: false,
      show_status_text: false,
    })
    expect(loadWith({ show_snoozed: false, show_status_text: 1 })).toEqual({
      ...defaults,
      show_snoozed: false,
      show_status_text: true,
    })
    expect(loadWith(undefined)).toEqual(defaults)
    expect(loadWith([true, false])).toEqual(defaults)
  })

  it('ignores the removed sidebar tab field', () => {
    storage.set(
      CLIENT_VIEW_STATE_STORAGE_KEY,
      JSON.stringify({
        ...defaultClientViewState,
        sidebar_active_tab: 'recent',
        left_sidebar_visible: true,
      })
    )

    expect(loadClientViewState()).toEqual({
      ...defaultClientViewState,
      left_sidebar_visible: true,
    })
  })

  it('returns defaults for missing, malformed, or unsupported data', () => {
    expect(loadStoredClientViewState()).toBeNull()
    expect(loadClientViewState()).toEqual(defaultClientViewState)

    localStorage.setItem(CLIENT_VIEW_STATE_STORAGE_KEY, '{not json')
    expect(loadClientViewState()).toEqual(defaultClientViewState)

    localStorage.setItem(
      CLIENT_VIEW_STATE_STORAGE_KEY,
      JSON.stringify({ version: 99, left_sidebar_visible: true })
    )
    expect(loadClientViewState()).toEqual(defaultClientViewState)
  })

  it('keeps valid fields and falls back for invalid fields', () => {
    localStorage.setItem(
      CLIENT_VIEW_STATE_STORAGE_KEY,
      JSON.stringify({
        version: 1,
        expanded_project_ids: ['project-1', 2],
        left_sidebar_visible: true,
        left_sidebar_size: 'wide',
        terminal_visible_by_worktree: { good: false, bad: 'yes' },
        // Removed dock settings from older versions are dropped
        modal_terminal_dock_mode: 'right',
        browser_side_pane_open: { good: true },
        project_canvas_settings: {
          good: { worktree_sort_mode: 'created' },
          bad: { worktree_sort_mode: 'newest' },
          grouped: {
            worktree_group_mode: 'server',
            server_group_order: ['remote-1', 'local'],
          },
          badGroup: { worktree_group_mode: 'label' },
          badOrder: { server_group_order: [1] },
        },
        project_canvas_active_filters: {
          good: 'all',
          label: 'label:Important',
          badType: 4,
          badValue: 'newest',
        },
      })
    )

    expect(loadClientViewState()).toEqual({
      ...defaultClientViewState,
      expanded_project_ids: ['project-1'],
      left_sidebar_visible: true,
      terminal_visible_by_worktree: { good: false },
      project_canvas_settings: {
        good: { worktree_sort_mode: 'created' },
        grouped: {
          worktree_group_mode: 'server',
          server_group_order: ['remote-1', 'local'],
        },
      },
      project_canvas_active_filters: {
        good: 'all',
        label: 'label:Important',
      },
    })
  })

  it('moves saved Status grouping to the default once, then keeps new choices', () => {
    const project_canvas_settings = {
      project: {
        worktree_sort_mode: 'manual' as const,
        worktree_group_mode: 'state' as const,
      },
    }
    storage.set(
      CLIENT_VIEW_STATE_STORAGE_KEY,
      JSON.stringify({ version: 1, project_canvas_settings })
    )
    const migrated = loadClientViewState()
    expect(migrated.project_canvas_settings).toEqual({
      project: { worktree_sort_mode: 'manual' },
    })

    saveClientViewState({ ...migrated, project_canvas_settings })
    expect(loadClientViewState().project_canvas_settings).toEqual(
      project_canvas_settings
    )
  })

  it('does not throw when client storage is unavailable', () => {
    vi.mocked(localStorage.getItem).mockImplementation(() => {
      throw new Error('blocked')
    })
    expect(loadClientViewState()).toEqual(defaultClientViewState)

    vi.mocked(localStorage.setItem).mockImplementation(() => {
      throw new Error('full')
    })
    expect(() => saveClientViewState(defaultClientViewState)).not.toThrow()
  })
})
