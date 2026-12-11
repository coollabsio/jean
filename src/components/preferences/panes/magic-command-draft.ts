import { generateId } from '@/lib/uuid'
import type {
  CliBackend,
  MagicCommand,
  MagicCommandTarget,
} from '@/types/preferences'
import type { getMagicPromptModelReasoning } from './magic-prompt-reasoning'

export type MagicCommandMode = 'plan' | 'build' | 'yolo'

export const MAGIC_COMMAND_VARIABLES = [
  { name: '{branch}', description: 'Worktree branch' },
  { name: '{base_branch}', description: 'Base branch (e.g. origin/main)' },
  { name: '{project}', description: 'Project name' },
  { name: '{worktree_path}', description: 'Worktree path on disk' },
  { name: '{pr_number}', description: 'Open PR number (empty if none)' },
  { name: '{pr_url}', description: 'Open PR URL (empty if none)' },
]

export const MAGIC_COMMAND_TARGET_LABELS: Record<MagicCommandTarget, string> = {
  new_session: 'New session',
  current_session: 'Current session',
}

export const MAGIC_COMMAND_MODE_LABELS: Record<MagicCommandMode, string> = {
  plan: 'Plan',
  build: 'Build',
  yolo: 'Full access',
}

/** Backend/model/reasoning options the editor offers (the review runner pickers). */
export interface MagicRunnerOptions {
  backends: CliBackend[]
  getModelOptions: (backend: string) => { value: string; label: string }[]
  getReasoning: (config: {
    backend: string
    model: string
  }) => ReturnType<typeof getMagicPromptModelReasoning>
}

export function newMagicCommand(): MagicCommand {
  return {
    id: generateId(),
    name: '',
    prompt: '',
    target: 'new_session',
    mode: 'plan',
    backend: null,
    model: null,
    reasoning_effort: null,
  }
}

export interface MagicCommandErrors {
  name?: string
  prompt?: string
}

export function validateMagicCommand(
  command: Pick<MagicCommand, 'name' | 'prompt'>
): MagicCommandErrors {
  const errors: MagicCommandErrors = {}
  if (!command.name.trim()) errors.name = 'Name is required'
  if (!command.prompt.trim()) errors.prompt = 'Prompt is required'
  return errors
}

/** Trim the name; a command without a backend uses the default model too. */
export function normalizeMagicCommand(command: MagicCommand): MagicCommand {
  const backend = command.backend || null
  return {
    ...command,
    name: command.name.trim(),
    backend,
    model: backend ? command.model || null : null,
    reasoning_effort: backend ? command.reasoning_effort || null : null,
  }
}
