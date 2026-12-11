import type { QueryClient } from '@tanstack/react-query'
import { startBackgroundPromptSession } from '@/lib/jean-review'
import { getModelImpliedBackend } from '@/lib/model-utils'
import { resolveDefaultModelForBackend } from '@/lib/session-defaults'
import { getMagicPreferences } from '@/services/magic'
import type { ExecutionMode } from '@/types/chat'
import type {
  AppPreferences,
  CliBackend,
  MagicCommand,
} from '@/types/preferences'
import type { Project, Worktree } from '@/types/projects'

export type CustomMagicWorktree = Pick<
  Worktree,
  'id' | 'path' | 'branch' | 'base_branch' | 'base_remote'
> &
  Partial<Pick<Worktree, 'pr_number' | 'pr_url'>>

export type CustomMagicProject = Pick<
  Project,
  'name' | 'default_branch' | 'default_backend' | 'default_provider'
>

export type MagicTemplateVars = Partial<
  Record<
    | 'branch'
    | 'base_branch'
    | 'project'
    | 'worktree_path'
    | 'pr_number'
    | 'pr_url',
    string | number | null
  >
>

const TEMPLATE_KEYS = new Set([
  'branch',
  'base_branch',
  'project',
  'worktree_path',
  'pr_number',
  'pr_url',
])

/**
 * Fill `{branch} {base_branch} {project} {worktree_path} {pr_number} {pr_url}`
 * in a custom command prompt. A known placeholder without a value becomes an
 * empty string. Unknown placeholders stay as written.
 */
export function renderMagicTemplate(
  prompt: string,
  vars: MagicTemplateVars
): string {
  return prompt.replace(/\{(\w+)\}/g, (match, key: string) =>
    TEMPLATE_KEYS.has(key)
      ? String(vars[key as keyof MagicTemplateVars] ?? '')
      : match
  )
}

/**
 * Template values for a worktree. `base_branch` is the remote ref, as the
 * review prompts use it: `${base_remote}/${base_branch}`, with fallbacks
 * `origin` and the project default branch, then `main`.
 */
export function magicTemplateVars(
  worktree: CustomMagicWorktree,
  project: CustomMagicProject | null | undefined
): MagicTemplateVars {
  const baseBranch = worktree.base_branch || project?.default_branch || 'main'
  return {
    branch: worktree.branch,
    base_branch: `${worktree.base_remote || 'origin'}/${baseBranch}`,
    project: project?.name,
    worktree_path: worktree.path,
    pr_number: worktree.pr_number,
    pr_url: worktree.pr_url,
  }
}

export interface CustomMagicRunConfig {
  backend: CliBackend
  model: string
  provider: string | null
  effortLevel: string | undefined
  executionMode: ExecutionMode
}

/**
 * Backend/model/effort/mode for a new-session run: the command's own values,
 * else the defaults a new session in this project gets. Mode defaults to plan.
 */
export function resolveCustomMagicRun(
  command: MagicCommand,
  project: CustomMagicProject | null | undefined,
  preferences: AppPreferences | undefined
): CustomMagicRunConfig {
  const backend = (command.backend ??
    getModelImpliedBackend(command.model) ??
    project?.default_backend ??
    preferences?.default_backend ??
    'claude') as CliBackend
  const model =
    command.model || resolveDefaultModelForBackend(backend, preferences)
  const provider =
    backend === 'claude'
      ? (project?.default_provider ?? preferences?.default_provider ?? null)
      : null
  return {
    backend,
    model,
    provider,
    effortLevel: command.reasoning_effort ?? undefined,
    executionMode: command.mode ?? 'plan',
  }
}

/** `magic-command` detail for a custom command sent to the open session. */
export interface CustomMagicCommandDetail {
  command: 'custom'
  commandId: string
  worktreeId: string
  prompt: string
  executionMode: ExecutionMode
  /** Set by the ChatWindow that sent the prompt. */
  handled: boolean
}

/**
 * Ask the open ChatWindow to send the prompt in its active session.
 * Dispatch is synchronous, so `handled` is false when no ChatWindow with an
 * active session of this worktree is listening.
 */
function sendToCurrentSession(
  detail: Omit<CustomMagicCommandDetail, 'command' | 'handled'>
): boolean {
  const eventDetail: CustomMagicCommandDetail = {
    command: 'custom',
    handled: false,
    ...detail,
  }
  window.dispatchEvent(
    new CustomEvent('magic-command', { detail: eventDetail })
  )
  return eventDetail.handled
}

export type CustomMagicRunResult =
  | { target: 'current_session' }
  | { target: 'new_session'; sessionId: string }

export async function runCustomMagicCommand({
  command,
  worktree,
  project,
  preferences: rawPreferences,
  queryClient,
}: {
  command: MagicCommand
  worktree: CustomMagicWorktree
  project: CustomMagicProject | null | undefined
  preferences?: AppPreferences
  queryClient: QueryClient
}): Promise<CustomMagicRunResult> {
  const prompt = renderMagicTemplate(
    command.prompt,
    magicTemplateVars(worktree, project)
  )
  const executionMode = command.mode ?? 'plan'

  if (
    command.target === 'current_session' &&
    sendToCurrentSession({
      commandId: command.id,
      worktreeId: worktree.id,
      prompt,
      executionMode,
    })
  ) {
    return { target: 'current_session' }
  }

  const preferences = await getMagicPreferences(
    queryClient,
    { worktreeId: worktree.id },
    rawPreferences
  )
  const run = resolveCustomMagicRun(command, project, preferences)
  const sessionId = await startBackgroundPromptSession({
    worktreeId: worktree.id,
    worktreePath: worktree.path,
    name: command.name,
    prompt,
    ...run,
    preferences,
    queryClient,
  })
  return { target: 'new_session', sessionId }
}
