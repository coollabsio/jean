import { describe, expect, it } from 'vitest'
import { matchModelMentions, modelsRankFirst } from './model-mention'

const sections = [
  {
    backend: 'claude' as const,
    options: [
      { value: 'claude-opus-5-6', label: 'Claude Opus 5.6' },
      { value: 'claude-haiku-5-5', label: 'Claude Haiku 5.5' },
    ],
  },
  {
    backend: 'codex' as const,
    options: [{ value: 'gpt-6-sol', label: 'GPT 6 Sol' }],
  },
  {
    backend: 'copilot' as const,
    options: [{ value: 'copilot/gpt-6', label: 'GPT 6' }],
  },
  {
    backend: 'opencode' as const,
    options: [{ value: 'opencode/my model', label: 'Opus with a space' }],
  },
]
const values = (query: string) =>
  matchModelMentions(sections, query).map(model => model.value)

describe('matchModelMentions', () => {
  it('matches the start of a word in the id or label', () => {
    expect(values('Opus')).toEqual(['claude-opus-5-6'])
    expect(values('claude-h')).toEqual(['claude-haiku-5-5'])
    expect(values('pus')).toEqual([])
  })

  it('leaves out backends that delegate_task does not accept', () => {
    expect(values('gpt')).toEqual(['gpt-6-sol'])
  })

  it('names the backend when the model id does not', () => {
    const options = [
      { value: 'anthropic/claude-sonnet-4-6', label: 'Claude Sonnet 4.6' },
      { value: 'opencode/claude-sonnet-5', label: 'Claude Sonnet 5' },
    ]
    const match = (query: string) =>
      matchModelMentions([{ backend: 'opencode', options }], query)
    const prefixed = {
      backend: 'opencode',
      value: 'opencode:anthropic/claude-sonnet-4-6',
      label: 'Claude Sonnet 4.6',
    }

    expect(match('sonnet')).toEqual([
      prefixed,
      { backend: 'opencode', ...options[1] },
    ])
    // Editing an inserted mention finds the model again
    expect(match('opencode:anthropic/cl')).toEqual([prefixed])
  })

  it('lists no model before two characters', () => {
    expect(values('')).toEqual([])
    expect(values('o')).toEqual([])
  })
})

describe('modelsRankFirst', () => {
  const file = (relative_path: string) => ({
    relative_path,
    extension: 'md',
    is_dir: false,
  })

  it('keeps files first when a file name starts with the query', () => {
    expect(modelsRankFirst([file('docs/CLAUDE.md')], 'claude')).toBe(false)
    expect(modelsRankFirst([file('docs/output-usage.md')], 'opus')).toBe(true)
  })
})
