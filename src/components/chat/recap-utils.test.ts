import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@/types/chat'
import {
  extractRecapSection,
  findLatestRecapSection,
  stripRecapFromText,
} from './recap-utils'

function assistantMessage(id: string, text: string): ChatMessage {
  return {
    id,
    session_id: 'session-1',
    role: 'assistant',
    content: text,
    timestamp: 1,
    tool_calls: [],
    content_blocks: [{ type: 'text', text }],
  }
}

describe('recap-utils', () => {
  it('finds the latest assistant recap section', () => {
    const recap = findLatestRecapSection([
      assistantMessage('old', '## Recap\n\nOld summary'),
      assistantMessage('new', 'Done.\n\n## Recap\n\nNew summary\n\n- caveat'),
    ])

    expect(recap).toBe('## Recap\n\nNew summary\n\n- caveat')
  })

  it('returns null when a session has no recap', () => {
    expect(findLatestRecapSection([assistantMessage('msg', 'No recap')])).toBe(
      null
    )
  })

  it('keeps the answer before a recap that only has a findings table', () => {
    const answer = 'The answer is in `internal/chat`.'
    const table =
      '| # | Finding | Fix / status |\n|---|---------|--------------|\n| 1 | checked | Fixed: identified |'
    const text = `${answer}\n\n## Recap\n\n${table}`

    expect(extractRecapSection(text)).toBe(`${answer}\n\n## Recap\n\n${table}`)
    expect(stripRecapFromText(text)).toBe('')
  })

  it('does not duplicate prose when the recap has its own summary', () => {
    const text = 'Answer before.\n\n## Recap\n\nSummary inside.\n\n- caveat'

    expect(extractRecapSection(text)).toBe(
      '## Recap\n\nSummary inside.\n\n- caveat'
    )
    expect(stripRecapFromText(text)).toBe('Answer before.')
  })

  it('treats a tested line before the table as part of a summaryless recap', () => {
    const answer = 'Read-only check.'
    const table =
      '| # | Finding | Status |\n|---|---|---|\n| 1 | checked | Open |'
    const text = `${answer}\n\n## Recap\n\nTested against local dev env: No\n\n${table}`

    expect(extractRecapSection(text)).toBe(
      `${answer}\n\n## Recap\n\nTested against local dev env: No\n\n${table}`
    )
  })
})
