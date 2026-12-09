import userEvent from '@testing-library/user-event'
import { fireEvent, render, screen } from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as ReactQuery from '@tanstack/react-query'
import { KiroPane } from './KiroPane'

const patchMutate = vi.fn()
const installMutate = vi.fn()
const updateMutate = vi.fn()
const uninstallMutate = vi.fn()
const openLogin = vi.fn()
const authRefetch = vi.fn()
const pathRefetch = vi.fn()

interface AuthData {
  authenticated: boolean
  error?: string | null
  timedOut?: boolean
}
let authData: AuthData = { authenticated: true }
let statusData = {
  installed: true,
  version: '1.25.0',
  path: '/managed/kiro',
}
let preferencesData: {
  kiro_cli_source: string
  selected_kiro_model: string
  selected_kiro_agent?: string | null
} = {
  kiro_cli_source: 'jean',
  selected_kiro_model: 'kiro/auto',
}
let modelsData: { id: string; label: string }[] | undefined
let agentsData: { name: string; description?: string | null }[] | undefined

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

vi.mock('@/services/kiro-cli', () => ({
  KIRO_FALLBACK_MODELS: [
    { id: 'auto', label: 'Auto (task-routed)', isDefault: true },
  ],
  kiroCliQueryKeys: { all: ['kiro-cli'] },
  useKiroCliStatus: () => ({ data: statusData, isLoading: false }),
  useKiroCliAuth: () => ({
    data: authData,
    isLoading: false,
    isFetching: false,
    refetch: authRefetch,
  }),
  useAvailableKiroModels: () => ({ data: modelsData }),
  useAvailableKiroAgents: () => ({ data: agentsData }),
  useKiroPathDetection: () => ({
    data: { found: true, path: '/usr/local/bin/kiro', version: '1.24.0' },
    isFetching: false,
    refetch: pathRefetch,
  }),
  useInstallKiroCli: () => ({ mutate: installMutate, isPending: false }),
  useUpdateKiroCli: () => ({ mutate: updateMutate, isPending: false }),
  useUninstallKiroCli: () => ({ mutate: uninstallMutate, isPending: false }),
}))

beforeAll(() => {
  HTMLElement.prototype.hasPointerCapture = vi.fn(() => false)
  HTMLElement.prototype.setPointerCapture = vi.fn()
  HTMLElement.prototype.releasePointerCapture = vi.fn()
  HTMLElement.prototype.scrollIntoView = vi.fn()
})

