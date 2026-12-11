import { describe, expect, it } from 'vitest'
import { buildMagicColumns, isCustomMagicOption } from './magic-options'

describe('buildMagicColumns', () => {
  it('has no Custom section without custom commands', () => {
    const columns = buildMagicColumns(false)
    expect(columns.all.map(section => section.header)).not.toContain('Custom')
    expect(
      columns.all.some(section =>
        section.options.some(option => isCustomMagicOption(option.id))
      )
    ).toBe(false)
  })

  it('adds custom commands as the last section of the right column', () => {
    const columns = buildMagicColumns(false, [
      { id: 'lint', name: 'Lint', source: 'jean_json' },
      { id: 'docs', name: 'Docs' },
    ])
    const custom = columns.right.at(-1)
    expect(custom?.header).toBe('Custom')
    expect(columns.all.at(-1)).toBe(custom)
    expect(custom?.options).toMatchObject([
      { id: 'custom:lint', label: 'Lint', key: '1', source: 'jean_json' },
      { id: 'custom:docs', label: 'Docs', key: '2' },
    ])
  })

  it('gives digit keys to the first nine commands only', () => {
    const commands = Array.from({ length: 11 }, (_, i) => ({
      id: `c${i}`,
      name: `Command ${i}`,
    }))
    const keys = buildMagicColumns(true, commands)
      .right.at(-1)
      ?.options.map(option => option.key)
    expect(keys).toEqual(['1', '2', '3', '4', '5', '6', '7', '8', '9', '', ''])
  })
})
