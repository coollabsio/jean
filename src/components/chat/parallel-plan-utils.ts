import type { ParallelReviewMode } from '@/types/preferences'

/** The recap's `parallel` block: one independent part of the open work per line. */
const BLOCK_RE = /^```parallel[ \t]*\n([\s\S]*?)\n```[ \t]*$/m
const FILES_RE = /\s+\(?Files?: .*$/
const MARKER_RE = /^\s*(?:[-*]|\d{1,2}[.)])\s+/

export interface ParallelPlan {
  parts: string[]
  /** The text without the block */
  rest: string
}

/** The proposed parts in `text`. Null without a block of 2 or more parts. */
export function splitParallelPlan(text: string): ParallelPlan | null {
  const match = BLOCK_RE.exec(text)
  if (!match) return null
  const parts = (match[1] ?? '')
    .split('\n')
    .map(line => line.replace(MARKER_RE, '').trim())
    .filter(Boolean)
  if (parts.length < 2) return null
  const before = text.slice(0, match.index).trimEnd()
  const after = text.slice(match.index + match[0].length).trimStart()
  return { parts, rest: [before, after].filter(Boolean).join('\n\n') }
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

export const PARALLEL_REVIEW_MODES: readonly {
  value: ParallelReviewMode
  label: string
  /** Next to the start button */
  summary: string
  description: string
}[] = [
  {
    value: 'off',
    label: 'Off',
    summary: 'No review',
    description: 'Only run the checks',
  },
  {
    value: 'parent',
    label: 'Parent session',
    summary: 'Parent reviews',
    description: 'Reviews all parts together',
  },
  {
    value: 'sub_sessions',
    label: 'Sub-sessions',
    summary: 'Sub-sessions review',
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

/**
 * The user message that makes the session start one sub-session per part and
 * says who reviews the results.
 */
export function parallelPlanMessage(
  parts: string[],
  /** One per part */
  agents: DelegateAgent[],
  review: ParallelReview,
  /** The user's answer to the questions of the same message */
  answer = ''
): string {
  const models = agents.map(describeAgent)
  const useModels =
    new Set(models).size === 1
      ? `Use ${models[0]} for every target.`
      : `Use these models: ${models.map((model, index) => `part ${index + 1}: ${model}`).join('; ')}.`
  return [
    ...(answer
      ? [
          answer,
          'Do first what the parts depend on. If an answer changes a part or makes it unnecessary, change or drop that part. Do the rest after you start the parts.',
        ]
      : []),
    'Run these parts in parallel:',
    parts.map((part, index) => `${index + 1}. ${part}`).join('\n'),
    `Start them with one Jean MCP \`delegate_task\` call, one target per part. ${useModels} List the files of each part, so that all parts can edit. Use absolute paths for files outside this worktree.`,
    ...reviewSteps(review),
  ].join('\n\n')
}
