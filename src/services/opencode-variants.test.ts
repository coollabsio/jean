import { describe, expect, it } from 'vitest'
import {
  getCatalogModelReasoning,
  supportedReasoningLevel,
} from './model-catalog'
import {
  reasoningFromVariants,
  withOpencodeVariants,
} from './opencode-variants'

const values = (variants: string[]) =>
  reasoningFromVariants(variants)?.levels.map(level => level.value)

describe('OpenCode model variants', () => {
  it('offers only the variants of the model, and no control without any', () => {
    expect(values(['max', 'low', 'high'])).toEqual(['low', 'high', 'max'])
    expect(values(['none', 'high'])).toEqual(['off', 'high'])
    expect(reasoningFromVariants([])).toBeNull()
  })

  it('replaces a saved level that the model does not have', () => {
    const model = 'opencode/deepseek-v4.1-flash'
    const catalog = withOpencodeVariants(undefined, {
      [model]: ['low', 'high', 'max'],
      'opencode/plain': [],
    })
    const reasoning = getCatalogModelReasoning(catalog, 'opencode', model)
    expect(supportedReasoningLevel(reasoning, model, 'effort', 'medium')).toBe(
      'high'
    )
    expect(supportedReasoningLevel(reasoning, model, 'effort', 'max')).toBe(
      'max'
    )
    expect(
      getCatalogModelReasoning(catalog, 'opencode', 'opencode/plain')
    ).toBeNull()
    expect(
      getCatalogModelReasoning(catalog, 'opencode', 'opencode/unlisted')
    ).toBeUndefined()
  })
})
