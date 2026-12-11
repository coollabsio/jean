import { QueryClient } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  magicTemplateVars,
  renderMagicTemplate,
  runCustomMagicCommand,
  type CustomMagicCommandDetail,
} from './custom-magic-command'
import { useChatStore } from '@/store/chat-store'
import type { AppPreferences, MagicCommand } from '@/types/preferences'

const invokeMock = vi.hoisted(() => vi.fn())
vi.mock('@/lib/transport', () => ({ invoke: invokeMock }))

const worktree = {
  id: 'wt-1',
  path: '/repo/wt',
  branch: 'feature/x',
  base_branch: 'develop',
  base_remote: 'upstream',
  pr_number: 42,
  pr_url: 'https://github.com/o/r/pull/42',
}
const project = {
  name: 'acme',
  default_branch: 'main',
  default_backend: 'codex',
  default_provider: null,
}
const preferences = {
  default_backend: 'claude',
  selected_model: 'sonnet',
  selected_codex_model: 'gpt-5.5',
} as unknown as AppPreferences

function command(overrides: Partial<MagicCommand> = {}): MagicCommand {
  return {
    id: 'cmd-1',
    name: 'Explain',
    prompt: 'Explain {branch} vs {base_branch}',
    target: 'new_session',
    ...overrides,
  }
}

function startArgs() {
  return invokeMock.mock.calls.find(
    ([name]) => name === 'start_background_investigation'
  )?.[1]
}

describe('renderMagicTemplate', () => {
  it('fills known placeholders', () => {
    expect(
      renderMagicTemplate(
        '{project}:{branch}@{worktree_path} PR {pr_number} {pr_url} base {base_branch}',
        magicTemplateVars(worktree, project)
      )
    ).toBe(
      'acme:feature/x@/repo/wt PR 42 https://github.com/o/r/pull/42 base upstream/develop'
    )
  })

  it('keeps unknown placeholders as written', () => {
    expect(
      renderMagicTemplate('{branch} {diff} {Branch}', { branch: 'b' })
    ).toBe('b {diff} {Branch}')
  })

  it('renders missing values as empty strings', () => {
    expect(
      renderMagicTemplate('PR #{pr_number} <{pr_url}>', { pr_number: null })
    ).toBe('PR # <>')
  })

  it('falls back to origin and the project default branch for base_branch', () => {
    const vars = magicTemplateVars(
      { id: 'wt', path: '/p', branch: 'b', base_branch: '', base_remote: '' },
      project
    )
    expect(vars.base_branch).toBe('origin/main')
  })
})

describe('runCustomMagicCommand', () => {
  beforeEach(() => {
    invokeMock.mockReset()
    invokeMock.mockImplementation(async (name: string) =>
      name === 'create_session' ? { id: 'new-session' } : null
    )
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('sends current_session commands to the listening session', async () => {
    const listener = vi.fn((event: Event) => {
      const detail = (event as CustomEvent<CustomMagicCommandDetail>).detail
      detail.handled = true
    })
    window.addEventListener('magic-command', listener)

    const result = await runCustomMagicCommand({
      command: command({ target: 'current_session', mode: 'build' }),
      worktree,
      project,
      preferences,
      queryClient: new QueryClient(),
    })

    window.removeEventListener('magic-command', listener)
    expect(result).toEqual({ target: 'current_session' })
    const detail = (listener.mock.calls[0]?.[0] as CustomEvent).detail
    expect(detail).toMatchObject({
      command: 'custom',
      commandId: 'cmd-1',
      worktreeId: 'wt-1',
      prompt: 'Explain feature/x vs upstream/develop',
      executionMode: 'build',
    })
    expect(invokeMock).not.toHaveBeenCalled()
  })

  it('opens a new session when no session takes a current_session command', async () => {
    const result = await runCustomMagicCommand({
      command: command({ target: 'current_session' }),
      worktree,
      project,
      preferences,
      queryClient: new QueryClient(),
    })

    expect(result).toEqual({ target: 'new_session', sessionId: 'new-session' })
    expect(invokeMock).toHaveBeenCalledWith(
      'create_session',
      expect.objectContaining({ worktreeId: 'wt-1', name: 'Explain' })
    )
    expect(startArgs()).toMatchObject({
      message: 'Explain feature/x vs upstream/develop',
      sessionId: 'new-session',
    })
  })

  it('defaults to plan mode and the project default backend and its model', async () => {
    await runCustomMagicCommand({
      command: command(),
      worktree,
      project,
      preferences,
      queryClient: new QueryClient(),
    })

    expect(startArgs()).toMatchObject({
      executionMode: 'plan',
      backend: 'codex',
      model: 'gpt-5.5',
      provider: null,
    })
    expect(useChatStore.getState().executionModes['new-session']).toBe('plan')
  })

  it("uses the command's own mode, backend, model, and effort", async () => {
    await runCustomMagicCommand({
      command: command({
        mode: 'yolo',
        backend: 'claude',
        model: 'opus',
        reasoning_effort: 'high',
      }),
      worktree,
      project,
      preferences,
      queryClient: new QueryClient(),
    })

    expect(startArgs()).toMatchObject({
      executionMode: 'yolo',
      backend: 'claude',
      model: 'opus',
      effortLevel: 'high',
    })
  })
})
