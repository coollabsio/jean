import type { Page } from '@playwright/test'
import {
  test,
  expect,
  activateWorktree,
  chatInput,
  newChatSession,
} from '../fixtures/backend-mock'
import { worktree1 } from '../fixtures/invoke-handlers'

/** Send `text` in a new session of fuzzy-tiger; returns the session id. */
async function sendInNewSession(page: Page, text: string): Promise<string> {
  await activateWorktree(page, 'fuzzy-tiger')
  await newChatSession(page)
  const sessionId = await page
    .locator('[data-session-id]')
    .first()
    .getAttribute('data-session-id')
  expect(sessionId).toBeTruthy()

  await chatInput(page).fill(text)
  await chatInput(page).press('Enter')
  // The message leaves the composer and shows in the transcript.
  await expect(chatInput(page)).toHaveValue('')
  await expect(page.getByText(text, { exact: true })).toBeVisible()
  return sessionId!
}

test.describe('Chat Messaging', () => {
  test('send a message and receive a streamed response', async ({
    mockPage,
    emitEvent,
  }) => {
    const sessionId = await sendInNewSession(mockPage, 'Hello Claude')
    const ids = { session_id: sessionId, worktree_id: worktree1.id }

    await emitEvent('chat:sending', ids)
    await emitEvent('chat:chunk', {
      ...ids,
      content: 'Hello there! How can I help?',
    })
    await expect(
      mockPage.getByText('Hello there! How can I help?')
    ).toBeVisible()

    await emitEvent('chat:done', ids)
    await expect(
      mockPage.getByText('Hello there! How can I help?')
    ).toBeVisible()
  })

  test('streaming response renders incrementally', async ({
    mockPage,
    emitEvent,
  }) => {
    const sessionId = await sendInNewSession(mockPage, 'Tell me a joke')
    const ids = { session_id: sessionId, worktree_id: worktree1.id }

    await emitEvent('chat:sending', ids)
    await emitEvent('chat:chunk', { ...ids, content: 'Why did the ' })
    await expect(mockPage.getByText('Why did the')).toBeVisible()
    await expect(mockPage.getByText('chicken')).toHaveCount(0)

    await emitEvent('chat:chunk', {
      ...ids,
      content: 'chicken cross the road?',
    })
    await expect(
      mockPage.getByText('Why did the chicken cross the road?')
    ).toBeVisible()

    await emitEvent('chat:done', ids)
  })
})
