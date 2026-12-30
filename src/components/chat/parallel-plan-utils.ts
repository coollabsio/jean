/** The recap's `parallel` block: one independent part of the open work per line. */
const BLOCK_RE = /^```parallel[ \t]*\n([\s\S]*?)\n```[ \t]*$/m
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

/** "F1: fix the lease" → title "F1", detail "fix the lease" */
export function splitPart(part: string): { title: string; detail: string } {
  const separator = part.indexOf(': ')
  return separator > 0
    ? { title: part.slice(0, separator), detail: part.slice(separator + 2) }
    : { title: part, detail: '' }
}

/** The user message that makes the session start one sub-session per part. */
export function parallelPlanMessage(
  parts: string[],
  model: string,
  reasoning: { type: 'effort' | 'thinking'; value: string } | null
): string {
  const level = reasoning
    ? ` and ${reasoning.type === 'thinking' ? 'thinkingLevel' : 'effortLevel'} \`${reasoning.value}\``
    : ''
  return [
    'Run these parts in parallel:',
    parts.map((part, index) => `${index + 1}. ${part}`).join('\n'),
    `Start them with one Jean MCP \`delegate_task\` call, one target per part. Use model \`${model}\`${level} for every target. List the files of each part, so that all parts can edit in this worktree. When the results arrive, review the changes together and run the checks.`,
  ].join('\n\n')
}