describe('KiroPane', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authData = { authenticated: true }
    statusData = { installed: true, version: '1.25.0', path: '/managed/kiro' }
    preferencesData = {
      kiro_cli_source: 'jean',
      selected_kiro_model: 'kiro/auto',
    }
    modelsData = undefined
    agentsData = undefined
  })

  it('persists PATH source selection', async () => {
    const user = userEvent.setup()
    render(<KiroPane />)

    await user.click(screen.getByRole('combobox', { name: 'Kiro CLI source' }))
    await user.click(screen.getByRole('option', { name: /System PATH/ }))

    expect(patchMutate).toHaveBeenCalledWith(
      { kiro_cli_source: 'path' },
      expect.any(Object)
    )
  })

  it('installs the latest managed release when Kiro is not installed', () => {
    statusData = { installed: false, version: '', path: '' }
    render(<KiroPane />)

    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Install latest' }))

    expect(installMutate).toHaveBeenCalledTimes(1)
    expect(installMutate).toHaveBeenCalledWith('latest')
  })

  it('updates and removes an installed managed release', () => {
    render(<KiroPane />)

    expect(screen.queryByRole('button', { name: 'Install latest' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Update' }))
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))

    expect(updateMutate).toHaveBeenCalledTimes(1)
    expect(uninstallMutate).toHaveBeenCalledTimes(1)
    expect(installMutate).not.toHaveBeenCalled()
  })

  it('refreshes PATH detection when the PATH source is selected', () => {
    preferencesData = { ...preferencesData, kiro_cli_source: 'path' }
    render(<KiroPane />)

    expect(
      screen.getByText('Using /usr/local/bin/kiro · 1.24.0')
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }))

    expect(pathRefetch).toHaveBeenCalledTimes(1)
  })

  it('starts kiro login when signed out', () => {
    authData = { authenticated: false, error: null, timedOut: false }
    render(<KiroPane />)

    fireEvent.click(screen.getByRole('button', { name: 'Login' }))

    expect(openLogin).toHaveBeenCalledWith(
      'kiro',
      '/managed/kiro',
      ['login'],
      'login',
      undefined,
      undefined
    )
  })

  it('offers relogin once authenticated', () => {
    render(<KiroPane />)

    expect(screen.getByText('Authenticated')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Relogin' }))

    expect(openLogin).toHaveBeenCalledWith(
      'kiro',
      '/managed/kiro',
      ['login'],
      'login',
      undefined,
      undefined
    )
  })

  it('hides login until a Kiro CLI source is installed', () => {
    statusData = { installed: false, version: '', path: '' }
    render(<KiroPane />)

    expect(
      screen.getByText('Select an installed Kiro CLI source first.')
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Login' })).toBeNull()
  })

  it('retries a timed-out auth check without starting login', () => {
    authData = {
      authenticated: false,
      error: 'Kiro auth check timed out',
      timedOut: true,
    }
    render(<KiroPane />)

    expect(screen.getByText(/Auth check timed out/)).toBeInTheDocument()
    expect(screen.queryByText(/Not authenticated/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))

    expect(authRefetch).toHaveBeenCalledTimes(1)
    expect(openLogin).not.toHaveBeenCalled()
  })

  it('reports a genuine signed-out state with its error', () => {
    authData = {
      authenticated: false,
      error: 'No stored credentials',
      timedOut: false,
    }
    render(<KiroPane />)

    expect(
      screen.getByText('Not authenticated · No stored credentials')
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })

  it('lists models reported by the CLI', () => {
    modelsData = [
      { id: 'auto', label: 'auto' },
      { id: 'claude-sonnet-4.6', label: 'claude-sonnet-4.6' },
      { id: 'claude-opus-4.8', label: 'claude-opus-4.8' },
    ]
    render(<KiroPane />)

    const select = screen.getByRole('combobox', { name: 'Default model' })
    expect(
      Array.from(select.querySelectorAll('option')).map(option => option.value)
    ).toEqual(['kiro/auto', 'kiro/claude-sonnet-4.6', 'kiro/claude-opus-4.8'])
  })

  it('patches the default model when another model is selected', () => {
    modelsData = [
      { id: 'auto', label: 'auto' },
      { id: 'claude-opus-4.8', label: 'claude-opus-4.8' },
    ]
    render(<KiroPane />)

    fireEvent.change(screen.getByRole('combobox', { name: 'Default model' }), {
      target: { value: 'kiro/claude-opus-4.8' },
    })

    expect(patchMutate).toHaveBeenCalledWith({
      selected_kiro_model: 'kiro/claude-opus-4.8',
    })
  })

  it('keeps a saved model selected before the CLI lists it', () => {
    preferencesData = {
      ...preferencesData,
      selected_kiro_model: 'kiro/claude-opus-4.8',
    }
    render(<KiroPane />)

    expect(screen.getByRole('combobox', { name: 'Default model' })).toHaveValue(
      'kiro/claude-opus-4.8'
    )
  })

  it('lists discovered agents plus the default option', () => {
    agentsData = [
      { name: 'senp-developer', description: 'Ericsson developer agent' },
      { name: 'code-reviewer', description: 'Professional code reviewer' },
    ]
    render(<KiroPane />)

    const select = screen.getByRole('combobox', { name: 'Default agent' })
    expect(
      Array.from(select.querySelectorAll('option')).map(option => option.value)
    ).toEqual(['', 'senp-developer', 'code-reviewer'])
  })

  it('patches the selected agent when one is chosen', () => {
    agentsData = [{ name: 'code-reviewer', description: null }]
    render(<KiroPane />)

    fireEvent.change(screen.getByRole('combobox', { name: 'Default agent' }), {
      target: { value: 'code-reviewer' },
    })

    expect(patchMutate).toHaveBeenCalledWith({
      selected_kiro_agent: 'code-reviewer',
    })
  })

  it('clears the agent override when the default option is chosen', () => {
    agentsData = [{ name: 'code-reviewer', description: null }]
    preferencesData = {
      ...preferencesData,
      selected_kiro_agent: 'code-reviewer',
    }
    render(<KiroPane />)

    fireEvent.change(screen.getByRole('combobox', { name: 'Default agent' }), {
      target: { value: '' },
    })

    expect(patchMutate).toHaveBeenCalledWith({
      selected_kiro_agent: null,
    })
  })

  it('keeps a saved agent selectable before the CLI lists it', () => {
    preferencesData = {
      ...preferencesData,
      selected_kiro_agent: 'code-reviewer',
    }
    render(<KiroPane />)

    expect(screen.getByRole('combobox', { name: 'Default agent' })).toHaveValue(
      'code-reviewer'
    )
  })
})
