/**
 * Cue from the inline-question prompt: "Reply with a number:" (one choice) or
 * "Reply with one or more numbers:" (several choices).
 */
const REPLY_CUE_RE =
  /\breply with (?:a|the|one|one or more|any) (?:numbers?|options?)\b[^.:?!\n]*[.:]?/i
const MULTIPLE_CUE_RE =
  /\breply with (?:one or more|any) |\b(?:numbers|options)\b/i
const ITEM_RE = /^\s{0,3}(\d{1,2})[.)]\s+(.+?)\s*$/
const HOW_TO_TEST_RE = /^\s*#{1,6}\s+How to test\b/i
/** Table rows and code fences are never the question. */
const NOT_QUESTION_RE = /^\s*(?:\||```)/
// The prompt asks for 8 at most, but models sometimes write more
const MAX_OPTIONS = 12

export interface InlineQuestion {
  /** Last line before the list, without the cue */
  question: string
  options: string[]
  /** True when the user can pick more than one option */
  multiple: boolean
}

export interface InlineQuestions {
  questions: InlineQuestion[]
  /** The text without the questions, the cues, and the numbered lists */
  rest: string
}

interface NumberedList {
  start: number
  end: number
  options: string[]
  /** Line with the cue. -1 for a list at the end without a cue */
  cue: number
}

function plain(text: string): string {
  return text
    .replace(/\*\*|__|`/g, '')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/^#+\s*/, '')
    .trim()
}

const withoutCue = (line: string) => line.replace(REPLY_CUE_RE, '').trimEnd()

/** Index of the nearest non-blank line from `from` in `step` direction. */
function nearestLine(lines: string[], from: number, step: 1 | -1): number {
  for (let i = from; i >= 0 && i < lines.length; i += step) {
    if (lines[i]?.trim()) return i
  }
  return -1
}

/** True when the cue on this line is about the text below it. */
function introducesNext(lines: string[], cue: number): boolean {
  const next = lines[nearestLine(lines, cue + 1, 1)]
  if (next === undefined) return false
  return /:\W*$/.test(lines[cue] ?? '') || ITEM_RE.exec(next)?.[1] === '1'
}

/**
 * True for a numbered question line ("3. Which rule?"): it has the reply cue,
 * or a new "1." list starts below it (after a cue, or directly when the line
 * has a question mark). Such a line is not an option of the list above it.
 */
function isNumberedQuestion(lines: string[], index: number): boolean {
  const line = lines[index] ?? ''
  if (!ITEM_RE.test(line)) return false
  if (REPLY_CUE_RE.test(line)) return true
  const cue = nearestLine(lines, index + 1, 1)
  if (line.includes('?') && ITEM_RE.exec(lines[cue] ?? '')?.[1] === '1')
    return true
  const cueLine = lines[cue] ?? ''
  if (!REPLY_CUE_RE.test(cueLine) || ITEM_RE.test(cueLine)) return false
  const next = nearestLine(lines, cue + 1, 1)
  return ITEM_RE.exec(lines[next] ?? '')?.[1] === '1'
}

/**
 * Numbered lists of 2+ items with a reply cue on the line before or after, or
 * below a question line when one cue introduces several questions.
 */
function cuedLists(lines: string[]): NumberedList[] {
  const found: NumberedList[] = []
  let current: NumberedList | null = null
  // Last cue with a text line (not a list) below it
  let sharedCue = -1

  const closeList = () => {
    if (!current || current.options.length < 2) return
    const before = nearestLine(lines, current.start - 1, -1)
    const beforeLine = lines[before] ?? ''
    // Test steps are never options
    if (HOW_TO_TEST_RE.test(beforeLine)) return
    const after = nearestLine(lines, current.end + 1, 1)
    let cue = -1
    if (REPLY_CUE_RE.test(beforeLine)) cue = before
    else if (
      REPLY_CUE_RE.test(lines[after] ?? '') &&
      !introducesNext(lines, after)
    )
      cue = after
    else if (beforeLine.includes('?')) cue = sharedCue
    if (cue >= 0) found.push({ ...current, cue })
  }

  for (const [index, line] of lines.entries()) {
    const item = isNumberedQuestion(lines, index) ? null : ITEM_RE.exec(line)
    if (!item) {
      // Blank lines and indented continuation lines stay inside a list
      if (line.trim() && !/^\s{2,}\S/.test(line)) {
        closeList()
        current = null
        if (
          REPLY_CUE_RE.test(line) &&
          !plain(withoutCue(line)) &&
          introducesNext(lines, index)
        )
          sharedCue = index
      }
      continue
    }
    const number = Number(item[1])
    if (number === 1) {
      closeList()
      current = { start: index, end: index, options: [], cue: -1 }
    }
    if (current && number === current.options.length + 1) {
      current.options.push(plain(item[2] ?? ''))
      current.end = index
    } else {
      closeList()
      current = null
    }
  }
  closeList()
  return found
}

/**
 * The numbered list that ends the text, directly below a question line. Models
 * sometimes omit the cue there. Only code fences (`parallel`, `screenshots`)
 * can follow the list.
 */
