import { describe, expect, it } from 'vitest'
import { finishedTextLength, holdUnfinishedText } from './streaming-paragraphs'

const finished = (text: string) => text.slice(0, finishedTextLength(text))

describe('finishedTextLength', () => {
  it.each([
    ['an open paragraph', 'Hello wor', ''],
    ['a closed paragraph', 'One.\n\nTwo is op', 'One.\n\n'],
    ['a soft line break', 'One\ntwo', ''],
    ['list items', '- a\n- b\n- c op', '- a\n'],
    ['a heading without text', 'Intro.\n\n## Title\n\nBod', 'Intro.\n\n'],
    ['a heading with text', '## Title\n\nBody.\n\nx', '## Title\n\nBody.\n\n'],
    ['an open code block', 'A.\n\n```ts\na\n\nb\n', 'A.\n\n'],
    ['a closed code block', '```ts\na\n\nb\n```\nx', '```ts\na\n\nb\n```\n'],
    ['a longer fence', '````\n```\n\nx\n', ''],
    ['a code block in a list', '- a\n  ```\n  x\n\n', ''],
    ['a table header', '| a |\n| - |\n', ''],
    ['table rows', '| a |\n| - |\n| 1 |\n| 2', '| a |\n| - |\n| 1 |\n'],
  ])('handles %s', (_name, text, expected) => {
    expect(finished(text)).toBe(expected)
  })
})

describe('holdUnfinishedText', () => {
  it('trims the last text block and the raw content together', () => {
    const tool = { type: 'tool_use' as const, tool_call_id: 't' }
    const text = (value: string) => ({ type: 'text' as const, text: value })
    expect(
      holdUnfinishedText(
        [text('Half'), tool, text('B.\n\nC')],
        'HalfB.\n\nC',
        null
      )
    ).toEqual({
      blocks: [text('Half'), tool, text('B.\n\n')],
      streamingContent: 'HalfB.\n\n',
    })
    expect(holdUnfinishedText([tool, text('B')], 'B', null)).toEqual({
      blocks: [tool],
      streamingContent: '',
    })
    // Text before a tool is complete.
    expect(
      holdUnfinishedText([text('Half'), tool], 'Half', null).blocks
    ).toEqual([text('Half'), tool])
    expect(holdUnfinishedText([text('Idle')], 'Idle', 'Idle').blocks).toEqual([
      text('Idle'),
    ])
  })
})
