import { getFilename } from '@/lib/path-utils'
import type { WorktreeFile } from '@/types/chat'
import type { CliBackend } from '@/types/preferences'

/** Backends the Jean MCP `delegate_task` tool accepts as a target. */
export const DELEGATE_BACKENDS: ReadonlySet<CliBackend> = new Set([
  'claude',
  'codex',
  'cursor',
  'opencode',
  'pi',
  'commandcode',
  'grok',
  'kimi',
  'antigravity',
  'muse',
])

const MAX_MODELS = 8

export interface ModelMention {
  backend: CliBackend
  /** Text after the `@`: what the lead passes to `delegate_task` as `model` */
  value: string
  label: string
}

/**
 * `delegate_task` reads the backend from the model id. An id that does not
 * name its backend (OpenCode's `openai/gpt-5-codex`) gets a `<backend>:` prefix.
 */
export function delegateModelId(backend: CliBackend, value: string): string {
  return backend === 'claude' ||
    backend === 'codex' ||
    value.startsWith(`${backend}/`)
    ? value
    : `${backend}:${value}`
}

/**
 * Models with a word that starts with the query, as in `@opus` or `@gpt`.
 * One character matches too much, and `@` alone is for files.
 */
export function matchModelMentions(
  sections: readonly {
    backend: CliBackend
    options: readonly { value: string; label: string }[]
  }[],
  query: string
): ModelMention[] {
  const needle = query.toLowerCase()
  if (needle.length < 2) return []
  return sections
    .filter(section => DELEGATE_BACKENDS.has(section.backend))
    .flatMap(({ backend, options }) =>
      options
        .map(({ value, label }) => ({
          backend,
          value: delegateModelId(backend, value),
          label,
        }))
        // A mention ends at the first space
        .filter(({ value }) => !/\s/.test(value))
        .filter(({ value, label }) =>
          startsAWord(`${value} ${label}`.toLowerCase(), needle)
        )
    )
    .slice(0, MAX_MODELS)
}

function startsAWord(text: string, needle: string): boolean {
  for (let i = text.indexOf(needle); i >= 0; i = text.indexOf(needle, i + 1)) {
    if (i === 0 || !/[a-z0-9]/.test(text[i - 1] ?? '')) return true
  }
  return false
}

/** Models go first, unless a file has a name that starts with the query. */
export function modelsRankFirst(
  files: readonly WorktreeFile[],
  query: string
): boolean {
  const needle = query.toLowerCase()
  return !files.some(file =>
    getFilename(file.relative_path).toLowerCase().startsWith(needle)
  )
}
