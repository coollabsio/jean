import type { ParallelReviewMode } from '@/types/preferences'
import type { InlineQuestion } from './inline-question-utils'
import { parseParallelStart } from './session-update'

/** The recap's `parallel` block: one task of the open work per line. */
const BLOCK_RE = /^```parallel[ \t]*\n([\s\S]*?)\n```[ \t]*$/m
const FILES_RE = /\s+\(?Files?: .*$/
const MARKER_RE = /^\s*(?:[-*]|\d{1,2}[.)])\s+/
const CHECKBOX_RE = /^\s*\[([ xX]?)\]\s*/
const OWN_RE = /^\(this session\)\s*:?\s*/i

export interface PlanTask {
  text: string
  /** False for a task that the model does not select for the user */
  picked: boolean
  /** The main session does it, also when the other tasks run in parallel */
  own: boolean
}

export interface ParallelPlan {
  tasks: PlanTask[]
  /** The text without the block */
  rest: string
}

/** "- [ ] (this session) T1: test it" → an own task that is not picked. */
function parseTask(line: string): PlanTask {
  const item = line.replace(MARKER_RE, '')
  const text = item.replace(CHECKBOX_RE, '').trim()
  return {
    text: text.replace(OWN_RE, ''),
    picked: !CHECKBOX_RE.test(item) || /^\s*\[x\]/i.test(item),
    own: OWN_RE.test(text),
  }
}

/** The proposed tasks in `text`. Null without a block of tasks. */
export function splitParallelPlan(text: string): ParallelPlan | null {
  const match = BLOCK_RE.exec(text)
  if (!match) return null
  const tasks = (match[1] ?? '')
    .split('\n')
    .map(parseTask)
    .filter(({ text }) => text)
  if (tasks.length === 0) return null
  const before = text.slice(0, match.index).trimEnd()
  const after = text.slice(match.index + match[0].length).trimStart()
  return { tasks, rest: [before, after].filter(Boolean).join('\n\n') }
}

/**
 * What the card shows of a part: "F1: fix the lease. Files: a.go" → title
 * "F1", detail "fix the lease." The files are only for the sub-session.
 */
export function splitPart(part: string): { title: string; detail: string } {
  const shown = part.replace(FILES_RE, '') || part
  const separator = shown.indexOf(': ')
  return separator > 0
    ? { title: shown.slice(0, separator), detail: shown.slice(separator + 2) }
    : { title: shown, detail: '' }
}

const TASK_ID = String.raw`(?:[A-Z]{1,4}\d{1,4}|\d{1,3})`
const TASK_IDS_RE = new RegExp(
  String.raw`^(${TASK_ID}(?:(?:, | and | & )${TASK_ID})*)\s+(?=\S)`
)

/** "MG3 and MG2 New changes" → ids "MG3, MG2", name "New changes" */
export function splitTaskIds(title: string): { ids: string; name: string } {
  const match = TASK_IDS_RE.exec(title)
  if (!match?.[1]) return { ids: '', name: title }
  return {
    ids: match[1].replace(/ and | & /g, ', '),
    name: title.slice(match[0].length),
  }
}

const FILES_LIST_RE = /\s\(?Files?: (.*?)\)?\.?\s*$/
const NO_FILES_RE = /^(?:none|nothing|no files?|no changes?|read[- ]only)\b/i

/**
 * The files of a part: "Files: src/a.go, `b.ts` (new)" → both paths, "Files:
 * none" → no paths. Null when Jean cannot read them: no list, or words or
 * patterns in place of paths.
 */
