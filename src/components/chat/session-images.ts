import { extractScreenshotBlocks } from '@/lib/screenshot-blocks'
import type { ChatMessage } from '@/types/chat'
import { extractImagePaths, stripAllMarkers } from './message-content-utils'
import { formatLocalTime } from './time-utils'

/** One image shown in a chat session, in the order it appeared. */
export interface SessionImage {
  path: string
  author: 'user' | 'agent'
  /** Unix seconds of the message that holds the image; 0 when unknown. */
  timestamp: number
  /** Start of the user's text that came with the image; '' for the agent. */
  excerpt: string
}

const EXCERPT_LENGTH = 80

function excerptOf(text: string): string {
  const plain = stripAllMarkers(text).replace(/\s+/g, ' ').trim()
  return plain.length > EXCERPT_LENGTH
    ? `${plain.slice(0, EXCERPT_LENGTH).trimEnd()}…`
    : plain
}

/**
 * Every image of the loaded messages, oldest first: images the user attached
 * (also to steered prompts) and the agent's ```screenshots paths. A path that
 * shows up again keeps its first place.
 */
export function collectSessionImages(messages: ChatMessage[]): SessionImage[] {
  const images: SessionImage[] = []
  const seen = new Set<string>()
  const add = (
    paths: string[],
    author: SessionImage['author'],
    timestamp: number,
    excerpt: string
  ) => {
    for (const path of paths) {
      if (seen.has(path)) continue
      seen.add(path)
      images.push({ path, author, timestamp, excerpt })
    }
  }

  for (const message of messages) {
    if (message.role === 'user') {
      add(
        extractImagePaths(message.content),
        'user',
        message.timestamp,
        excerptOf(message.content)
      )
      continue
    }
    if (message.role !== 'assistant') continue
    const blocks = message.content_blocks ?? []
    if (blocks.length === 0) {
      add(
        extractScreenshotBlocks(message.content).paths,
        'agent',
        message.timestamp,
        ''
      )
      continue
    }
    for (const block of blocks) {
      if (block.type === 'user_input') {
        add(
          extractImagePaths(block.text),
          'user',
          message.timestamp,
          excerptOf(block.text)
        )
      } else if (block.type === 'text') {
        add(
          extractScreenshotBlocks(block.text).paths,
          'agent',
          message.timestamp,
          ''
        )
      }
    }
  }
  return images
}

/** "You · 17:29 · <text>" or "Agent · 17:31". */
export function sessionImageCaption(image: SessionImage): string {
  return [
    image.author === 'user' ? 'You' : 'Agent',
    image.timestamp > 0 ? formatLocalTime(image.timestamp) : '',
    image.excerpt,
  ]
    .filter(Boolean)
    .join(' · ')
}

/** Short name of the image in a note chip: "17:29" or "17:31 · agent". */
export function sessionImageNoteLabel(image: SessionImage): string {
  const time = image.timestamp > 0 ? formatLocalTime(image.timestamp) : ''
  if (image.author === 'agent') return time ? `${time} · agent` : 'agent'
  return time || 'you'
}
