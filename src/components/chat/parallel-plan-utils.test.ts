import { describe, expect, it } from 'vitest'
import { parseInlineQuestions } from './inline-question-utils'
import { parallelPlanMessage, splitParallelPlan } from './parallel-plan-utils'

describe('splitParallelPlan', () => {
  it('takes the parts out and leaves the question readable', () => {
    const plan = splitParallelPlan(
      '## Recap\n\nTwo defects.\n\nDo I start?\n\nReply with a number:\n1. Yes\n2. No\n\n```parallel\n- F1: fix the lease in `a.go`\n2. F2: fix the port in `b.go`\n\n```\n'
    )
    expect(plan?.parts).toEqual([
      'F1: fix the lease in `a.go`',
      'F2: fix the port in `b.go`',
    ])
    const asked = parseInlineQuestions(plan?.rest ?? '')
    expect(asked?.questions[0]?.options).toEqual(['Yes', 'No'])
    expect(asked?.rest).toBe('## Recap\n\nTwo defects.')
  })

  it.each([
    ['no block', 'Text\n\n```ts\nconst a = 1\n```'],
    ['one part', '```parallel\nF1: only one\n```'],
    ['a block that still streams', '```parallel\nF1: a\nF2: b'],
  ])('ignores %s', (_, text) => {
    expect(splitParallelPlan(text)).toBeNull()
  })
})

it('names the model and the level of the sub-agents', () => {
  const message = parallelPlanMessage(['F1: a', 'F2: b'], 'opencode:x/y', {
    type: 'thinking',
    value: 'think',
  })
  expect(message).toContain('1. F1: a\n2. F2: b')
  expect(message).toContain('model `opencode:x/y` and thinkingLevel `think`')
  expect(parallelPlanMessage(['a', 'b'], 'm', null)).toContain('model `m` for')
})
