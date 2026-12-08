import { useEffect } from 'react'
import { toast } from 'sonner'
import { isLocalBackend } from '@/lib/environment'
import { isClippingFilename } from '@/lib/macos-clipping'
import { useChatStore } from '@/store/chat-store'
import {
  classifyAttachmentFile,
  isTextFilename,
  type AttachmentFileKind,
} from '@/components/chat/attachment-processing'
import {
  processDroppedImage,
  processDroppedSvg,
  processDroppedText,
} from '@/components/chat/hooks/useDragAndDropImages'
import { writePathsToTerminal } from '@/components/chat/hooks/useTerminalImageDrop'

interface LinuxFileDropPayload {
  paths: string[]
  /** Drop position in CSS pixels, like a DOM event's clientX/clientY */
  x: number
  y: number
}

/** Classify a dropped path by extension (reusing the chat attachment rules). */
function classifyPath(path: string): AttachmentFileKind {
  return classifyAttachmentFile({ name: path, type: '' })
}

interface DropTarget {
  terminalId: string | null
  sessionId: string | null
}

/** Resolve what is under the drop point: a terminal and/or a chat session. */
function dropTargetAtPoint(x: number, y: number): DropTarget {
  const el = document.elementFromPoint(x, y)
  return {
    terminalId:
      el?.closest('[data-terminal-id]')?.getAttribute('data-terminal-id') ??
      null,
    sessionId:
      el
        ?.closest('[data-chat-session-id]')
        ?.getAttribute('data-chat-session-id') ?? null,
  }
}

/** Active chat session from the store (fallback when the drop point has none). */
function activeSessionId(): string | undefined {
  const { activeWorktreeId, activeSessionIds } = useChatStore.getState()
  return activeWorktreeId ? activeSessionIds[activeWorktreeId] : undefined
}

/** Attach dropped images to a chat session. */
function routeToChat(paths: string[], sessionId: string | undefined): void {
  if (!sessionId) {
    toast.error('No active session', {
      description: 'Open a session to attach a dropped image',
    })
    return
  }

  for (const path of paths) {
    const kind = classifyPath(path)
    if (kind === 'raster') {
      processDroppedImage(path, sessionId)
    } else if (path.toLowerCase().endsWith('.svg')) {
      processDroppedSvg(path, sessionId)
    } else if (isTextFilename(path) || isClippingFilename(path)) {
      processDroppedText(path, sessionId)
    } else {
      const filename = path.split(/[/\\]/).pop() ?? path
      useChatStore.getState().addPendingFile(sessionId, {
        id: `file-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        relativePath: path,
        extension: filename.split('.').pop()?.toLowerCase() ?? '',
        isDirectory: false,
      })
    }
  }
}

/**
 * Handle OS file drops on Linux/WebKitGTK.
 *
 * WebKitGTK gives the page a file drop without File objects, so the Go side
 * (internal/desktop/window/file_drop_linux.go) takes the drop from GTK, which
 * also stops the page navigating to the file, and emits `linux-file-drop` with
 * the file paths + drop position. Only Linux emits it. Here we route by
 * position: a drop over a terminal writes the path into its pty; anywhere else
 * attaches the image to the active chat session.
 */
export function useLinuxFileDrop(): void {
  useEffect(() => {
    if (!isLocalBackend()) return

    let unlisten: (() => void) | null = null
    let cancelled = false

    import('@/lib/native-bridge').then(({ nativeListen }) => {
      nativeListen<LinuxFileDropPayload>('linux-file-drop', event => {
        const { paths, x, y } = event.payload
        if (!paths || paths.length === 0) return

        const { terminalId, sessionId } = dropTargetAtPoint(x, y)
        if (terminalId) {
          writePathsToTerminal(terminalId, paths)
        } else {
          routeToChat(paths, sessionId ?? activeSessionId())
        }
      }).then(fn => {
        if (cancelled) fn()
        else unlisten = fn
      })
    })

    return () => {
      cancelled = true
      unlisten?.()
    }
  }, [])
}
