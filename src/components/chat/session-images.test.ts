import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@/types/chat'
import {
  collectSessionImages,
  sessionImageCaption,
  sessionImageNoteLabel,
} from './session-images'
import { formatLocalTime } from './time-utils'

const marker = (path: string) =>
  `[Image attached: ${path} - Use the Read tool to view this image]`

function message(
  role: ChatMessage['role'],
  content: string,
  timestamp: number,
  content_blocks?: ChatMessage['content_blocks']
): ChatMessage {
  return {
    id: `${role}-${timestamp}`,
    session_id: 's1',
    role,
    content,
    timestamp,
    tool_calls: [],
    content_blocks,
  }
}

describe('collectSessionImages', () => {
  it('collects videos in the session and skips duplicate links, audio and code examples', () => {
    const messages = [
      message(
        'user',
        '[File: /a.mov - Use the Read tool to view this file]',
        1
      ),
      message(
        'assistant',
        '[Watch](sandbox:/mnt/data/a%20clip.mp4) [Again](/mnt/data/a%20clip.mp4)',
        2
      ),
      message(
        'assistant',
        '`./movie.webm` [Listen](/a.mp3)\n```sh\n[Example](/ignored.mp4)\n```',
        3
      ),
    ]
    expect(
      collectSessionImages(messages, '/repo').map(item => item.path)
    ).toEqual(['/a.mov', '/mnt/data/a clip.mp4', '/repo/movie.webm'])
  })

  const messages = [
    message(
      'user',
      `${marker('/a.png')}\nFix the header ${marker('/b.png')}`,
      100
    ),
    message('assistant', '', 200, [
      { type: 'text', text: 'Done.\n```screenshots\n/shot-1.png\n/a.png\n```' },
      { type: 'user_input', text: `${marker('/steer.png')} also this` },
      { type: 'text', text: '```screenshots\n/shot-2.png\n```' },
    ]),
    message('assistant', '```screenshots\n/legacy.png\n```', 300),
    message('user', marker('/b.png'), 400),
  ]

  it('lists every image once, oldest first, with its author', () => {
    expect(
      collectSessionImages(messages).map(i => [i.path, i.author, i.timestamp])
    ).toEqual([
      ['/a.png', 'user', 100],
      ['/b.png', 'user', 100],
      ['/shot-1.png', 'agent', 200],
      ['/steer.png', 'user', 200],
      ['/shot-2.png', 'agent', 200],
      ['/legacy.png', 'agent', 300],
    ])
  })

  it('captions user images with their text and agent images without', () => {
    const [user, , agent, steer] = collectSessionImages(messages)
    if (!user || !agent || !steer) throw new Error('missing images')
    const t100 = formatLocalTime(100)
    const t200 = formatLocalTime(200)
    expect(sessionImageCaption(user)).toBe(`You · ${t100} · Fix the header`)
    expect(sessionImageCaption(steer)).toBe(`You · ${t200} · also this`)
    expect(sessionImageCaption(agent)).toBe(`Agent · ${t200}`)
    expect(sessionImageNoteLabel(user)).toBe(t100)
    expect(sessionImageNoteLabel(agent)).toBe(`${t200} · agent`)
  })

  it('cuts long text to about 80 characters', () => {
    const [image] = collectSessionImages([
      message('user', `${marker('/a.png')} ${'word '.repeat(40)}`, 1),
    ])
    expect(image?.excerpt.length).toBeLessThanOrEqual(81)
    expect(image?.excerpt.endsWith('…')).toBe(true)
  })
})
