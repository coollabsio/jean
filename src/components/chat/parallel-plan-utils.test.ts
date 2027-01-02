import { describe, expect, it } from 'vitest'
import { parseInlineQuestions } from './inline-question-utils'
import {
  directStart,
  nextStepsAsText,
  nextStepsUsed,
  ownTasksMessage,
  partFiles,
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

  it('shows a single next step', () => {
    const plan = splitParallelPlan(
      'Done.\n\n```parallel\n[x] F1: only one\n```'
    )
    expect(plan).toEqual({
      tasks: [{ text: 'F1: only one', picked: true, own: false }],
      rest: 'Done.',
    })
  })

  it.each([
    ['no block', 'Text\n\n```ts\nconst a = 1\n```'],
    ['an empty block', '```parallel\n\n```'],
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

describe('partFiles', () => {
  it.each([
    ['F1: fix. Files: src/a.go, `b.ts` (new)', ['src/a.go', 'b.ts']],
    ['F1: fix. Files: src/a.go.', ['src/a.go']],
    ['F1: fix. Files: none', []],
    ['F1: fix', null],
    ['F1: fix. Files: src/*.go', null],
    ['F1: fix. Files: the tests of the card', null],
  ])('reads %s', (part, files) => {
    expect(partFiles(part)).toEqual(files)
  })
})

describe('directStart', () => {
  const agent: DelegateAgent = {
    model: 'm',
    reasoning: { type: 'effort', value: 'low' },
  }
  const work = {
    parallel: [
      { task: 'F1: fix a. Files: a.go', agent },
      { task: 'R1: read b. Files: none', agent },
    ],
    own: [],
    cleared: ['F3: fix c. Files: c.go'],
    review: { mode: 'parent' as const },
  }

  it('gives each part its files, or makes it read-only', () => {
    const start = directStart(work)
    expect(start?.targets).toEqual([
      {
        name: 'F1',
        task: 'F1: fix a.',
        model: 'm',
        effortLevel: 'low',
        files: ['a.go'],
      },
      {
        name: 'R1',
        task: 'R1: read b.',
        model: 'm',
        effortLevel: 'low',
        readOnly: true,
      },
    ])
    expect(start?.note).toContain('review the changes together')
    expect(start?.note).toContain('- F3')
  })

  it.each([
    ['an answer', { answer: '1. Yes' }],
    ['no file list', { parallel: [{ task: 'F1: fix a', agent }] }],
    ['no parts', { parallel: [] }],
  ])('leaves the start to the session with %s', (_, patch) => {
    expect(directStart({ ...work, ...patch })).toBeNull()
  })

  it('leaves the tasks of this session to a message of their own', () => {
    const mixed = { ...work, own: ['M1: merge'] }
    expect(directStart(mixed)?.targets).toEqual(directStart(work)?.targets)
    expect(directStart(mixed)?.note).toContain('that waited for these results')
    const message = ownTasksMessage(mixed)
    expect(message).toContain('\n\n1. M1: merge\n\n')
    expect(message).toContain('- F1: fix a. Files: a.go\n- R1: read b.')
    expect(message).toContain('Do not do these tasks now:\n\n- F3')
    expect(message).not.toContain('delegate_task')
    expect(ownTasksMessage(work)).toBeNull()
  })
})

it('shows the tasks as a list without boxes and files', () => {
  expect(
    nextStepsAsText(
      'Two.\n\n```parallel\n[x] F1: fix $& a. Files: a.go\n[ ] (this session) Merge\n```\n\nEnd.'
    )
  ).toBe(
    'Two.\n\n**Next steps**\n\n- F1: fix $& a.\n- Merge (this session)\n\nEnd.'
  )
  expect(nextStepsAsText('No tasks.')).toBe('No tasks.')
})

describe('nextStepsUsed', () => {
  const questions = [
    { question: 'Which mode?', options: ['Grid', 'List'], multiple: false },
  ]
  const tasks = [{ text: 'F1: fix a. Files: a.go', picked: true, own: false }]

  it.each([
    '2',
    '1, 2',
    '1 and 2',
    '2. List',
    'option 1: but later',
    'Scope?\nNo answer\n\nWhich mode?\n2. List',
  ])('takes "%s" as an answer', reply => {
    expect(nextStepsUsed(questions, [], reply)).toBe(true)
    expect(nextStepsUsed([], tasks, reply)).toBe(false)
  })

  it.each([
    'Do these tasks:\n\n1. F1: fix a. Files: a.go',
    '[Jean started sub-sessions]\n- F1 \u00b7 m',
  ])('takes "%s" as a start', reply =>
    expect(nextStepsUsed([], tasks, reply)).toBe(true)
  )

  it.each(['also check the docs', '2 more things to check', '2nd idea: wait'])(
    'takes "%s" as another prompt',
    reply => expect(nextStepsUsed(questions, tasks, reply)).toBe(false)
  )
})
