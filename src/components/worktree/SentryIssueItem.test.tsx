import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@/test/test-utils'
import { SentryIssueItem } from './SentryIssueItem'
import type { SentryIssue } from '@/types/sentry'

const issue: SentryIssue = {
  id: '123',
  shortId: 'COOLIFY-BXB',
  title: 'Connection timed out after 10001 milliseconds',
  culprit: '/app/Jobs/SendMessageToSlack.php',
  permalink: 'https://sentry.io/issues/123',
  level: 'error',
  status: 'unresolved',
  count: '37253',
  userCount: 1,
  firstSeen: '2026-01-01T00:00:00Z',
  lastSeen: '2026-01-02T00:00:00Z',
  project: { id: '1', name: 'Coolify', slug: 'coolify' },
}

function renderIssue() {
  return render(
    <SentryIssueItem
      issue={issue}
      index={0}
      isSelected={false}
      isCreating={false}
      onMouseEnter={vi.fn()}
      onClick={vi.fn()}
      onInvestigate={vi.fn()}
    />
  )
}

describe('SentryIssueItem', () => {
  it('shows the issue id, title and compact event and user counts', () => {
    renderIssue()

    expect(screen.getByText('COOLIFY-BXB')).toBeInTheDocument()
    expect(screen.getByText(issue.title)).toBeInTheDocument()
    expect(screen.getByText(/37\.3K events/)).toBeInTheDocument()
    expect(screen.getByText(/1 user$/)).toBeInTheDocument()
  })
})
