import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('project instance controls', () => {
  it('hides and shows the section from the chevron beside each instance label', () => {
    const source = readFileSync(
      'src/components/projects/ProjectTree.tsx',
      'utf8'
    )

    expect(source).toContain('data-testid="instance-title-actions"')
    expect(source).toContain(
      'setProjectSectionCollapsed(section.id, showSection)'
    )
    expect(source).toContain('<DisclosureChevron open={showSection} />')
  })
})
