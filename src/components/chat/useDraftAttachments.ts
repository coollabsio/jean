import { useCallback, useEffect, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { serverResourceKey } from '@/lib/server-resource'
import { generateId } from '@/lib/uuid'
import { useChatStore } from '@/store/chat-store'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { processAttachmentFiles } from './attachment-processing'

function clearAttachments(key: string) {
  const store = useChatStore.getState()
  store.clearPendingImages(key)
  store.clearPendingFiles(key)
  store.clearPendingTextFiles(key)
}

/**
 * Attachments of the new-worktree draft, before it has a session. They live
 * in the chat store under a draft key that names the target server, so the
 * save commands run on the server that will read the files. Switching the
 * server, starting, or leaving the draft drops them.
 */
export function useDraftAttachments(serverId: string) {
  const [draftId] = useState(() => `draft-${generateId()}`)
  const key =
    serverId === LOCAL_SERVER_ID
      ? draftId
      : serverResourceKey({ serverId, resourceId: draftId })

  useEffect(() => () => clearAttachments(key), [key])

  const { images, files, textFiles } = useChatStore(
    useShallow(state => ({
      images: state.pendingImages[key],
      files: state.pendingFiles[key],
      textFiles: state.pendingTextFiles[key],
    }))
  )

  const attach = useCallback(
    (picked: Iterable<File>) => processAttachmentFiles(picked, key),
    [key]
  )
  const clear = useCallback(() => clearAttachments(key), [key])

  return {
    key,
    images: images ?? EMPTY,
    files: files ?? EMPTY,
    textFiles: textFiles ?? EMPTY,
    attach,
    clear,
  }
}

const EMPTY: never[] = []
