import { getExtension } from '@/lib/file-colors'

export type FileIconCategory =
  | 'code'
  | 'shell'
  | 'config'
  | 'data'
  | 'text'
  | 'pdf'
  | 'image'
  | 'video'
  | 'audio'
  | 'archive'
  | 'lock'
  | 'file'

export type LinkIconKind =
  | { type: 'web' }
  | { type: 'file'; category: FileIconCategory }

const CATEGORY_EXTENSIONS: Record<Exclude<FileIconCategory, 'file'>, string> = {
  code: 'ts tsx mts cts js jsx mjs cjs go rs py rb php java kt kts swift c h cc cpp hpp cs m mm scala dart lua ex exs erl hs clj zig vue svelte astro html htm css scss sass less graphql gql proto sol',
  shell: 'sh bash zsh fish ps1 bat cmd',
  config:
    'json jsonc json5 yaml yml toml ini conf cfg env xml plist properties',
  data: 'csv tsv sql db sqlite parquet jsonl ndjson',
  text: 'md mdx markdown txt rst adoc log doc docx rtf odt',
  pdf: 'pdf',
  image: 'png jpg jpeg gif webp svg ico bmp avif heic tiff',
  video: 'mp4 mov webm mkv avi m4v ogv',
  audio: 'mp3 wav ogg flac m4a aac opus oga weba',
  archive: 'zip tar gz tgz bz2 xz zst 7z rar jar dmg deb rpm',
  lock: 'lock lockb',
}

const CATEGORY_BY_EXTENSION = new Map<string, FileIconCategory>(
  Object.entries(CATEGORY_EXTENSIONS).flatMap(([category, extensions]) =>
    extensions
      .split(' ')
      .map(ext => [ext, category as FileIconCategory] as const)
  )
)

/**
 * Pick the icon shown before a markdown link.
 * - Web links: a globe. No favicon is fetched, so showing a reply never
 *   contacts the linked site.
 * - Relative or absolute file paths: an icon for the file type.
 * - Anchors and other schemes (`mailto:`, `#fn-1`): no icon.
 */
export function getLinkIcon(href: string | undefined): LinkIconKind | null {
  if (!href || href.startsWith('#')) return null
  if (/^https?:\/\//i.test(href)) return { type: 'web' }

  if (/^[a-z][a-z\d+.-]*:/i.test(href) && !/^[a-z]:[\\/]/i.test(href)) {
    return null
  }

  let path = href
  try {
    path = decodeURIComponent(href)
  } catch {
    // Malformed percent-escape: classify the raw href
  }
  path = path
    .replace(/[?#].*$/, '')
    .replace(/:\d+(?::\d+)?$/, '')
    .replace(/[\\/]+$/, '')
  if (!path) return null

  return {
    type: 'file',
    category: getFileCategory(path),
  }
}

export function getFileCategory(path: string): FileIconCategory {
  return CATEGORY_BY_EXTENSION.get(getExtension(path)) ?? 'file'
}
