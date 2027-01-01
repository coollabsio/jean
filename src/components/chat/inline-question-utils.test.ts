import { describe, expect, it } from 'vitest'
import {
  inlineQuestionsAnswer,
  parseInlineQuestions,
  withoutInlineQuestions,
  splitOption,
  splitQuestion,
} from './inline-question-utils'

describe('parseInlineQuestions', () => {
  it('reads a question in the recap and removes the list from the text', () => {
    const text = [
      '## Recap',
      '',
      'Excalidraw has Select and Hand tools.',
      '',
      'Which mode do you want?',
      '',
      'Reply with a number:',
      '',
      '1. Select + Hand buttons (**my recommendation**)',
      '',
      '2. Strict `Excalidraw` modes',
      '3. Do not add modes',
      '',
      '- Waiting for your choice.',
    ].join('\n')

    expect(parseInlineQuestions(text)).toEqual({
      questions: [
        {
          question: 'Which mode do you want?',
          options: [
            'Select + Hand buttons (my recommendation)',
            'Strict Excalidraw modes',
            'Do not add modes',
          ],
          multiple: false,
        },
      ],
      rest: [
        '## Recap',
        '',
        'Excalidraw has Select and Hand tools.',
        '',
        '- Waiting for your choice.',
      ].join('\n'),
    })
  })

  it('accepts the cue after the list and on the question line', () => {
    expect(
      parseInlineQuestions(
        'Steps:\n1. Read\n2. Test\n\nHow next?\n1. Open a PR\n2. Keep working\n\nReply with the number.'
      )
    ).toMatchObject({
      questions: [
        { question: 'How next?', options: ['Open a PR', 'Keep working'] },
      ],
    })
    expect(
      parseInlineQuestions('Which one? Reply with a number:\n1. A\n2. B')
    ).toEqual({
      questions: [
        { question: 'Which one?', options: ['A', 'B'], multiple: false },
      ],
      rest: '',
    })
  })

  it('returns null without a cue next to a valid list', () => {
    expect(
      parseInlineQuestions('Steps:\n1. Read\n2. Write\n3. Test')
    ).toBeNull()
    expect(
      parseInlineQuestions(
        'Reply with a number later.\n\nSteps:\n1. Read\n2. Write'
      )
    ).toBeNull()
    expect(parseInlineQuestions('Reply with a number:\n1. Only one')).toBeNull()
    expect(parseInlineQuestions('Reply with a number:\n1. A\n2. A')).toBeNull()
  })
})

describe('parseInlineQuestions without a cue', () => {
  const question =
    '**Question:** Do I commit the fixes?\n\n1. Yes (recommended). CI then runs again.\n2. No, leave them.'

  it('reads the question that ends the text', () => {
    expect(parseInlineQuestions(`All done.\n\n${question}`)).toEqual({
      questions: [
        {
          question: 'Question: Do I commit the fixes?',
          options: [
            'Yes (recommended). CI then runs again.',
            'No, leave them.',
          ],
          multiple: false,
        },
      ],
      rest: 'All done.',
    })
  })

  it('reads it above the block of next steps', () => {
    const block = '```parallel\n[x] A: do it\n[x] B: do it\n```'
    expect(parseInlineQuestions(`${question}\n\n${block}`)).toMatchObject({
      questions: [{ multiple: false }],
      rest: block,
    })
  })

  it('ignores lists that are not a final question', () => {
    expect(parseInlineQuestions(`${question}\n\nI did step 1.`)).toBeNull()
    expect(
      parseInlineQuestions('Does it work?\n\n### How to test\n1. A\n2. B')
    ).toBeNull()
    expect(
      parseInlineQuestions('Open `/login?from=/home`:\n1. Sign in\n2. Look')
    ).toBeNull()
  })
})

