import { getFileCategory } from './link-icon'

function decodePath(path: string) {
  try {
    return decodeURIComponent(path)
  } catch {
    return path
  }
}

export function parseMediaLink(href: string) {
  // Generated files use sandbox:/absolute/path. Never convert an authority to a web URL.
  href = href.replace(/^sandbox:(?=\/[^/\\])/i, '')
  const web = /^(https?:)?\/\//i.test(href)
  if (!web && /^[a-z][a-z\d+.-]*:/i.test(href) && !/^[a-z]:[\\/]/i.test(href))
    return null
  let path = href.split(/[?#]/, 1)[0] ?? ''
  if (web) {
    try {
      const url = new URL(href.startsWith('//') ? 'https:' + href : href)
      if (url.username || url.password) return null
      path = url.pathname
      href = url.href
    } catch {
      return null
    }
  }
  path = decodePath(path)
  const kind = getFileCategory(path)
  if (kind !== 'video' && kind !== 'audio') return null
  return { kind, web, path, href } as const
}