function finalList(lines: string[]): NumberedList | null {
  let end = nearestLine(lines, lines.length - 1, -1)
  while (lines[end]?.trim() === '```') {
    do end--
    while (end >= 0 && !lines[end]?.startsWith('```'))
    end = nearestLine(lines, end - 1, -1)
  }
  const options: string[] = []
  for (let i = end; i >= 0; i--) {
    const line = lines[i] ?? ''
    const item = ITEM_RE.exec(line)
    if (item) {
      options.unshift(plain(item[2] ?? ''))
      if (item[1] !== '1') continue
      const question = lines[nearestLine(lines, i - 1, -1)] ?? ''
      const asks =
        /\?(?:\W*$|\s)/.test(question) &&
        !NOT_QUESTION_RE.test(question) &&
        !HOW_TO_TEST_RE.test(question)
      return asks && options.length >= 2
        ? { start: i, end, options, cue: -1 }
        : null
    }
    // Blank lines and indented continuation lines stay inside a list
    if (line.trim() && !/^\s{2,}\S/.test(line)) return null
  }
  return null
}

/**
 * Questions that a backend asked as text: each one is a question line,
 * a reply cue ("Reply with a number:" or "Reply with one or more numbers:"),
 * and a numbered list of 2 to 12 options. Without any cue, only the question
 * that ends the text counts. Null when the text has no such question.
 */
export function parseInlineQuestions(text: string): InlineQuestions | null {
  const lines = text.split('\n')
  const lists = cuedLists(lines)
  if (lists.length === 0) {
    const last = finalList(lines)
    if (last) lists.push(last)
  }
  if (lists.length === 0) return null

  const removed = new Set<number>()
  const questions: InlineQuestion[] = []
  let previousEnd = -1
  for (const list of lists) {
    if (list.options.length > MAX_OPTIONS) return null
    if (new Set(list.options).size !== list.options.length) return null

    // The question is the last non-blank line before the list (and after the
    // previous list), without the cue
    let questionIndex = -1
    for (let i = list.start - 1; i > previousEnd; i--) {
      const line = lines[i] ?? ''
      if (plain(withoutCue(line))) {
        if (!NOT_QUESTION_RE.test(line)) questionIndex = i
        break
      }
    }
    if (questionIndex >= 0) removed.add(questionIndex)
    for (let i = list.start; i <= list.end; i++) removed.add(i)
    questions.push({
      question:
        (questionIndex >= 0 && plain(withoutCue(lines[questionIndex] ?? ''))) ||
        'Choose an option',
      options: list.options,
      multiple: MULTIPLE_CUE_RE.test(
        REPLY_CUE_RE.exec(lines[list.cue] ?? '')?.[0] ?? ''
      ),
    })
    previousEnd = Math.max(list.end, list.cue)
  }

  const rest = lines
    .filter((_, index) => !removed.has(index))
    .map(withoutCue)
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
  return { questions, rest }
}

/** "Which one? A is faster." → the question and the explanation after it. */
export function splitQuestion(question: string): {
  title: string
  detail: string
} {
  const end = question.indexOf('? ')
  return end > 0
    ? { title: question.slice(0, end + 1), detail: question.slice(end + 2) }
    : { title: question, detail: '' }
}

/** What an option shows. The answer keeps the full text of the option. */
export function splitOption(option: string): {
  label: string
  recommended: boolean
} {
  const label = option.replace(/\s*\(recommended\)/i, '').trim()
  return label && label !== option
    ? { label, recommended: true }
    : { label: option, recommended: false }
}

function sameQuestions(a: InlineQuestion[], b: InlineQuestion[]): boolean {
  return (
    a.length === b.length &&
    a.every(
      (q, i) =>
        q.question === b[i]?.question &&
        q.multiple === b[i]?.multiple &&
        q.options.length === b[i]?.options.length &&
        q.options.every((option, j) => option === b[i]?.options[j])
    )
  )
}

/**
 * Text without the inline questions when it asks the same questions as
 * `asked` (the buttons show them). Otherwise the text as it is.
 */
export function withoutInlineQuestions(
  text: string,
  asked: InlineQuestions
): string {
  const parsed = parseInlineQuestions(text)
  return parsed && sameQuestions(parsed.questions, asked.questions)
    ? parsed.rest
    : text
}

/** `picks` after a click on an option. A click on a picked option clears it. */
export function togglePick(
  questions: InlineQuestion[],
  picks: number[][],
  questionIndex: number,
  optionIndex: number
): number[][] {
  return questions.map((q, i) => {
    const picked = picks[i] ?? []
    if (i !== questionIndex) return picked
    if (picked.includes(optionIndex))
      return picked.filter(index => index !== optionIndex)
    return q.multiple ? [...picked, optionIndex] : [optionIndex]
  })
}

/**
 * User reply for the picked options: "N. option" per pick. With more than
 * one question, each answer block starts with its question.
 */
export function inlineQuestionsAnswer(
  questions: InlineQuestion[],
  picks: number[][]
): string {
  const answers = questions.map((q, i) =>
    (picks[i] ?? [])
      .slice()
      .sort((a, b) => a - b)
      .map(index => `${index + 1}. ${q.options[index] ?? ''}`)
      .join('\n')
  )
  if (questions.length === 1) return answers[0] ?? ''
  return questions
    .map((q, i) => `${q.question}\n${answers[i] || 'No answer'}`)
    .join('\n\n')
}
