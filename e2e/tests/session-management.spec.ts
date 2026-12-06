import {
  test,
  expect,
  activateWorktree,
  newChatSession,
  sessionTabs,
} from '../fixtures/backend-mock'

test.describe('Session Management', () => {
  test.beforeEach(async ({ mockPage }) => {
    await activateWorktree(mockPage, 'fuzzy-tiger')
  })

  test('create new session via New session button', async ({ mockPage }) => {
    await newChatSession(mockPage)

    await expect(sessionTabs(mockPage)).toHaveText(['Session 1'])
    await expect(sessionTabs(mockPage).first()).toHaveAttribute(
      'aria-selected',
      'true'
    )
  })

  test('switch between sessions', async ({ mockPage }) => {
    await newChatSession(mockPage)
    await newChatSession(mockPage)

    const tabs = sessionTabs(mockPage)
    await expect(tabs).toHaveCount(2)
    const inactive = tabs.and(mockPage.locator('[aria-selected="false"]'))
    await expect(inactive).toHaveCount(1)
    const name = await inactive.innerText()

    await inactive.click()

    await expect(tabs.filter({ hasText: name })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    await expect(
      tabs.and(mockPage.locator('[aria-selected="true"]'))
    ).toHaveCount(1)
  })

  test('rename session via double-click', async ({ mockPage }) => {
    await newChatSession(mockPage)
    const tab = sessionTabs(mockPage).first()

    await tab.dblclick()
    const input = mockPage.getByRole('textbox', { name: 'Rename session' })
    await expect(input).toBeFocused()
    await input.fill('My Renamed Session')
    await input.press('Enter')

    await expect(input).toBeHidden()
    await expect(sessionTabs(mockPage)).toHaveText(['My Renamed Session'])
  })
})
