import userEvent from '@testing-library/user-event'
import { fireEvent, render, screen } from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as ReactQuery from '@tanstack/react-query'
import { CopilotPane } from './CopilotPane'

const patchMutate = vi.fn()
const installMutate = vi.fn()
const uninstallMutate = vi.fn()
const openLogin = vi.fn()
const pathRefetch = vi.fn()

let statusData = {
  installed: true,
  version: '1.0.4',
  path: '/managed/copilot',
}
let preferencesData: {
  copilot_cli_source: string
  selected_copilot_model: string
} = {
  copilot_cli_source: 'jean',
  selected_copilot_model: 'copilot/auto',
}
let modelsData: { id: string; label: string }[] | undefined
let installPending = false
let progressData: { stage: string; message: string; percent: number } | null =
  null

vi.mock('@/store/ui-store', () => ({
  useUIStore: (
    selector: (state: { openCliLoginModal: typeof openLogin }) => unknown
  ) => selector({ openCliLoginModal: openLogin }),
}))

vi.mock('@tanstack/react-query', async importOriginal => ({
  ...(await importOriginal<typeof ReactQuery>()),
  useQueryClient: () => ({ invalidateQueries: vi.fn() }),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({ data: preferencesData }),
  usePatchPreferences: () => ({ mutate: patchMutate }),
}))

vi.mock('@/services/copilot-cli', () => ({
  COPILOT_FALLBACK_MODELS: [{ id: 'auto', label: 'Auto', isDefault: true }],
  copilotCliQueryKeys: { all: ['copilot-cli'] },
  useCopilotCliStatus: () => ({ data: statusData, isLoading: false }),
  useAvailableCopilotModels: () => ({ data: modelsData }),
  useAvailableCopilotVersions: () => ({
    data: [
      {
        version: '1.0.5-beta.1',
        tagName: 'v1.0.5-beta.1',
        publishedAt: '',
        prerelease: true,
      },
      {
        version: '1.0.4',
        tagName: 'v1.0.4',
        publishedAt: '',
        prerelease: false,
      },
      {
        version: '1.0.3',
        tagName: 'v1.0.3',
        publishedAt: '',
        prerelease: false,
      },
    ],
  }),
  useCopilotInstallProgress: () => [progressData, vi.fn()],
  useCopilotPathDetection: () => ({
    data: { found: true, path: '/usr/local/bin/copilot', version: '1.0.2' },
    isFetching: false,
    refetch: pathRefetch,
  }),
  useInstallCopilotCli: () => ({
    mutate: installMutate,
    isPending: installPending,
  }),
  useUninstallCopilotCli: () => ({ mutate: uninstallMutate, isPending: false }),
}))

beforeAll(() => {
  HTMLElement.prototype.hasPointerCapture = vi.fn(() => false)
  HTMLElement.prototype.setPointerCapture = vi.fn()
  HTMLElement.prototype.releasePointerCapture = vi.fn()
  HTMLElement.prototype.scrollIntoView = vi.fn()
})

