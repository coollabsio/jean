import {
  test,
  expect,
  activateWorktree,
  newChatSession,
} from '../fixtures/backend-mock'

test.describe('Model Selection', () => {
  test.beforeEach(async ({ mockPage }) => {
    await activateWorktree(mockPage, 'fuzzy-tiger')
    await newChatSession(mockPage)
  })

  test('model selector shows current model in chat toolbar', async ({
    mockPage,
  }) => {
    // The preferences select the "sonnet" alias.
    await expect(
      mockPage.getByRole('button', { name: 'Choose backend and model' })
    ).toContainText('Sonnet')
  })

  test('changing model updates the selector value', async ({ mockPage }) => {
    const picker = mockPage.getByRole('button', {
      name: 'Choose backend and model',
    })
    await picker.click()

    const opus = mockPage
      .getByRole('listbox', { name: 'Suggestions' })
      .getByRole('option', { name: /^Opus/ })
      .first()
    const opusName = (await opus.innerText()).split('\n')[0]!
    await opus.click()
    await mockPage.keyboard.press('Escape')

    await expect(picker).toContainText(opusName)
    await expect(picker).not.toContainText('Sonnet')
  })
})
