import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@/test/test-utils'
import type { EffectiveMagicCommand } from '@/services/magic'
import type { MagicCommand } from '@/types/preferences'
import { MagicCommandsSection } from './MagicCommandsSection'
import { validateMagicCommand } from './magic-command-draft'

const patchMock = vi.fn()
let globalCommandsMock: MagicCommand[] = []

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: { custom_magic_commands: globalCommandsMock },
  }),
  usePatchPreferences: () => ({ mutate: patchMock }),
}))

const runner = {
  backends: ['claude' as const, 'codex' as const],
  getModelOptions: (backend: string) =>
    backend === 'codex'
      ? [{ value: 'gpt-6', label: 'GPT 6' }]
      : [{ value: 'sonnet', label: 'Sonnet' }],
  getReasoning: () => undefined,
}

function projectWrites() {
  return {
    applyPatch: vi.fn(),
    resetValue: vi.fn(),
    setReviewConfigs: vi.fn(),
    upsertCommand: vi.fn(),
    deleteCommand: vi.fn(),
  }
}

const jeanCommand: EffectiveMagicCommand = {
  id: 'write-tests',
  name: 'Write tests',
  prompt: 'Write tests for {branch}',
  target: 'current_session',
  mode: 'plan',
  backend: null,
  model: null,
  reasoning_effort: null,
  source: 'jean_json',
}

beforeEach(() => {
  patchMock.mockReset()
  globalCommandsMock = []
})

describe('validateMagicCommand', () => {
  it('requires a name and a prompt', () => {
    expect(validateMagicCommand({ name: ' ', prompt: '' })).toEqual({
      name: 'Name is required',
      prompt: 'Prompt is required',
    })
    expect(validateMagicCommand({ name: 'Ship', prompt: 'Go' })).toEqual({})
  })
})

describe('MagicCommandsSection', () => {
  it('does not save a new command without a name and prompt', async () => {
    const user = userEvent.setup()
    render(<MagicCommandsSection runner={runner} />)

    await user.click(screen.getByRole('button', { name: 'New command' }))
    await user.click(screen.getByRole('button', { name: 'Save command' }))

    expect(screen.getByText('Name is required')).toBeInTheDocument()
    expect(screen.getByText('Prompt is required')).toBeInTheDocument()
    expect(patchMock).not.toHaveBeenCalled()
  })

  it('appends a new global command with a generated id', async () => {
    const user = userEvent.setup()
    globalCommandsMock = [{ ...jeanCommand, id: 'existing' }]
    render(<MagicCommandsSection runner={runner} />)

    await user.click(screen.getByRole('button', { name: 'New command' }))
    await user.type(screen.getByLabelText('Name'), '  Ship it ')
    await user.type(screen.getByLabelText('Prompt'), 'Ship {{branch}')
    await user.click(screen.getByRole('button', { name: 'Save command' }))

    const saved = patchMock.mock.calls[0]?.[0].custom_magic_commands
    expect(saved).toHaveLength(2)
    expect(saved[0].id).toBe('existing')
    expect(saved[1]).toMatchObject({
      name: 'Ship it',
      prompt: 'Ship {branch}',
      target: 'new_session',
      mode: 'plan',
      backend: null,
    })
    expect(saved[1].id).toMatch(/[0-9a-f-]{36}/)
  })

  it('copies a jean.json command to the project with the same id', async () => {
    const user = userEvent.setup()
    const writes = projectWrites()
    render(
      <MagicCommandsSection
        runner={runner}
        project={{ writes, commands: [jeanCommand] }}
      />
    )

    const row = screen.getByTestId('magic-command-write-tests')
    expect(
      within(row).queryByRole('button', { name: 'Edit Write tests' })
    ).toBeNull()
    await user.click(
      within(row).getByRole('button', { name: /Customize locally/ })
    )

    expect(writes.upsertCommand).toHaveBeenCalledWith({
      id: 'write-tests',
      name: 'Write tests',
      prompt: 'Write tests for {branch}',
      target: 'current_session',
      mode: 'plan',
      backend: null,
      model: null,
      reasoning_effort: null,
    })
  })

  it('edits and deletes project commands but not global ones', async () => {
    const user = userEvent.setup()
    const writes = projectWrites()
    render(
      <MagicCommandsSection
        runner={runner}
        project={{
          writes,
          commands: [
            { ...jeanCommand, id: 'local', name: 'Local', source: 'project' },
            { ...jeanCommand, id: 'global', name: 'Global', source: 'global' },
          ],
        }}
      />
    )

    const globalRow = screen.getByTestId('magic-command-global')
    expect(within(globalRow).queryAllByRole('button')).toHaveLength(0)

    await user.click(screen.getByRole('button', { name: 'Delete Local' }))
    expect(writes.deleteCommand).toHaveBeenCalledWith('local')

    await user.click(screen.getByRole('button', { name: 'Edit Local' }))
    await user.clear(screen.getByLabelText('Name'))
    await user.type(screen.getByLabelText('Name'), 'Renamed')
    await user.click(screen.getByRole('button', { name: 'Save command' }))
    expect(writes.upsertCommand).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'local', name: 'Renamed' })
    )
    expect(patchMock).not.toHaveBeenCalled()
  })
})
