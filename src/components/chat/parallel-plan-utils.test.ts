import { describe, expect, it } from 'vitest'
import { parseInlineQuestions } from './inline-question-utils'
import {
  parallelPlanMessage,
  splitParallelPlan,
  splitPart,
} from './parallel-plan-utils'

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

describe('splitPart', () => {
  it.each([
    ['F1: fix the lease. Files: `a.go`, b/c.go', 'F1', 'fix the lease.'],
    ['F1: fix the lease (File: a.go)', 'F1', 'fix the lease'],
    ['F1: remove the Files tab', 'F1', 'remove the Files tab'],
    ['Fix the lease. Files: a.go', 'Fix the lease.', ''],
  ])('shows %s without its files', (part, title, detail) => {
    expect(splitPart(part)).toEqual({ title, detail })
  })
})

describe('parallelPlanMessage', () => {
  const worker = {
    model: 'opencode:x/y',
    reasoning: { type: 'thinking' as const, value: 'think' },
  }

  it('names the model and the level of the sub-agents', () => {
    const message = parallelPlanMessage(['F1: a', 'F2: b'], [worker, worker], {
      mode: 'parent',
    })
    expect(message).toContain('1. F1: a\n2. F2: b')
    expect(message).toContain('model `opencode:x/y` and thinkingLevel `think`')
    expect(message).not.toContain('executionMode')
    expect(
      parallelPlanMessage(['a', 'b'], [{ model: 'm', reasoning: null }], {
        mode: 'off',
      })
    ).toContain('model `m` for')
  })

  it('names the model of each part when they differ', () => {
    const message = parallelPlanMessage(
      ['F1: a', 'F2: b'],
      [worker, { model: 'gpt-6.3-astra', reasoning: null }],
      { mode: 'off' }
    )
    expect(message).toContain(
      'part 1: model `opencode:x/y` and thinkingLevel `think`; part 2: model `gpt-6.3-astra`.'
    )
    expect(message).not.toContain('for every target')
  })

  it('asks for read-only reviewers on their own model', () => {
    const message = parallelPlanMessage(['F1: a', 'F2: b'], [worker, worker], {
      mode: 'sub_sessions',
      reviewer: {
        model: 'claude-opus-5-6',
        reasoning: { type: 'effort', value: 'high' },
      },
    })
    expect(message).toContain('`executionMode` `plan`')
    expect(message).toContain('model `claude-opus-5-6` and effortLevel `high`')
  })
})
