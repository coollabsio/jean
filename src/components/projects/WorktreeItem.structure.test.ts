import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('WorktreeItem structure', () => {
  const source = readFileSync(
    'src/components/projects/WorktreeItem.tsx',
    'utf8'
  )

  it('shows the branch only on the detailed second line, not beside the name', () => {
    expect(source).not.toContain('displayBranch')
    const detailedLine = source.indexOf('{isDetailed && (')
    expect(detailedLine).toBeGreaterThan(-1)
    expect(source.indexOf('<GitBranch')).toBeGreaterThan(detailedLine)
  })
})
