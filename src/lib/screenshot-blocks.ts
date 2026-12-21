/**
 * Image paths of a ```screenshots fenced block: one path or URL per line.
 * Tolerates list markers, backticks, and markdown image syntax.
 */
export function parseScreenshotPaths(source: string): string[] {
  return source
    .split('\n')
    .map(line =>
      line
        .trim()
        .replace(/^[-*]\s+/, '')
        .replace(/^!\[[^\]]*\]\((.*)\)$/, '$1')
        .replace(/^`(.*)`$/, '$1')
        .trim()
        .replace(/^sandbox:(?=\/[^/\\])/i, '')
    )
    .filter(Boolean)
}

const SCREENSHOTS_BLOCK_RE =
  /^ {0,3}(`{3,}|~{3,})[ \t]*screenshots[ \t]*\n([\s\S]*?)^ {0,3}\1[ \t]*$\n?/gm

/**
 * Removes every ```screenshots block from markdown and returns their paths,
 * so a message can show all its screenshots in one gallery at the bottom.
 */
export function extractScreenshotBlocks(markdown: string): {
  text: string
  paths: string[]
} {
  const paths: string[] = []
  const text = markdown.replace(SCREENSHOTS_BLOCK_RE, (_, _fence, body) => {
    paths.push(...parseScreenshotPaths(body))
    return ''
  })
  return { text, paths }
}
