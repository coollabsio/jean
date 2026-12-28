import type { ChatMessage, ContentBlock } from '@/types/chat'

export const RECAP_HEADING_RE = /^##\s+Recap\s*$/im

function isFindingsTableHeader(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed.startsWith('|')) return false
  const cells = trimmed
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
    .map(cell => cell.trim())
  return cells.some(
    cell =>
      /\bstatus\b/i.test(cell) || /^(finding|issue|fix|risk)s?$/i.test(cell)
  )
}

/** True when the recap body has prose before its findings table or How to test. */
function recapBodyHasSummary(body: string): boolean {
  let inFence = false
  for (const rawLine of body.split('\n')) {
    const line = rawLine.trim()
    if (line.startsWith('```')) {
      inFence = !inFence
      continue
    }
    if (inFence || !line) continue
    if (/^#{1,6}\s+/.test(line)) {
      if (/^###\s+How to test\b/i.test(line)) return false
      continue
    }
    if (/^Tested against local dev env:/i.test(line)) continue
    if (isFindingsTableHeader(line)) return false
    return true
  }
  return false
}

function recapIncludesPreamble(
  text: string,
  start: number,
  afterHeading: number,
  end: number
): boolean {
  if (!text.slice(0, start).trim()) return false
  return !recapBodyHasSummary(text.slice(afterHeading, end))
}

export function extractRecapSection(text: string): string | null {
  const match = RECAP_HEADING_RE.exec(text)
  if (!match) return null
  const start = match.index
  const afterHeading = start + match[0].length
  const rest = text.slice(afterHeading)
  const nextHeading = /^#{1,2}\s+/m.exec(rest)
  const end = nextHeading ? afterHeading + nextHeading.index : text.length
  const section = text.slice(start, end).trim()
  if (!section) return null
  if (recapIncludesPreamble(text, start, afterHeading, end)) {
    return `${text.slice(0, start).trim()}\n\n${section}`
  }
  return section
}

export function stripRecapFromText(text: string): string {
  const match = RECAP_HEADING_RE.exec(text)
  if (!match) return text
  const start = match.index
  const afterHeading = start + match[0].length
  const rest = text.slice(afterHeading)
  const nextHeading = /^#{1,2}\s+/m.exec(rest)
  const end = nextHeading ? afterHeading + nextHeading.index : text.length
  const after = nextHeading ? text.slice(end).trim() : ''
  if (recapIncludesPreamble(text, start, afterHeading, end)) return after
  const before = text.slice(0, start).trimEnd()
  return after ? `${before}\n\n${after}`.trim() : before
}

export function stripRecapFromMessage(message: ChatMessage): ChatMessage {
  const blocks = message.content_blocks
  let changed = false
  let newBlocks: ContentBlock[] | undefined
  if (blocks && blocks.length > 0) {
    newBlocks = []
    for (const block of blocks) {
      if (block?.type === 'text' && RECAP_HEADING_RE.test(block.text)) {
        const stripped = stripRecapFromText(block.text)
        changed = true
        if (stripped) newBlocks.push({ ...block, text: stripped })
      } else {
        newBlocks.push(block)
      }
    }
  }
  let newContent = message.content
  if (newContent && RECAP_HEADING_RE.test(newContent)) {
    const stripped = stripRecapFromText(newContent)
    if (stripped !== newContent) {
      newContent = stripped
      changed = true
    }
  }
  if (!changed) return message
  return {
    ...message,
    ...(newBlocks ? { content_blocks: newBlocks } : {}),
    ...(newContent !== message.content ? { content: newContent } : {}),
  }
}

export function findLatestRecapSection(messages: ChatMessage[]): string | null {
  for (let i = messages.length - 1; i >= 0; i--) {
    const message = messages[i]
    if (!message || message.role !== 'assistant') continue

    const texts: string[] = []
    for (const block of message.content_blocks ?? []) {
      if (block?.type === 'text' && block.text.trim()) {
        texts.push(block.text)
      }
    }
    if (texts.length === 0 && message.content?.trim()) {
      texts.push(message.content)
    }

    const recap = extractRecapSection(texts.join('\n\n'))
    if (recap) return recap
  }
  return null
}
