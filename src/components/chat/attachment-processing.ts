import { toast } from 'sonner'
import { invoke, savePastedFile } from '@/lib/transport'
import { fileToBase64 } from '@/lib/file-base64'
import { isClippingFilename, readClipping } from '@/lib/macos-clipping'
import { useChatStore } from '@/store/chat-store'
import type {
  SaveFileResponse,
  SaveImageResponse,
  SaveTextResponse,
} from '@/types/chat'
import {
  ALLOWED_IMAGE_EXTENSIONS,
  ALLOWED_IMAGE_TYPES,
  getImageMimeTypeFromFilename,
  MAX_FILE_SIZE,
  MAX_IMAGE_SIZE,
  MAX_TEXT_SIZE,
  SVG_MIME_TYPE,
} from './image-constants'

function createPlaceholderId(prefix: string): string {
  return `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`
}

function getExtension(filename: string): string {
  return filename.split('.').pop()?.toLowerCase() ?? ''
}

export type AttachmentFileKind = 'raster' | 'text' | 'file'

const TEXT_EXTENSIONS = new Set([
  'txt',
  'md',
  'markdown',
  'csv',
  'tsv',
  'json',
  'jsonl',
  'xml',
  'yaml',
  'yml',
  'toml',
  'ini',
  'conf',
  'log',
  'html',
  'htm',
  'css',
  'scss',
  'less',
  'js',
  'jsx',
  'ts',
  'tsx',
  'mjs',
  'cjs',
  'py',
  'rb',
  'rs',
  'go',
  'java',
  'kt',
  'kts',
  'c',
  'h',
  'cc',
  'cpp',
  'hpp',
  'cs',
  'php',
  'sh',
  'bash',
  'zsh',
  'fish',
  'sql',
  'graphql',
  'gql',
  'vue',
  'svelte',
  'astro',
  'env',
  'gitignore',
  'dockerfile',
  'svg',
])

export function isTextFilename(filename: string): boolean {
  const extension = getExtension(filename)
  return (
    TEXT_EXTENSIONS.has(extension) ||
    TEXT_EXTENSIONS.has(filename.toLowerCase())
  )
}

export function classifyAttachmentFile(
  file: Pick<File, 'name' | 'type'>
): AttachmentFileKind {
  const mimeType = file.type.toLowerCase()
  const extension = getExtension(file.name)

  if (
    mimeType === SVG_MIME_TYPE ||
    mimeType.startsWith('text/') ||
    mimeType === 'application/json' ||
    mimeType.endsWith('+json') ||
    mimeType.endsWith('+xml') ||
    isTextFilename(file.name)
  ) {
    return 'text'
  }
  if (
    ALLOWED_IMAGE_TYPES.includes(
      mimeType as (typeof ALLOWED_IMAGE_TYPES)[number]
    ) ||
    ALLOWED_IMAGE_EXTENSIONS.includes(extension)
  ) {
    return 'raster'
  }

  return 'file'
}

