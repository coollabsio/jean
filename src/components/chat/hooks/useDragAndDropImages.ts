import { useEffect, useState } from 'react'
import { invoke } from '@/lib/transport'
import { toast } from 'sonner'
import { useChatStore } from '@/store/chat-store'
import type { SaveImageResponse, SaveTextResponse } from '@/types/chat'
import {
  ALLOWED_IMAGE_EXTENSIONS,
  MAX_IMAGE_SIZE,
  SVG_EXTENSION,
} from '../image-constants'
import { isLocalBackend } from '@/lib/environment'
import { isClippingFilename, readClipping } from '@/lib/macos-clipping'
import { dragHasFiles } from '@/lib/drag-drop-utils'
import {
  isTextFilename,
  processAttachmentFiles,
} from '../attachment-processing'

/** Tracks image paths currently being processed to prevent duplicates */
const processingPaths = new Set<string>()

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
 * In Tauri, native onDragDropEvent provides direct file paths when enabled.
 * When Tauri native drag/drop is disabled (required for native browser DnD
 * libraries like Pragmatic drag and drop), this falls back to browser
 * DataTransfer.files and saves files through the same pasted-image path.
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

  useEffect(() => {
    if (options?.disabled || !isLocalBackend()) return

    let cancelled = false
    let unlisten: (() => void) | null = null

    const setup = async () => {
      const { getCurrentWindow } = await import('@tauri-apps/api/window')
      const appWindow = getCurrentWindow()

      let lastDropTime = 0
      const unlistenFn = await appWindow.onDragDropEvent(event => {
        if (event.payload.type === 'enter') {
          // Files entered the window
          setIsDragging(true)
        } else if (event.payload.type === 'over') {
          // Files are hovering - keep drag state active
          // Note: 'over' event only has position, not paths
        } else if (event.payload.type === 'drop') {
          // Files dropped
          setIsDragging(false)

          // Guard against duplicate drop events (macOS can fire twice)
          const now = Date.now()
          if (now - lastDropTime < 500) return
          lastDropTime = now

          if (!sessionId) {
            toast.error('No active session')
            return
          }

          const paths = [...new Set(event.payload.paths)]
          const imagePaths: string[] = []
          const svgPaths: string[] = []
          const textPaths: string[] = []
          const filePaths: string[] = []
          for (const path of paths) {
            const ext = path.split('.').pop()?.toLowerCase() ?? ''
            if (ALLOWED_IMAGE_EXTENSIONS.includes(ext)) imagePaths.push(path)
            else if (ext === SVG_EXTENSION) svgPaths.push(path)
            else if (isTextFilename(path) || isClippingFilename(path))
              textPaths.push(path)
            else filePaths.push(path)
          }

          // Process raster images
          for (const sourcePath of imagePaths) {
            processDroppedImage(sourcePath, sessionId)
          }

          // Process SVGs as text files
          for (const sourcePath of svgPaths) {
            processDroppedSvg(sourcePath, sessionId)
          }

          for (const sourcePath of textPaths) {
            processDroppedText(sourcePath, sessionId)
          }

          const { addPendingFile } = useChatStore.getState()
          for (const sourcePath of filePaths) {
            const filename = sourcePath.split(/[/\\]/).pop() ?? sourcePath
            addPendingFile(sessionId, {
              id: `file-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
              relativePath: sourcePath,
              extension: filename.split('.').pop()?.toLowerCase() ?? '',
              isDirectory: false,
            })
          }
        } else if (event.payload.type === 'leave') {
          // Files left the window
          setIsDragging(false)
        }
      })

      if (!cancelled) {
        unlisten = unlistenFn
      } else {
        unlistenFn()
      }
    }

    setup()

    return () => {
      cancelled = true
      unlisten?.()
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
    const { readTextFile } = await import('@tauri-apps/plugin-fs')
    const svgText = await readTextFile(sourcePath)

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
    const { readFile, readTextFile } = await import('@tauri-apps/plugin-fs')
    const content = isClippingFilename(sourcePath)
      ? readClipping(await readFile(sourcePath))
      : await readTextFile(sourcePath)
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
 * Process a dropped image file by saving it via Tauri and adding to pending images.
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