describe('parseInlineQuestions with several questions', () => {
  const text = [
    'Two choices left.',
    '',
    'Q1: Keep the full command text?',
    'Reply with a number:',
    '1. Hash only',
    '2. Full text',
    '',
    'Q2: Which timeouts?',
    'Reply with one or more numbers:',
    '1. Local',
    '2. Remote',
    '3. None',
  ].join('\n')

  it('reads every question and its pick mode', () => {
    expect(parseInlineQuestions(text)).toEqual({
      questions: [
        {
          question: 'Q1: Keep the full command text?',
          options: ['Hash only', 'Full text'],
          multiple: false,
        },
        {
          question: 'Q2: Which timeouts?',
          options: ['Local', 'Remote', 'None'],
          multiple: true,
        },
      ],
      rest: 'Two choices left.',
    })
  })

  it('reads numbered questions as questions, not as options', () => {
    const numbered = [
      '1. OSS threshold: are we registered? Reply with a number:',
      '1. Yes',
      '2. No',
      '2. Exchange rate: which rule?',
      'Reply with a number:',
      '1. Original rate',
      '2. Rate on the correction day',
      '3. Ask the adviser',
      '3. Index gap: how do we check it? Reply with a number:',
      '1. Run the test',
      '2. Skip it',
    ].join('\n')
    expect(parseInlineQuestions(numbered)?.questions).toEqual([
      {
        question: '1. OSS threshold: are we registered?',
        options: ['Yes', 'No'],
        multiple: false,
      },
      {
        question: '2. Exchange rate: which rule?',
        options: [
          'Original rate',
          'Rate on the correction day',
          'Ask the adviser',
        ],
        multiple: false,
      },
      {
        question: '3. Index gap: how do we check it?',
        options: ['Run the test', 'Skip it'],
        multiple: false,
      },
    ])
  })

  it('gives one cue to the questions below it, not to the test steps above', () => {
    const steps = '### How to test\n\n1. Sign in.\n2. Click `Deploy`.'
    const parsed = parseInlineQuestions(
      [
        steps,
        '',
        'Reply with a number:',
        '',
        '**1. Do I push it?** It publishes only a test image.',
        '1. Yes',
        '2. No',
        '',
        '**2. What is next?**',
        '1. Previews',
        '2. Tags',
        '',
        '3. Which branch?',
        '1. main',
        '2. next',
      ].join('\n')
    )
    expect(parsed).toEqual({
      questions: [
        {
          question: '1. Do I push it? It publishes only a test image.',
          options: ['Yes', 'No'],
          multiple: false,
        },
        {
          question: '2. What is next?',
          options: ['Previews', 'Tags'],
          multiple: false,
        },
        {
          question: '3. Which branch?',
          options: ['main', 'next'],
          multiple: false,
        },
      ],
      rest: steps,
    })
  })

  it('does not read test steps as options when a cue follows them', () => {
    const steps = '### How to test\n1. Sign in.\n2. Click it.\n\n'
    expect(parseInlineQuestions(`${steps}Reply with the number.`)).toBeNull()
    expect(
      parseInlineQuestions(
        `${steps}What next? Reply with a number:\n1. A\n2. B`
      )?.questions
    ).toEqual([
      { question: 'What next?', options: ['A', 'B'], multiple: false },
    ])
  })

  it('keeps a table row above the cue in the text', () => {
    const table = '| Risk | Note |\n| --- | --- |\n| Cost | High |'
    expect(
      parseInlineQuestions(`${table}\n\nReply with a number:\n1. A\n2. B`)
    ).toEqual({
      questions: [
        { question: 'Choose an option', options: ['A', 'B'], multiple: false },
      ],
      rest: table,
    })
  })

  it('reads a list with more options than the prompt asks for', () => {
    const list = Array.from({ length: 9 }, (_, i) => `${i + 1}. Area ${i + 1}`)
    expect(
      parseInlineQuestions(
        `Which area?\nReply with one or more numbers:\n${list.join('\n')}`
      )?.questions[0]?.options
    ).toHaveLength(9)
  })

  it('answers each question with its picks in order', () => {
    const asked = parseInlineQuestions(text)
    if (!asked) throw new Error('missing fixture')
    expect(inlineQuestionsAnswer(asked.questions, [[1], [1, 0]])).toBe(
      'Q1: Keep the full command text?\n2. Full text\n\nQ2: Which timeouts?\n1. Local\n2. Remote'
    )
  })
})

describe('inlineQuestionsAnswer', () => {
  it('sends the number and the option text', () => {
    expect(
      inlineQuestionsAnswer(
        [{ question: 'Q', options: ['Alpha', 'Beta'], multiple: false }],
        [[1]]
      )
    ).toBe('2. Beta')
  })
})

describe('withoutInlineQuestions', () => {
  const text = 'Done.\n\nDo you want it?\nReply with a number:\n1. Yes\n2. No'
  const asked = parseInlineQuestions(text)
  if (!asked) throw new Error('missing inline question fixture')

  it('removes the question that the buttons show', () => {
    expect(withoutInlineQuestions(text, asked)).toBe('Done.')
  })

  it('keeps the text when it asks a different question', () => {
    const other = 'Pick one?\nReply with a number:\n1. A\n2. B'
    expect(withoutInlineQuestions(other, asked)).toBe(other)
    expect(withoutInlineQuestions('No question here', asked)).toBe(
      'No question here'
    )
  })
})

describe('display text', () => {
  it('splits the explanation from the question', () => {
    expect(splitQuestion('Which one? A is faster.')).toEqual({
      title: 'Which one?',
      detail: 'A is faster.',
    })
    expect(splitQuestion('Which one?')).toEqual({
      title: 'Which one?',
      detail: '',
    })
  })

  it('takes the recommendation out of an option', () => {
    expect(splitOption('Use A (Recommended)')).toEqual({
      label: 'Use A',
      recommended: true,
    })
    expect(splitOption('Use A (recommended). It is faster.')).toEqual({
      label: 'Use A. It is faster.',
      recommended: true,
    })
    expect(splitOption('Use B')).toEqual({ label: 'Use B', recommended: false })
  })
})