describe('CopilotPane', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    statusData = {
      installed: true,
      version: '1.0.4',
      path: '/managed/copilot',
    }
    preferencesData = {
      copilot_cli_source: 'jean',
      selected_copilot_model: 'copilot/auto',
    }
    modelsData = undefined
    installPending = false
    progressData = null
  })

  it('persists PATH source selection', async () => {
    const user = userEvent.setup()
    render(<CopilotPane />)

    await user.click(
      screen.getByRole('combobox', { name: 'Copilot CLI source' })
    )
    await user.click(screen.getByRole('option', { name: /System PATH/ }))

    expect(patchMutate).toHaveBeenCalledWith(
      { copilot_cli_source: 'path' },
      expect.any(Object)
    )
  })

  it('installs the latest release by default when Copilot is not installed', () => {
    statusData = { installed: false, version: '', path: '' }
    render(<CopilotPane />)

    expect(screen.queryByRole('button', { name: 'Uninstall' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))

    expect(installMutate).toHaveBeenCalledWith('latest')
  })

  it('offers only stable releases in the version picker', () => {
    render(<CopilotPane />)

    const select = screen.getByRole('combobox', { name: 'Version' })
    expect(
      Array.from(select.querySelectorAll('option')).map(option => option.value)
    ).toEqual(['latest', '1.0.4', '1.0.3'])
  })

  it('installs a picked version', () => {
    statusData = { installed: false, version: '', path: '' }
    render(<CopilotPane />)

    fireEvent.change(screen.getByRole('combobox', { name: 'Version' }), {
      target: { value: '1.0.3' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))

    expect(installMutate).toHaveBeenCalledWith('1.0.3')
  })

  it('updates to latest and uninstalls an installed managed CLI', () => {
    render(<CopilotPane />)

    fireEvent.click(screen.getByRole('button', { name: 'Update' }))
    fireEvent.click(screen.getByRole('button', { name: 'Uninstall' }))

    expect(installMutate).toHaveBeenCalledWith('latest')
    expect(uninstallMutate).toHaveBeenCalledTimes(1)
  })

  it('shows install progress while installing', () => {
    installPending = true
    progressData = {
      stage: 'downloading',
      message: 'Downloading Copilot CLI…',
      percent: 40,
    }
    render(<CopilotPane />)

    expect(screen.getByText('Downloading Copilot CLI…')).toBeInTheDocument()
  })

  it('refreshes PATH detection when the PATH source is selected', () => {
    preferencesData = { ...preferencesData, copilot_cli_source: 'path' }
    render(<CopilotPane />)

    expect(
      screen.getByText('Using /usr/local/bin/copilot · 1.0.2')
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }))

    expect(pathRefetch).toHaveBeenCalledTimes(1)
  })

  it('runs copilot login from the installed binary', () => {
    render(<CopilotPane />)

    fireEvent.click(screen.getByRole('button', { name: 'Login' }))

    expect(openLogin).toHaveBeenCalledWith(
      'copilot',
      '/managed/copilot',
      ['login'],
      'login',
      undefined,
      undefined
    )
  })

  it('hides login until a Copilot CLI source is installed', () => {
    statusData = { installed: false, version: '', path: '' }
    render(<CopilotPane />)

    expect(
      screen.getByText('Select an installed Copilot CLI source first.')
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Login' })).toBeNull()
  })

  it('lists models reported by the CLI under the copilot/ namespace', () => {
    modelsData = [
      { id: 'auto', label: 'Auto' },
      { id: 'gpt-5.3-codex', label: 'GPT-5.3-Codex' },
    ]
    render(<CopilotPane />)

    const select = screen.getByRole('combobox', { name: 'Default model' })
    expect(
      Array.from(select.querySelectorAll('option')).map(option => option.value)
    ).toEqual(['copilot/auto', 'copilot/gpt-5.3-codex'])
  })

  it('patches the default model when another model is selected', () => {
    modelsData = [
      { id: 'auto', label: 'Auto' },
      { id: 'gpt-5.3-codex', label: 'GPT-5.3-Codex' },
    ]
    render(<CopilotPane />)

    fireEvent.change(screen.getByRole('combobox', { name: 'Default model' }), {
      target: { value: 'copilot/gpt-5.3-codex' },
    })

    expect(patchMutate).toHaveBeenCalledWith({
      selected_copilot_model: 'copilot/gpt-5.3-codex',
    })
  })

  it('keeps a saved model selected before the CLI lists it', () => {
    preferencesData = {
      ...preferencesData,
      selected_copilot_model: 'copilot/claude-sonnet-4.6',
    }
    render(<CopilotPane />)

    expect(screen.getByRole('combobox', { name: 'Default model' })).toHaveValue(
      'copilot/claude-sonnet-4.6'
    )
  })
})
