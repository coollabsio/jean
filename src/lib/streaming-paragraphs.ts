import type { ContentBlock } from '@/types/chat'

const FENCE = /^\s*(?:(?:[-*+]|\d{1,9}[.)])\s+)?(`{3,}(?!.*`)|~{3,})/
const LIST_ITEM = /^\s*(?:[-*+]|\d{1,9}[.)])\s/
const HEADING = /^ {0,3}#{1,6}(?:\s|$)/
const TABLE_ROW = /^\s*\|/

/**
 * Length of the part of a streamed text that is complete: whole paragraphs,
 * list items, table rows, and code blocks. A heading waits for the text below
 * it.
 */
export function finishedTextLength(text: string): number {
  let finished = 0
  let fence: string | null = null
  let afterHeading = false
  let tableRows = 0
  let lineStart = 0

  for (;;) {
    const newline = text.indexOf('\n', lineStart)
    if (newline < 0) return finished
    const line = text.slice(lineStart, newline)
    const lineEnd = newline + 1

    if (fence) {
      const trimmed = line.trim()
      if (
        trimmed.length >= fence.length &&
        trimmed === fence.charAt(0).repeat(trimmed.length)
      ) {
        fence = null
        finished = lineEnd
      }
    } else if (!line.trim()) {
      if (!afterHeading) finished = lineEnd
      tableRows = 0
    } else {
      const startsBlock = LIST_ITEM.test(line) || HEADING.test(line)
      if (startsBlock && !afterHeading) finished = lineStart
      afterHeading = HEADING.test(line)
      fence = FENCE.exec(line)?.[1] ?? null
      // The header and delimiter rows make the table; then each row counts.
      tableRows = TABLE_ROW.test(line) ? tableRows + 1 : 0
      if (tableRows > 2) finished = lineEnd
    }
    lineStart = lineEnd
  }
}

/**
 * Hides the unfinished end of the text that streams now. Only the last block
 * can still grow. `shownText` is a text that is shown in full in any case.
 */
export function holdUnfinishedText(
  blocks: ContentBlock[],
  streamingContent: string,
  shownText: string | null
): { blocks: ContentBlock[]; streamingContent: string } {
  const last = blocks.at(-1)
  if (last && last.type !== 'text') return { blocks, streamingContent }
  const text = last ? last.text : streamingContent
  const length = Math.max(
    finishedTextLength(text),
    shownText && text.startsWith(shownText) ? shownText.length : 0
  )
  const held = text.slice(length)
  if (!held) return { blocks, streamingContent }
  return {
    blocks: !last
      ? blocks
      : length === 0
        ? blocks.slice(0, -1)
        : [
            ...blocks.slice(0, -1),
            { type: 'text', text: text.slice(0, length) },
          ],
    streamingContent: streamingContent.endsWith(held)
      ? streamingContent.slice(0, -held.length)
      : streamingContent,
  }
}