export function partFiles(part: string): string[] | null {
  const list = FILES_LIST_RE.exec(part)?.[1]?.trim()
  if (!list) return null
  if (NO_FILES_RE.test(list)) return []
  const files = list
    .split(',')
    .map(file =>
      file
        .replace(/\s\([^)]*\)?$/, '')
        .replace(/`/g, '')
        .trim()
    )
    .filter(Boolean)
  return files.length > 0 && files.every(file => /^[^\s*?]+$/.test(file))
    ? files
    : null
}

export const PARALLEL_REVIEW_MODES: readonly {
  value: ParallelReviewMode
  label: string
  description: string
}[] = [
  {
    value: 'off',
    label: 'Off',
    description: 'Only run the checks',
  },
  {
    value: 'parent',
    label: 'Parent session',
    description: 'Reviews all parts together',
  },
  {
    value: 'sub_sessions',
    label: 'Sub-sessions',
    description: 'One reviewer per part',
  },
]

export type ParallelReview =
  | { mode: 'off' | 'parent' }
  | { mode: 'sub_sessions'; reviewer: DelegateAgent }

/** What a `delegate_task` target runs on. */
export interface DelegateAgent {
  model: string
  reasoning: { type: 'effort' | 'thinking'; value: string } | null
}

function describeAgent({ model, reasoning }: DelegateAgent): string {
  const level = reasoning
    ? ` and ${reasoning.type === 'thinking' ? 'thinkingLevel' : 'effortLevel'} \`${reasoning.value}\``
    : ''
  return `model \`${model}\`${level}`
}

function reviewSteps(review: ParallelReview): string[] {
  switch (review.mode) {
    case 'off':
      return [
        'When the results arrive, run the checks. Do not review the changes.',
      ]
    case 'parent':
      return [
        'When the results arrive, review the changes together and run the checks. Do not start sub-sessions for the review.',
      ]
    case 'sub_sessions':
      return [
        `When the results arrive, do not review the parts yourself. Start one more \`delegate_task\` call with \`executionMode\` \`plan\`, one target per part that changed files. Use ${describeAgent(review.reviewer)} for every target. Give each reviewer the goal of the part, its files, and what must be true when it is done.`,
        'When the reviews arrive, send each confirmed problem to the sub-session that made the change with `send_chat_message`, one time only. Then check that the parts work together and run the checks.',
      ]
  }
}

interface PickedWork {
  /** The user's answer to the questions of the same message */
  answer?: string
  /** The message has questions and the user picked no option */
  unanswered?: boolean
  parallel: { task: string; agent: DelegateAgent }[]
  own: string[]
  /** Tasks that the user did not pick */
  cleared: string[]
  review: ParallelReview
}

const numbered = (tasks: string[]) =>
  tasks.map((task, index) => `${index + 1}. ${task}`).join('\n')

/** What the user left out, so that the session does not start it. */
function leftOut({ answer, unanswered, cleared }: PickedWork): string[] {
  const blocks: string[] = []
  if (unanswered) {
    blocks.push(
      'I did not answer the questions. Do not do work that is only in their options.'
    )
  }
  if (cleared.length > 0) {
    blocks.push(
      `Do not do these tasks now${answer ? ', unless my answer asks for them' : ''}:`,
      cleared.map(task => `- ${splitPart(task).title}`).join('\n')
    )
  }
  return blocks
}

/** One target of the `start_parallel_tasks` command. */
export interface ParallelTarget {
  name: string
  task: string
  model: string
  effortLevel?: string
  thinkingLevel?: string
  files?: string[]
  /** The task changes no files */
  readOnly?: boolean
}

export interface ParallelStart {
  targets: ParallelTarget[]
  /** For the main session, together with the results */
  note: string
}

/**
 * The arguments to start the parts at once, without a turn of the main session.
 * Null when that session must think first: an answer can change the tasks, or a
 * part has no clear list of files. The tasks of this session are not in it: see
 * `ownTasksMessage`.
 */
export function directStart(work: PickedWork): ParallelStart | null {
  if (work.answer || work.parallel.length === 0) return null
  const targets: ParallelTarget[] = []
  for (const { task, agent } of work.parallel) {
    const files = partFiles(task)
    if (!files) return null
    const { title, detail } = splitPart(task)
    targets.push({
      name: title,
      task: detail ? `${title}: ${detail}` : title,
      model: agent.model,
      ...(agent.reasoning && {
        [agent.reasoning.type === 'thinking' ? 'thinkingLevel' : 'effortLevel']:
          agent.reasoning.value,
      }),
      ...(files.length > 0 ? { files } : { readOnly: true }),
    })
  }
  return {
    targets,
    note: [
      `I started these sub-sessions from your next steps${work.own.length > 0 ? '' : ', and Jean did not tell you then'}. All their results have arrived now.`,
      ...reviewSteps(work.review),
      ...(work.own.length > 0
        ? ['Then do the tasks of this session that waited for these results.']
        : leftOut(work)),
    ].join('\n\n'),
  }
}

/**
 * The user message for the tasks of this session, after `directStart` started
 * the parts. Null without such tasks.
 */
export function ownTasksMessage(work: PickedWork): string | null {
  if (work.own.length === 0) return null
  return [
    'Do these tasks yourself in this session, one after the other. Do not start sub-sessions for them:',
    numbered(work.own),
    'Jean already started these other tasks in sub-sessions. Do not do them or start them again, and do not change their files while they run:',
    work.parallel.map(({ task }) => `- ${task}`).join('\n'),
    'Jean sends you all their results in one message when the last one ends. Do not wait or poll for them. If a task of this session needs these results, changes the same files, or changes the branch (merge, commit, PR), do it after that message: say that it waits, and end your turn.',
    ...leftOut(work),
  ].join('\n\n')
}

/**
 * The user message for the picked tasks. `parallel` tasks go to one
 * sub-session each, `own` tasks stay in this session. It also says what the
 * user left out, so that the session does not start it or do work twice.
 */
export function planMessage(work: PickedWork): string {
  const { answer, parallel, own, review } = work
  const blocks = answer ? [answer] : []

  if (parallel.length > 0) {
    const models = parallel.map(({ agent }) => describeAgent(agent))
    const useModels =
      new Set(models).size === 1
        ? `Use ${models[0]} for every target.`
        : `Use these models: ${models.map((model, index) => `part ${index + 1}: ${model}`).join('; ')}.`
    blocks.push(
      'Run these parts in parallel:',
      numbered(parallel.map(({ task }) => task)),
      `Start them with one Jean MCP \`delegate_task\` call, one target per part. ${useModels} List the files of each part, so that all parts can edit. Use absolute paths for files outside this worktree.`,
      ...reviewSteps(review)
    )
  }
  if (own.length > 0) {
    blocks.push(
      parallel.length > 0
        ? 'Do these tasks yourself in this session, not in a sub-session. Do a task before you start the parts if a part needs its result. Do the other tasks after the results arrive:'
        : 'Do these tasks yourself in this session, one after the other. Do not start sub-sessions for them:',
      numbered(own)
    )
  }
  if (answer && parallel.length + own.length > 0) {
    blocks.push(
      'Do each item only once, also when an answer and a task describe the same work. If an answer changes a task or makes it unnecessary, change or drop that task. If a task needs work from an answer, do that work first.'
    )
  }
  blocks.push(...leftOut(work))
  return blocks.join('\n\n')
}

/**
 * `text` with the tasks as a readable list. For messages without the card, where
 * the block would show as code.
 */
export function nextStepsAsText(text: string): string {
  const tasks = splitParallelPlan(text)?.tasks
  if (!tasks) return text
  const items = tasks.map(task => {
    const { title, detail } = splitPart(task.text)
    return `- ${title}${detail && `: ${detail}`}${task.own ? ' (this session)' : ''}`
  })
  return text.replace(BLOCK_RE, () =>
    ['**Next steps**', '', ...items].join('\n')
  )
}

/** A typed answer: "2", "1, 3", "1 and 2", "2. List", "option 1: but later" */
const TYPED_ANSWER_RE =
  /^\s*(?:option\s+)?\d{1,2}\s*(?:$|[.,):;&+]|(?:and\s+)?\d)/i

/**
 * True when `reply`, the next user message, answers the questions of a message
 * or starts its tasks.
 */
export function nextStepsUsed(
  questions: InlineQuestion[],
  tasks: PlanTask[],
  reply: string
): boolean {
  return (
    (questions.length > 0 && TYPED_ANSWER_RE.test(reply)) ||
    questions.some(q =>
      q.options.some((option, index) =>
        reply.includes(`${q.question}\n${index + 1}. ${option}`)
      )
    ) ||
    (tasks.length > 0 && parseParallelStart(reply) !== null) ||
    tasks.some(({ text }) => reply.includes(text))
  )
}