export async function processAttachmentFile(
  file: File,
  sessionId: string
): Promise<void> {
  // A macOS clipping attaches as the text inside it.
  let clippingText: string | undefined
  if (isClippingFilename(file.name)) {
    clippingText = readClipping(new Uint8Array(await file.arrayBuffer()))
    if (clippingText === undefined) {
      toast.error('Failed to save text file', {
        description: 'This clipping has no text Jean can read',
      })
      return
    }
  }
  const kind =
    clippingText === undefined ? classifyAttachmentFile(file) : 'text'

  if (kind === 'text') {
    if (file.size > MAX_TEXT_SIZE) {
      toast.error('Text file too large', {
        description: 'Maximum size is 10MB',
      })
      return
    }

    try {
      const text = clippingText ?? (await file.text())
      const result = await invoke<SaveTextResponse>('save_pasted_text', {
        content: text,
        filename: file.name,
        sessionId,
      })

      useChatStore.getState().addPendingTextFile(sessionId, {
        id: result.id,
        path: result.path,
        filename: file.name || result.filename,
        size: result.size,
        content: text,
      })
    } catch (error) {
      console.error('Failed to save text file:', error)
      toast.error('Failed to save text file', {
        description: String(error),
      })
    }

    return
  }

  if (kind === 'file') {
    if (file.size > MAX_FILE_SIZE) {
      toast.error('File too large', { description: 'Maximum size is 1 GiB' })
      return
    }
    try {
      const result = await savePastedFile<SaveFileResponse>(file, sessionId)
      useChatStore.getState().addPendingFile(sessionId, {
        id: result.id,
        relativePath: result.path,
        extension: getExtension(result.filename),
        isDirectory: false,
        attached: true,
      })
    } catch (error) {
      console.error('Failed to save file:', error)
      toast.error('Failed to save file', { description: String(error) })
    }
    return
  }

  if (file.size > MAX_IMAGE_SIZE) {
    toast.error('Image too large', {
      description: 'Maximum size is 10MB',
    })
    return
  }

  const mimeType = file.type || getImageMimeTypeFromFilename(file.name)
  if (!mimeType) {
    toast.error('Unsupported image type', {
      description: 'Allowed types: PNG, JPEG, GIF, WebP, SVG',
    })
    return
  }

  const placeholderId = createPlaceholderId('loading')
  const { addPendingImage, updatePendingImage, removePendingImage } =
    useChatStore.getState()

  addPendingImage(sessionId, {
    id: placeholderId,
    path: '',
    filename: 'Processing...',
    loading: true,
  })

  try {
    const base64Data = await fileToBase64(file)

    const result = await invoke<SaveImageResponse>('save_pasted_image', {
      data: base64Data,
      mimeType,
      sessionId,
    })

    updatePendingImage(sessionId, placeholderId, {
      id: result.id,
      path: result.path,
      filename: result.filename,
      loading: false,
    })
  } catch (error) {
    console.error('Failed to save image:', error)
    removePendingImage(sessionId, placeholderId)
    toast.error('Failed to save image', {
      description: String(error),
    })
  }
}

export async function processAttachmentFiles(
  files: Iterable<File>,
  sessionId: string
): Promise<void> {
  // Independent per-file I/O; run in parallel.
  await Promise.all(
    Array.from(files, file => processAttachmentFile(file, sessionId))
  )
}

/**
 * Save an image (or SVG) file to disk and return its absolute path, WITHOUT
 * attaching it to any chat session. Used when a file is dropped onto a terminal
 * so the saved path can be written into the pty. Returns null (and surfaces a
 * toast) when the file is unsupported, too large, or fails to save.
 */
export async function saveImageFileToDisk(
  file: File,
  terminalId: string
): Promise<string | null> {
  const kind = classifyAttachmentFile(file)

  const isSvg =
    file.type.toLowerCase() === SVG_MIME_TYPE ||
    getExtension(file.name) === 'svg'
  if (kind === 'file' || (kind === 'text' && !isSvg)) {
    toast.error('Unsupported image type', {
      description: 'Allowed types: PNG, JPEG, GIF, WebP, SVG',
    })
    return null
  }

  try {
    if (isSvg) {
      if (file.size > MAX_TEXT_SIZE) {
        toast.error('SVG too large', { description: 'Maximum size is 10MB' })
        return null
      }
      const svgText = await file.text()
      const result = await invoke<SaveTextResponse>('save_pasted_text', {
        content: svgText,
        terminalId,
      })
      return result.path
    }

    if (file.size > MAX_IMAGE_SIZE) {
      toast.error('Image too large', { description: 'Maximum size is 10MB' })
      return null
    }

    const mimeType = file.type || getImageMimeTypeFromFilename(file.name)
    if (!mimeType) {
      toast.error('Unsupported image type', {
        description: 'Allowed types: PNG, JPEG, GIF, WebP, SVG',
      })
      return null
    }

    const base64Data = await fileToBase64(file)
    const result = await invoke<SaveImageResponse>('save_pasted_image', {
      data: base64Data,
      mimeType,
      terminalId,
    })
    return result.path
  } catch (error) {
    console.error('Failed to save dropped image:', error)
    toast.error('Failed to save image', { description: String(error) })
    return null
  }
}
