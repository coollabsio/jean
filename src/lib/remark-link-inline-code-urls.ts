import { getFileCategory } from './link-icon'
import type { MdastNode } from './remark-fix-interrupted-lists'

const WEB_URL = /^https?:\/\/\S+$/i

/**
 * Link web URLs and media paths in inline code. GFM skips code spans.
 * Code that is already inside a link is left alone (no nested anchors).
 */
export function linkInlineCodeUrls(node: MdastNode): void {
  if (node.type === 'link' || !node.children) return
  node.children = node.children.map(child => {
    const url = typeof child.value === 'string' ? child.value.trim() : ''
    if (child.type === 'inlineCode' && WEB_URL.test(url)) {
      return { type: 'link', url, title: null, children: [child] }
    }
    if (
      child.type === 'inlineCode' &&
      url &&
      !/\s|^[a-z][a-z\d+.-]*:/i.test(url)
    ) {
      const kind = getFileCategory(url)
      if (kind === 'audio' || kind === 'video') {
        return { type: 'link', url, title: null, children: [child] }
      }
    }
    linkInlineCodeUrls(child)
    return child
  })
}

export function remarkLinkInlineCodeUrls() {
  return (tree: MdastNode) => linkInlineCodeUrls(tree)
}
