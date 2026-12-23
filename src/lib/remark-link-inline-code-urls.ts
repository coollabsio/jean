import { parseMediaLink } from './media-link'
import type { MdastNode } from './remark-fix-interrupted-lists'

const WEB_URL = /^https?:\/\/\S+$/i

/**
 * Link web URLs and media paths in inline code. GFM skips code spans.
 * Code that is already inside a link is left alone (no nested anchors).
 */
export function linkInlineCodeUrls(node: MdastNode): void {
  if (node.type === 'link' || !node.children) return
  node.children = node.children.map(child => {
    // Normalize only media destinations before the sanitizer removes unknown schemes.
    if (
      (child.type === 'link' || child.type === 'image') &&
      typeof child.url === 'string'
    ) {
      const media = parseMediaLink(child.url)
      if (media) {
        if (child.type === 'image')
          return {
            type: 'link',
            url: media.href,
            title: null,
            children: [{ type: 'text', value: child.alt || media.href }],
          }
        child.url = media.href
      }
    }
    const url = typeof child.value === 'string' ? child.value.trim() : ''
    if (child.type === 'inlineCode' && WEB_URL.test(url)) {
      return { type: 'link', url, title: null, children: [child] }
    }
    if (child.type === 'inlineCode' && url && !/\s/.test(url)) {
      const media = parseMediaLink(url)
      if (media)
        return { type: 'link', url: media.href, title: null, children: [child] }
    }
    linkInlineCodeUrls(child)
    return child
  })
}

export function remarkLinkInlineCodeUrls() {
  return (tree: MdastNode) => linkInlineCodeUrls(tree)
}
