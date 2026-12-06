/**
 * Playwright test fixture that replaces the Jean backend with in-memory
 * handlers. It sets `window.__JEAN_E2E_MOCK__`, which `invoke()` and
 * `listen()` in src/lib/transport.ts use instead of the native bridge or
 * WebSocket, so the app runs as a connected web client.
 * Usage: import { test, expect } from '../fixtures/backend-mock'
 */

import { test as base, expect, type Page } from '@playwright/test'
import { defaultResponses, sessionFixtures } from './invoke-handlers'

interface BackendMockFixtures {
  /** Page with the backend mock injected. Navigates to '/' automatically. */
  mockPage: Page
  /** Override specific command responses for this test. */
  responseOverrides: Record<string, unknown>
  /** Emit a backend event to the app, as the Go core does. */
  emitEvent: (event: string, payload: unknown) => Promise<void>
}

export const test = base.extend<BackendMockFixtures>({
  // Default: no overrides. Tests can set this via test.use({})
  responseOverrides: [{}, { option: true }],

  mockPage: async ({ page, responseOverrides }, use) => {
    const responses = { ...defaultResponses, ...responseOverrides }

    // Keys explicitly overridden — these take precedence over dynamic handlers
    const overrideKeys = Object.keys(responseOverrides)

    await page.addInitScript(
      ({
        responseMap,
        overrideKeys,
        fixtures,
      }: {
        responseMap: Record<string, unknown>
        overrideKeys: string[]
        fixtures: typeof sessionFixtures
      }) => {
        const overrideSet = new Set(overrideKeys)
        // Opt-in seed data, e.g. `/?fixture=delegation`
        const fixture =
          fixtures[new URLSearchParams(location.search).get('fixture') ?? '']

        // In-memory session store for stateful handlers
        const sessionStore: Record<
          string,
          {
            sessions: Array<Record<string, unknown>>
            active_session_id: string | null
          }
        > = {}
        const worktreeStore: Array<Record<string, unknown>> = Array.isArray(
          responseMap.list_worktrees
        )
          ? structuredClone(responseMap.list_worktrees)
          : []

        function getWorktreeStore(worktreeId: string) {
          if (!sessionStore[worktreeId]) {
            const seededWorktree = worktreeStore.find(
              worktree => worktree.id === worktreeId
            )
            const seededSessions =
              fixture?.worktreeId === worktreeId
                ? structuredClone(fixture.sessions)
                : Array.isArray(seededWorktree?.sessions)
                  ? structuredClone(
                      seededWorktree.sessions as Record<string, unknown>[]
                    )
                  : []
            sessionStore[worktreeId] = {
              sessions: seededSessions,
              active_session_id:
                typeof seededSessions[0]?.id === 'string'
                  ? seededSessions[0].id
                  : null,
            }
          }
          return sessionStore[worktreeId]
        }

        // Commands that need dynamic responses based on args
        const dynamicHandlers: Record<
          string,
          (args?: Record<string, unknown>) => unknown
        > = {
          get_sessions: args => {
            const wid = (args?.worktreeId as string) ?? 'unknown'
            const store = getWorktreeStore(wid)
            return {
              worktree_id: wid,
              sessions: store.sessions,
              active_session_id: store.active_session_id,
              version: 2,
            }
          },
          list_worktrees: args => {
            const projectId = (args?.projectId ?? args?.project_id) as
              | string
              | undefined
            return structuredClone(
              worktreeStore
                .filter(
                  worktree =>
                    projectId == null || worktree.project_id === projectId
                )
                .sort((a, b) => Number(a.order ?? 0) - Number(b.order ?? 0))
            )
          },
          reorder_worktrees: args => {
            const orderedIds = Array.isArray(args?.worktreeIds)
              ? (args.worktreeIds as string[])
              : []
            const orderById = new Map(
              orderedIds.map((worktreeId, index) => [worktreeId, index + 1])
            )

            for (const worktree of worktreeStore) {
              if (typeof worktree.id !== 'string') continue
              const nextOrder = orderById.get(worktree.id)
              if (nextOrder != null) {
                worktree.order = nextOrder
              }
            }

            return null
          },
          create_session: args => {
            const wid = (args?.worktreeId as string) ?? 'unknown'
            const store = getWorktreeStore(wid)
            const name =
              (args?.name as string) || `Session ${store.sessions.length + 1}`
            const session = {
              id: `session-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
              name,
              order: store.sessions.length,
              created_at: Date.now() / 1000,
              messages: [],
            }
            store.sessions.unshift(session)
            store.active_session_id = session.id
            return session
          },
          rename_session: args => {
            const wid = (args?.worktreeId as string) ?? 'unknown'
            const store = getWorktreeStore(wid)
            const session = store.sessions.find(s => s.id === args?.sessionId)
            if (session) {
              session.name = args?.newName as string
            }
            return null
          },
          set_active_session: args => {
            const wid = (args?.worktreeId as string) ?? 'unknown'
            const store = getWorktreeStore(wid)
            store.active_session_id = (args?.sessionId as string) ?? null
            return null
          },
          set_session_model: args => {
            const wid = (args?.worktreeId as string) ?? 'unknown'
            const store = getWorktreeStore(wid)
            const session = store.sessions.find(s => s.id === args?.sessionId)
            if (session) {
              session.selected_model = args?.model as string
            }
            return null
          },
          get_session: args => {
            const wid = (args?.worktreeId as string) ?? 'unknown'
            const store = getWorktreeStore(wid)
            const session = store.sessions.find(s => s.id === args?.sessionId)
            return session
              ? structuredClone(session)
              : {
                  id: args?.sessionId ?? 'unknown',
                  name: 'Session',
                  order: 0,
                  created_at: Date.now() / 1000,
                  messages: [],
                }
          },
          get_recent_worktrees: () => {
            // Same as an unmocked command without a fixture
            if (!fixture) return null
            const worktree = worktreeStore.find(
              item => item.id === fixture.worktreeId
            )
            const projects = Array.isArray(responseMap.list_projects)
              ? (responseMap.list_projects as Record<string, unknown>[])
              : []
            const project = projects.find(
              item => item.id === worktree?.project_id
            )
            const items = getWorktreeStore(fixture.worktreeId).sessions.map(
              session => ({
                projectId: project?.id,
                projectName: project?.name,
                worktree,
                session,
                lastActivityAt: session.updated_at,
                added: 0,
                removed: 0,
              })
            )
            return { items, total: items.length, failedWorktreeIds: [] }
          },
          send_chat_message: args => {
            // Return a mock assistant ChatMessage
            // Actual streaming is handled via emitEvent
            return {
              id: `msg-${Date.now()}`,
              session_id: args?.sessionId ?? 'unknown',
              role: 'assistant',
              content: 'Mock response',
              content_blocks: [{ type: 'text', text: 'Mock response' }],
              timestamp: Math.floor(Date.now() / 1000),
              cost_usd: 0.001,
              duration_ms: 500,
              model: 'sonnet',
              tool_calls: [],
              cancelled: false,
            }
          },
        }

        const handlers: Record<string, (args?: any) => unknown> = {}

        for (const [cmd, data] of Object.entries(responseMap)) {
          // Keep worktree list overrides stateful so reorder_worktrees can update
          // the same in-memory data during tests.
          if (cmd === 'list_worktrees' || cmd === 'reorder_worktrees') {
            handlers[cmd] = dynamicHandlers[cmd]
          } else if (overrideSet.has(cmd)) {
            // If explicitly overridden, use static response (override wins over dynamic)
            handlers[cmd] = () => structuredClone(data)
          } else if (dynamicHandlers[cmd]) {
            handlers[cmd] = dynamicHandlers[cmd]
          } else {
            handlers[cmd] = () => structuredClone(data)
          }
        }

        // Also add dynamic handlers that aren't in the response map
        for (const [cmd, handler] of Object.entries(dynamicHandlers)) {
          if (!handlers[cmd]) {
            handlers[cmd] = handler
          }
        }

        ;(window as any).__JEAN_E2E_MOCK__ = {
          invokeHandlers: handlers,
          eventEmitter: new EventTarget(),
        }
      },
      { responseMap: responses, overrideKeys, fixtures: sessionFixtures }
    )

    await page.goto('/')
    await use(page)
  },

  emitEvent: async ({ mockPage }, use) => {
    const emitFn = async (event: string, payload: unknown) => {
      await mockPage.evaluate(
        ({ event, payload }) => {
          const emitter = (window as any).__JEAN_E2E_MOCK__?.eventEmitter
          if (emitter) {
            emitter.dispatchEvent(new CustomEvent(event, { detail: payload }))
          }
        },
        { event, payload }
      )
    }
    await use(emitFn)
  },
})

export { expect }

/**
 * Helper: open sidebar and click a worktree to activate it.
 * Waits for the chat view to appear.
 */
export async function activateWorktree(
  page: Page,
  worktreeName: string
): Promise<void> {
  // Ensure sidebar is visible
  const projectsHeader = page.getByRole('tab', { name: 'Workspace' })
  if (!(await projectsHeader.isVisible().catch(() => false))) {
    await page.keyboard.press('ControlOrMeta+b')
    await page.waitForTimeout(500)
  }
  await expect(projectsHeader).toBeVisible({ timeout: 3000 })

  // Click the worktree name in the sidebar row (the canvas lists it too).
  // The row's centre is its expand toggle, which only lists the sessions.
  await page
    .getByRole('button', { name: `${worktreeName} Expand sessions` })
    .getByText(worktreeName, { exact: true })
    .click()
  await page.waitForTimeout(1000)

  // Wait for chat view (dashboard empty state should be gone)
  await expect(
    page.getByText('Your imagination is the only limit')
  ).not.toBeVisible({ timeout: 3000 })
}
