import { useEffect, useState } from 'react'
import { invoke } from '@/lib/transport'
import { toast } from 'sonner'
import { useChatStore } from '@/store/chat-store'
import type { SaveImageResponse, SaveTextResponse } from '@/types/chat'
import { MAX_IMAGE_SIZE } from '../image-constants'
import { nativeInvoke } from '@/lib/native-bridge'
import { isClippingFilename, readClipping } from '@/lib/macos-clipping'
import { dragHasFiles } from '@/lib/drag-drop-utils'
import { processAttachmentFiles } from '../attachment-processing'

/** Tracks image paths currently being processed to prevent duplicates */
const processingPaths = new Set<string>()

/** Read a local file's bytes through the desktop shell. */
async function readLocalFile(path: string): Promise<Uint8Array> {
  const base64 = await nativeInvoke<string>('fs_read_file_base64', { path })
  return Uint8Array.from(atob(base64), char => char.charCodeAt(0))
}

const readLocalTextFile = async (path: string): Promise<string> =>
  new TextDecoder().decode(await readLocalFile(path))

interface UseDragAndDropImagesOptions {
  /** Whether drag-and-drop is disabled */
  disabled?: boolean
}

interface UseDragAndDropImagesResult {
  /** Whether files are currently being dragged over the window */
  isDragging: boolean
}

/**
 * Hook to handle drag-and-drop of image files.
 *
 * Reads the browser's DataTransfer.files and saves them through the same
 * pasted-image path, in the desktop window too: MyGo hands file drops to the
 * page's own drop listeners.
 */
export function useDragAndDropImages(
  sessionId: string | undefined,
  options?: UseDragAndDropImagesOptions
): UseDragAndDropImagesResult {
  const [isDragging, setIsDragging] = useState(false)

  useEffect(() => {
    if (options?.disabled) return

    let browserLastDropTime = 0

    const hasFiles = (event: DragEvent) => dragHasFiles(event.dataTransfer)

    const handleBrowserDragEnter = (event: DragEvent) => {
      if (!hasFiles(event)) return
      setIsDragging(true)
    }

    const handleBrowserDragOver = (event: DragEvent) => {
      if (!hasFiles(event)) return
      event.preventDefault()
      setIsDragging(true)
    }

    const handleBrowserDrop = (event: DragEvent) => {
      if (!hasFiles(event)) return
      event.preventDefault()
      setIsDragging(false)

      const now = Date.now()
      if (now - browserLastDropTime < 500) return
      browserLastDropTime = now

      if (!sessionId) {
        toast.error('No active session')
        return
      }

      const files = event.dataTransfer?.files
      if (!files || files.length === 0) return
      processAttachmentFiles(files, sessionId)
    }

    const handleBrowserDragLeave = (event: DragEvent) => {
      if (!hasFiles(event)) return
      if (event.relatedTarget != null) return
      setIsDragging(false)
    }

    window.addEventListener('dragenter', handleBrowserDragEnter)
    window.addEventListener('dragover', handleBrowserDragOver)
    window.addEventListener('drop', handleBrowserDrop)
    window.addEventListener('dragleave', handleBrowserDragLeave)

    return () => {
      window.removeEventListener('dragenter', handleBrowserDragEnter)
      window.removeEventListener('dragover', handleBrowserDragOver)
      window.removeEventListener('drop', handleBrowserDrop)
      window.removeEventListener('dragleave', handleBrowserDragLeave)
    }
  }, [sessionId, options?.disabled])

  return { isDragging }
}

/**
 * Process a dropped SVG file by reading its text content and saving as a text file.
 */
export async function processDroppedSvg(
  sourcePath: string,
  sessionId: string
): Promise<void> {
  // Guard against duplicate processing of the same file
  if (processingPaths.has(sourcePath)) return
  processingPaths.add(sourcePath)

  try {
    const svgText = await readLocalTextFile(sourcePath)

    const result = await invoke<SaveTextResponse>('save_pasted_text', {
      content: svgText,
      sessionId,
    })

    const { addPendingTextFile } = useChatStore.getState()
    addPendingTextFile(sessionId, {
      id: result.id,
      path: result.path,
      filename: sourcePath.split('/').pop() ?? result.filename,
      size: result.size,
      content: svgText,
    })
  } catch (error) {
    console.error('Failed to save dropped SVG:', error)
    toast.error('Failed to save SVG', {
      description: String(error),
    })
  } finally {
    processingPaths.delete(sourcePath)
  }
}

/** Read a dropped text file so it gets the same preview as pasted text. */
export async function processDroppedText(
  sourcePath: string,
  sessionId: string
): Promise<void> {
  if (processingPaths.has(sourcePath)) return
  processingPaths.add(sourcePath)

  try {
    const content = isClippingFilename(sourcePath)
      ? readClipping(await readLocalFile(sourcePath))
      : await readLocalTextFile(sourcePath)
    if (content === undefined) {
      throw new Error('This clipping has no text Jean can read')
    }
    const filename = sourcePath.split(/[/\\]/).pop() ?? 'attachment.txt'
    const result = await invoke<SaveTextResponse>('save_pasted_text', {
      content,
      filename,
      sessionId,
    })
    useChatStore.getState().addPendingTextFile(sessionId, {
      ...result,
      filename,
      content,
    })
  } catch (error) {
    console.error('Failed to save dropped text file:', error)
    toast.error('Failed to save text file', { description: String(error) })
  } finally {
    processingPaths.delete(sourcePath)
  }
}

/**
 * Process a dropped image file by saving it through the backend and adding to pending images.
 */
export async function processDroppedImage(
  sourcePath: string,
  sessionId: string
): Promise<void> {
  // Guard against duplicate processing of the same file
  if (processingPaths.has(sourcePath)) return
  processingPaths.add(sourcePath)

  // Add loading placeholder immediately
  const placeholderId = `loading-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`
  const { addPendingImage, updatePendingImage, removePendingImage } =
    useChatStore.getState()
  addPendingImage(sessionId, {
    id: placeholderId,
    path: '',
    filename: 'Processing...',
    loading: true,
  })

  try {
    const result = await invoke<SaveImageResponse>('save_dropped_image', {
      sourcePath,
      sessionId,
    })

    updatePendingImage(sessionId, placeholderId, {
      id: result.id,
      path: result.path,
      filename: result.filename,
      loading: false,
    })
  } catch (error) {
    console.error('Failed to save dropped image:', error)
    removePendingImage(sessionId, placeholderId)

    // Parse error message for user-friendly display
    const errorStr = String(error)
    if (errorStr.includes('too large')) {
      toast.error('Image too large', {
        description: `Maximum size: ${MAX_IMAGE_SIZE / 1024 / 1024}MB`,
      })
    } else if (errorStr.includes('Invalid image type')) {
      toast.error('Unsupported image type', {
        description: 'Accepted types: PNG, JPEG, GIF, WebP',
      })
    } else {
      toast.error('Failed to save image', {
        description: errorStr,
      })
    }
  } finally {
    processingPaths.delete(sourcePath)
  }
}
