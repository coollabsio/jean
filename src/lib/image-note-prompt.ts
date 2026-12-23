import { toast } from 'sonner'
import { invoke } from '@/lib/transport'
import { useChatStore } from '@/store/chat-store'
import type { PendingTextFile, SaveTextResponse } from '@/types/chat'

/**
 * Chip content for a note about an image the chat already holds. It names the
 * path in plain text: an `[Image attached: ...]` marker would make some
 * backends upload the image again.
 */
export function formatImageNotePrompt(
  imagePath: string,
  label: string,
  note: string
): string {
  return `Note about an image earlier in this chat (${label}, ${imagePath}):\n${note.trim()}\n`
}

/** The note text of a chip made by `formatImageNotePrompt`. */
export function imageNoteText(content: string): string {
  const start = content.indexOf('\n')
  return start < 0 ? '' : content.slice(start + 1).trim()
}

/** The note chip of one image in a session composer, if there is one. */
export function findImageNoteChip(
  textFiles: PendingTextFile[] | undefined,
  imagePath: string
): PendingTextFile | undefined {
  return textFiles?.find(tf => tf.imageNote?.imagePath === imagePath)
}

// One operation chain per image, so fast submits cannot create two chips.
const chains = new Map<string, Promise<void>>()

async function applyNote(
  sessionId: string,
  imagePath: string,
  label: string,
  note: string
): Promise<void> {
  const existing = findImageNoteChip(
    useChatStore.getState().pendingTextFiles[sessionId],
    imagePath
  )
  if (!note.trim()) {
    if (!existing) return
    useChatStore.getState().removePendingTextFile(sessionId, existing.id)
    await invoke('delete_pasted_text', { path: existing.path, sessionId })
    return
  }

  if (existing) {
    const content = formatImageNotePrompt(
      imagePath,
      existing.imageNote?.label ?? label,
      note
    )
    if (content === existing.content) return
    const size = await invoke<number>('update_pasted_text', {
      path: existing.path,
      content,
      sessionId,
    })
    useChatStore
      .getState()
      .updatePendingTextFile(sessionId, existing.id, content, size)
    return
  }

  const content = formatImageNotePrompt(imagePath, label, note)
  const result = await invoke<SaveTextResponse>('save_pasted_text', {
    content,
    filename: 'image-note',
    sessionId,
  })
  useChatStore.getState().addPendingTextFile(sessionId, {
    ...result,
    content,
    imageNote: { imagePath, label },
  })
}

/**
 * Add or update the note chip of one image in the session composer. An empty
 * note removes the chip.
 */
export function setImageNoteInPrompt(
  sessionId: string,
  imagePath: string,
  label: string,
  note: string
): Promise<void> {
  const chainKey = `${sessionId}:${imagePath}`
  const next = (chains.get(chainKey) ?? Promise.resolve())
    .then(() => applyNote(sessionId, imagePath, label, note))
    .catch(error => {
      toast.error('Failed to update the image note', {
        description: String(error),
      })
    })
  chains.set(chainKey, next)
  void next.finally(() => {
    if (chains.get(chainKey) === next) chains.delete(chainKey)
  })
  return next
}
