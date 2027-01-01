import { describe, expect, it } from 'vitest'
import { parseInlineQuestions } from './inline-question-utils'
import {
  planMessage,
  splitParallelPlan,
  splitPart,
  splitTaskIds,
  type DelegateAgent,
} from './parallel-plan-utils'

describe('splitParallelPlan', () => {
  it('takes the parts out and leaves the question readable', () => {
    const plan = splitParallelPlan(
      '## Recap\n\nTwo defects.\n\nDo I start?\n\nReply with a number:\n1. Yes\n2. No\n\n```parallel\n- F1: fix the lease in `a.go`\n2. F2: fix the port in `b.go`\n\n```\n'
    )
    expect(plan?.tasks).toEqual([
      { text: 'F1: fix the lease in `a.go`', picked: true, own: false },
      { text: 'F2: fix the port in `b.go`', picked: true, own: false },
    ])
    const asked = parseInlineQuestions(plan?.rest ?? '')
    expect(asked?.questions[0]?.options).toEqual(['Yes', 'No'])
    expect(asked?.rest).toBe('## Recap\n\nTwo defects.')
  })

  it.each([
    ['[x] F1: a', 'F1: a', true, false],
    ['- [ ] F1: a', 'F1: a', false, false],
    ['[x] (this session) M1: merge', 'M1: merge', true, true],
    ['1. [ ] (This session): T1: test', 'T1: test', false, true],
    ['(this session) M1: merge', 'M1: merge', true, true],
    ['[X] [api] F1: a', '[api] F1: a', true, false],
  ])('reads the marks of %s', (line, text, picked, own) => {
    const plan = splitParallelPlan(`\`\`\`parallel\n${line}\nF2: b\n\`\`\``)
    expect(plan?.tasks[0]).toEqual({ text, picked, own })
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

describe('planMessage', () => {
  const worker: DelegateAgent = {
    model: 'opencode:x/y',
    reasoning: { type: 'thinking', value: 'think' },
  }
  const base = { own: [], cleared: [], review: { mode: 'off' as const } }
  const both = (first: DelegateAgent, second = first) => [
    { task: 'F1: a', agent: first },
    { task: 'F2: b', agent: second },
  ]

  it('names the model and the level of the sub-agents', () => {
    const message = planMessage({
      ...base,
      parallel: both(worker),
      review: { mode: 'parent' },
    })
    expect(message).toContain('1. F1: a\n2. F2: b')
    expect(message).toContain('model `opencode:x/y` and thinkingLevel `think`')
    expect(message).not.toContain('executionMode')
    expect(
      planMessage({
        ...base,
        parallel: both({ model: 'm', reasoning: null }),
      })
    ).toContain('model `m` for')
  })

  it('names the model of each part when they differ', () => {
    const message = planMessage({
      ...base,
      parallel: both(worker, { model: 'gpt-6.3-astra', reasoning: null }),
    })
    expect(message).toContain(
      'part 1: model `opencode:x/y` and thinkingLevel `think`; part 2: model `gpt-6.3-astra`.'
    )
    expect(message).not.toContain('for every target')
  })

  it('asks for read-only reviewers on their own model', () => {
    const message = planMessage({
      ...base,
      parallel: both(worker),
      review: {
        mode: 'sub_sessions',
        reviewer: {
          model: 'claude-opus-5-6',
          reasoning: { type: 'effort', value: 'high' },
        },
      },
    })
    expect(message).toContain('`executionMode` `plan`')
    expect(message).toContain('model `claude-opus-5-6` and effortLevel `high`')
  })
})

describe('splitTaskIds', () => {
  it.each([
    ['MG3 and MG2 New changes', 'MG3, MG2', 'New changes'],
    ['P3 Proxy container', 'P3', 'Proxy container'],
    ['T1', '', 'T1'],
    ['3', '', '3'],
    ['Review of #13200', '', 'Review of #13200'],
  ])('%s', (title, ids, name) => {
    expect(splitTaskIds(title)).toEqual({ ids, name })
  })
})
