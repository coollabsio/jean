import type { Page } from '@playwright/test'
import {
  test,
  expect,
  chatInput,
  installBackendMock,
  waitForAppReady,
} from '../fixtures/backend-mock'
import { project, worktree1 } from '../fixtures/invoke-handlers'

/**
 * End-to-end coverage for the "lost session on web refresh" bug.
 *
 * The frontend race that was fixed: TerminalView used to auto-create a
 * default shell on mount before `useUIStatePersistence` finished hydrating
 * from `ui_state.json`. That spawned a phantom PTY on the backend, which
 * then got overwritten when restore completed — leaving an orphan shell
 * in `TERMINAL_SESSIONS` and a visible flash that looked like "my terminal
 * disappeared".
 *
 * These tests exercise the full mount → restore → auto-create sequence in
 * a real Chromium browser via Playwright and assert on the rendered tab
 * count. The critical regression guard: after refresh, no extra
 * default-labeled ("Shell") tab appears when the persisted state already
 * has live terminals.
 */

const PERSISTED_TERM_LABELS = {
  shell: 'MyShell',
  dev: 'MyDev',
}

function buildUiStateWithLiveTerminals(): Record<string, unknown> {
  const worktreeId = worktree1.id
  return {
    version: 1,
    active_project_id: project.id,
    active_worktree_id: worktreeId,
    active_worktree_path: worktree1.path,
    expanded_project_ids: [project.id],
    project_canvas_settings: {
      [project.id]: { worktree_sort_mode: 'manual' },
    },
    terminal_instances: {
      [worktreeId]: [
        {
          id: 'live-term-shell',
          command: null,
          command_args: null,
          label: PERSISTED_TERM_LABELS.shell,
          kind: 'panel',
        },
        {
          id: 'live-term-dev',
          command: 'pnpm dev',
          command_args: null,
          label: PERSISTED_TERM_LABELS.dev,
          kind: 'panel',
        },
      ],
    },
    terminal_active_ids: { [worktreeId]: 'live-term-shell' },
    terminal_panel_open: { [worktreeId]: true },
    terminal_visible: true,
    terminal_height: 30,
  }
}

/**
 * Load the app once with `uiState` persisted on the server and `liveIds` the
 * PTYs the backend still runs. The mock is installed before the first load
 * so the browser's own view state starts empty, as on a fresh tab; the
 * tests' `reload()` is then the web refresh under test.
 */
async function openWithTerminals(
  page: Page,
  uiState: Record<string, unknown>,
  liveIds: string[]
) {
  await installBackendMock(page)
  await page.addInitScript(
    ({ uiState, liveIds }) => {
      const w = window as unknown as {
        __JEAN_E2E_MOCK__: {
          invokeHandlers: Record<string, (args?: any) => unknown>
        }
        __START_CALLS__?: unknown[]
      }
      const handlers = w.__JEAN_E2E_MOCK__.invokeHandlers
      handlers.load_ui_state = () => uiState
      handlers.get_active_terminals = () => liveIds
      // A live id makes the frontend replay the PTY, not start a new one.
      handlers.has_active_terminal = args => liveIds.includes(args?.terminalId)
      handlers.start_terminal = args => {
        ;(w.__START_CALLS__ ??= []).push(args ?? {})
        return null
      }
      handlers.terminal_resize = () => null
      handlers.terminal_write = () => null
      handlers.stop_terminal = () => true
    },
    { uiState, liveIds }
  )
  await page.goto('/')
  await waitForAppReady(page)
}

async function refresh(page: Page) {
  await page.reload()
  await waitForAppReady(page)
}

const LIVE_IDS = ['live-term-shell', 'live-term-dev']
const tab = (page: Page, label: string) =>
  page.locator('button').filter({ hasText: label })
// The auto-created default shell is labelled "Shell"; "MyShell" is not it.
const defaultShellTab = (page: Page) =>
  tab(page, 'Shell').filter({ hasNotText: PERSISTED_TERM_LABELS.shell })

test.describe('Terminal session persistence on web refresh', () => {
  test('restores persisted panel terminals across refresh — no phantom shell', async ({
    page,
  }) => {
    await openWithTerminals(page, buildUiStateWithLiveTerminals(), LIVE_IDS)

    for (const load of ['first load', 'after refresh']) {
      if (load === 'after refresh') await refresh(page)
      await expect(tab(page, PERSISTED_TERM_LABELS.shell), load).toHaveCount(1)
      await expect(tab(page, PERSISTED_TERM_LABELS.dev), load).toHaveCount(1)
      // REGRESSION GUARD: no extra default "Shell" tab from the
      // pre-hydration auto-create race.
      await expect(defaultShellTab(page), load).toHaveCount(0)
    }
  })

  test('after refresh, no phantom start_terminal is invoked for a phantom id', async ({
    page,
  }) => {
    // The persisted ids are still live, so the frontend must replay them
    // instead of calling start_terminal, and must not auto-create a shell
    // before the persisted terminals reach the store.
    await openWithTerminals(page, buildUiStateWithLiveTerminals(), LIVE_IDS)

    for (const load of ['first load', 'after refresh']) {
      if (load === 'after refresh') await refresh(page)
      // The tab proves hydration completed.
      await expect(tab(page, PERSISTED_TERM_LABELS.shell), load).toHaveCount(1)
      const calls = await page.evaluate(
        () => (window as { __START_CALLS__?: unknown[] }).__START_CALLS__ ?? []
      )
      expect(calls, load).toEqual([])
    }
  })

  test('dead-PTY branch: stale terminal labels are gone after refresh', async ({
    page,
  }) => {
    // Same ui_state as the live case, but the backend reports zero live
    // PTYs (e.g. the server restarted between sessions).
    await openWithTerminals(page, buildUiStateWithLiveTerminals(), [])

    for (const load of ['first load', 'after refresh']) {
      if (load === 'after refresh') await refresh(page)
      await expect(chatInput(page), load).toBeVisible()
      // The dead-PTY branch clears the persisted terminals from the store,
      // and TerminalView's auto-create does not re-spawn them.
      await expect(tab(page, PERSISTED_TERM_LABELS.shell), load).toHaveCount(0)
      await expect(tab(page, PERSISTED_TERM_LABELS.dev), load).toHaveCount(0)
    }
  })

  test('terminal_panel_open + terminal_visible restore across refresh even when no instances are persisted', async ({
    page,
  }) => {
    // No terminal_instances, but ui_state records that the panel was open.
    // These flags must restore and re-open the panel.
    await openWithTerminals(
      page,
      {
        version: 1,
        active_project_id: project.id,
        active_worktree_id: worktree1.id,
        active_worktree_path: worktree1.path,
        expanded_project_ids: [project.id],
        project_canvas_settings: {
          [project.id]: { worktree_sort_mode: 'manual' },
        },
        terminal_panel_open: { [worktree1.id]: true },
        terminal_visible: true,
      },
      []
    )

    for (const load of ['first load', 'after refresh']) {
      if (load === 'after refresh') await refresh(page)
      await expect(chatInput(page), load).toBeVisible()
      // The tab bar's "New terminal" button proves the panel is expanded,
      // and TerminalView auto-creates a default shell in it.
      await expect(
        page.getByRole('button', { name: 'New terminal' }),
        load
      ).toBeVisible()
      await expect(tab(page, 'Shell').first(), load).toBeVisible()
    }
  })
})
