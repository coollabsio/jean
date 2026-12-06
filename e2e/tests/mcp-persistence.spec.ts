import type { Locator, Page } from '@playwright/test'
import {
  test,
  expect,
  installBackendMock,
  newChatSession,
  sessionTabs,
  waitForAppReady,
} from '../fixtures/backend-mock'
import { worktree1 } from '../fixtures/invoke-handlers'

// The per-session MCP toggles live in the composer's Settings menu, which
// desktop shows only when the composer is narrow. Mobile always shows it.
test.use({ viewport: { width: 390, height: 844 } })

async function openWorktree(page: Page) {
  await installBackendMock(
    page,
    {
      get_mcp_servers: [
        { name: 'test-server-1', scope: 'user', backend: 'claude' },
        { name: 'test-server-2', scope: 'project', backend: 'claude' },
      ].map(server => ({ ...server, disabled: false, config: {} })),
      check_mcp_health: { statuses: {} },
    },
    { persistSessions: true }
  )
  await page.goto('/')
  await waitForAppReady(page)
  await page.getByRole('button', { name: 'Open fuzzy-tiger' }).click()
}

async function openMcpSheet(page: Page): Promise<Locator> {
  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  await page.getByRole('menuitem', { name: /MCP/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Manage MCP servers' })
  await expect(sheet).toBeVisible()
  return sheet
}

const serverToggle = (sheet: Locator, name: string) =>
  sheet.getByRole('button', { name: new RegExp(`^${name}\\b`) })

/** The MCP servers the mock backend stored for the worktree's first session. */
const storedServers = (page: Page) =>
  page.evaluate(worktreeId => {
    const stores = JSON.parse(
      sessionStorage.getItem('__jean_e2e_sessions__') ?? '{}'
    )
    return stores[worktreeId]?.sessions?.[0]?.enabled_mcp_servers ?? null
  }, worktree1.id)

/** New servers start enabled; turn test-server-1 off for a new session. */
async function disableServer1(page: Page) {
  await newChatSession(page)
  const sheet = await openMcpSheet(page)
  await expect(serverToggle(sheet, 'test-server-1')).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  await serverToggle(sheet, 'test-server-1').click()
  await expect(serverToggle(sheet, 'test-server-1')).toHaveAttribute(
    'aria-pressed',
    'false'
  )
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()
}

test.describe('MCP Server Session Persistence', () => {
  test('toggled MCP server is saved via update_session_state', async ({
    page,
  }) => {
    await openWorktree(page)
    await disableServer1(page)

    // The save is debounced.
    await expect
      .poll(() => storedServers(page))
      .toEqual(['claude:test-server-2'])
  })

  test('MCP server state persists in session store across reload', async ({
    page,
  }) => {
    await openWorktree(page)
    await disableServer1(page)
    await expect
      .poll(() => storedServers(page))
      .toEqual(['claude:test-server-2'])

    await page.reload()
    await waitForAppReady(page)
    await page.getByRole('button', { name: 'Open fuzzy-tiger' }).click()
    await expect(sessionTabs(page)).toHaveText(['Session 1'])

    const sheet = await openMcpSheet(page)
    await expect(serverToggle(sheet, 'test-server-1')).toHaveAttribute(
      'aria-pressed',
      'false'
    )
    await expect(serverToggle(sheet, 'test-server-2')).toHaveAttribute(
      'aria-pressed',
      'true'
    )
  })
})
