import { beforeEach, describe, expect, it, vi } from 'vitest'

const { mockInvoke } = vi.hoisted(() => ({ mockInvoke: vi.fn() }))

vi.mock('@/lib/transport', () => ({
  invoke: mockInvoke,
  invokeForServer: vi.fn(),
}))

import { useChatStore } from '@/store/chat-store'
import {
  formatImageNotePrompt,
  imageNoteText,
  parseImageNote,
  setImageNoteInPrompt,
} from './image-note-prompt'

function chips() {
  return useChatStore.getState().pendingTextFiles['s1'] ?? []
}

describe('image note prompt', () => {
  beforeEach(() => {
    useChatStore.setState({ pendingTextFiles: {} })
    mockInvoke.mockReset()
    let n = 0
    mockInvoke.mockImplementation(async (cmd: string, args: unknown) => {
      if (cmd === 'save_pasted_text') {
        n += 1
        return { id: `tf-${n}`, path: `/p/tf-${n}.txt`, filename: 'f', size: 1 }
      }
      if (cmd === 'update_pasted_text') {
        return (args as { content: string }).content.length
      }
      return undefined
    })
  })

  it('names the image by path and label, never with an image marker', () => {
    const content = formatImageNotePrompt('/tmp/a.png', '17:29', ' too dark ')
    expect(content).toContain('/tmp/a.png')
    expect(content).toContain('17:29')
    expect(content).not.toContain('[Image attached:')
    expect(imageNoteText(content)).toBe('too dark')
  })

  it('reads a saved note back, and only from a note file', () => {
    for (const imagePath of ['/tmp/a, b (1).png', 'C:\\shots\\a.png']) {
      const content = formatImageNotePrompt(imagePath, '17:31 · agent', 'a\nb')
      expect(parseImageNote('image-note-1-ab.txt', content)).toEqual({
        imagePath,
        label: '17:31 · agent',
        note: 'a\nb',
      })
      expect(parseImageNote('paste-1-ab.txt', content)).toBeNull()
    }
    expect(parseImageNote('image-note-1-ab.txt', 'plain text')).toBeNull()
  })

  it('keeps one chip per image: add, update, then remove on empty', async () => {
    await Promise.all([
      setImageNoteInPrompt('s1', '/a.png', '17:29', 'first'),
      setImageNoteInPrompt('s1', '/a.png', '17:29', 'second'),
      setImageNoteInPrompt('s1', '/b.png', '17:31 · agent', 'other'),
    ])
    expect(chips()).toHaveLength(2)
    const a = chips().find(tf => tf.imageNote?.imagePath === '/a.png')
    expect(a?.imageNote).toEqual({ imagePath: '/a.png', label: '17:29' })
    expect(imageNoteText(a?.content ?? '')).toBe('second')

    await setImageNoteInPrompt('s1', '/a.png', '17:29', '  ')
    expect(chips().map(tf => tf.imageNote?.imagePath)).toEqual(['/b.png'])
    expect(mockInvoke).toHaveBeenCalledWith('delete_pasted_text', {
      path: a?.path,
      sessionId: 's1',
    })
  })
})
