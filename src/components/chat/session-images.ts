import { parseMediaLink } from '@/lib/media-link'
import { resolveWorktreeFilePath } from '@/lib/local-file'
import { extractScreenshotBlocks } from '@/lib/screenshot-blocks'
import type { ChatMessage } from '@/types/chat'
import {
  extractFileMentionPaths,
  extractImagePaths,
  stripAllMarkers,
} from './message-content-utils'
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

// The gallery opens on demand. Ignore examples inside fenced code.
function galleryPaths(content: string, root: string | null, user = false) {
  const { text, paths } = extractScreenshotBlocks(content)
  const result = user ? extractImagePaths(content) : []
  const addVideo = (url: string) => {
    const media = parseMediaLink(url)
    if (media?.kind !== 'video') return false
    const path = media.web
      ? media.href
      : resolveWorktreeFilePath(media.path, root)
    if (path) result.push(path)
    return true
  }
  if (user) extractFileMentionPaths(text).forEach(addVideo)
  const prose = text.replace(
    /^ {0,3}(`{3,}|~{3,})[^\n]*\n[\s\S]*?^ {0,3}\1[ \t]*$/gm,
    ''
  )
  for (const match of prose.matchAll(
    /\]\(([^)\n]+)\)|`([^`\n]+)`|(https?:\/\/[^\s<>]+)/gi
  )) {
    const url = match[1] ?? match[2] ?? match[3]
    if (url && !/\s/.test(url)) addVideo(url)
  }
  for (const path of paths) if (!addVideo(path)) result.push(path)
  return result
}

/** Session images and videos in message order, keeping the first occurrence. */
export function collectSessionImages(
  messages: ChatMessage[],
  root: string | null = null
): SessionImage[] {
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
        galleryPaths(message.content, root, true),
        'user',
        message.timestamp,
        excerptOf(message.content)
      )
      continue
    }
    if (message.role !== 'assistant') continue
    const blocks = message.content_blocks ?? []
    if (blocks.length === 0) {
      add(galleryPaths(message.content, root), 'agent', message.timestamp, '')
      continue
    }
    for (const block of blocks) {
      if (block.type === 'user_input') {
        add(
          galleryPaths(block.text, root, true),
          'user',
          message.timestamp,
          excerptOf(block.text)
        )
      } else if (block.type === 'text') {
        add(galleryPaths(block.text, root), 'agent', message.timestamp, '')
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
