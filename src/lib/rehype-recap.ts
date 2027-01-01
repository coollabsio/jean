import type { Element, Root, RootContent } from 'hast'

function text(node: RootContent): string {
  if (node.type === 'text') return node.value
  return node.type === 'element' ? node.children.map(text).join('') : ''
}

function elements(node: Root | Element): Element[] {
  const children: RootContent[] = node.children
  return children.filter(child => child.type === 'element')
}

function disclosure(title: string, children: Element[]): Element {
  return {
    type: 'element',
    tagName: 'details',
    properties: { className: 'mb-2' },
    children: [
      {
        type: 'element',
        tagName: 'summary',
        properties: {
          className:
            'cursor-pointer py-1 font-medium hover:text-foreground text-muted-foreground',
        },
        children: [{ type: 'text', value: title }],
      },
      ...children,
    ],
  }
}

interface Group {
  count: number
  tables: Element[]
}
const titles = ['Open', 'Fixed'] as const

/** Remove and return the title directly above a table: a heading or a bold line. */
function takeTitle(nodes: RootContent[]): Element[] {
  const index = nodes.map(node => text(node).trim() !== '').lastIndexOf(true)
  const node = nodes[index]
  if (node?.type !== 'element') return []
  const bold = elements(node)[0]
  const isTitle =
    /^h[3-6]$/.test(node.tagName) ||
    (node.tagName === 'p' &&
      bold?.tagName === 'strong' &&
      text(node).trim().replace(/:$/, '') ===
        text(bold).trim().replace(/:$/, ''))
  if (!isTitle) return []
  nodes.splice(index)
  return [node]
}

function groupFindings(
  table: Element,
  groups: Record<'Open' | 'Fixed', Group>,
  summary: RootContent[]
) {
  const [head, body] = elements(table)
  if (head?.tagName !== 'thead' || body?.tagName !== 'tbody') return false
  const header = elements(head)[0]
  if (!header) return false
  const labels = elements(header).map(cell => text(cell).trim())
  const status = labels.findIndex(label => /\bstatus\b/i.test(label))
  if (
    status < 0 &&
    !labels.some(label => /^(finding|issue|fix|risk)s?$/i.test(label))
  )
    return false

  const rows = elements(body)
  if (!rows.length) return false
  const indices = { Open: [] as number[], Fixed: [] as number[] }
  rows.forEach((row, index) => {
    const cell = elements(row)[status]
    const value = cell ? text(cell).trim() : ''
    const fixed =
      /^(?:✅\s*|✔️?\s*)?(?:fixed|done|resolved|completed?|implemented|closed)\b/i.test(
        value
      )
    indices[fixed ? 'Fixed' : 'Open'].push(index)
  })
  // The title goes with its table. Alone in the summary it has no meaning.
  const tableTitle = takeTitle(summary)
  for (const title of titles) {
    const subset = indices[title]
    if (!subset.length) continue
    groups[title].tables.push(...tableTitle)
    groups[title].count += subset.length
    if (subset.length === rows.length) {
      groups[title].tables.push(table)
      continue
    }
    // Keep source row numbers for pinning and separate checklist identities.
    const selected = new Set(subset)
    groups[title].tables.push({
      ...table,
      properties: { ...table.properties, recapRows: subset, recapGroup: title },
      children: [
        head,
        { ...body, children: rows.filter((_, i) => selected.has(i)) },
      ],
    })
  }
  return true
}

// Process only top-level blocks after sanitization. Keep questions, screenshots
// and subsequent sections outside the disclosures.
export function rehypeRecap(options?: { bodyOnly: boolean }) {
  return (tree: Root) => {
    const start = options?.bodyOnly
      ? -1
      : tree.children.findIndex(
          node =>
            node.type === 'element' &&
            node.tagName === 'h2' &&
            /^recap$/i.test(text(node).trim())
        )
    if (start < 0 && !options?.bodyOnly) return
    const groups = {
      Open: { count: 0, tables: [] },
      Fixed: { count: 0, tables: [] },
    }
    const summary: RootContent[] = []
    const tests: Element[] = []
    let end = start + 1
    let testing = false
    for (; end < tree.children.length; end++) {
      const node = tree.children[end]
      if (!node) break
      if (node.type === 'element') {
        if (/^h[12]$/.test(node.tagName)) break
        if (
          node.tagName === 'h3' &&
          /^how to test:?$/i.test(text(node).trim())
        ) {
          testing = true
          continue
        }
        if (testing) {
          if (
            /^h[3-6]$/.test(node.tagName) ||
            node.tagName === 'table' ||
            /Reply with (?:a number|one or more numbers)|\?\s*$/i.test(
              text(node)
            ) ||
            (node.tagName === 'pre' &&
              elements(node)[0]
                ?.properties.className?.toString()
                .includes('language-screenshots'))
          ) {
            testing = false
          } else {
            tests.push(node)
            if (node.tagName === 'ol' || node.tagName === 'ul') testing = false
            continue
          }
        }
        if (node.tagName === 'table' && groupFindings(node, groups, summary))
          continue
      }
      summary.push(node)
    }
    const sections: Element[] = []
    const addGroup = (title: 'Open' | 'Fixed') => {
      const { count, tables } = groups[title]
      if (count) sections.push(disclosure(`${title} issues (${count})`, tables))
    }
    addGroup('Fixed')
    if (tests.length) sections.push(disclosure('How to test', tests))
    addGroup('Open')
    tree.children.splice(start + 1, end - start - 1, ...sections, ...summary)
  }
}
