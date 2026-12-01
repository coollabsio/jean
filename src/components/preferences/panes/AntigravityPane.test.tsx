import userEvent from '@testing-library/user-event'
import { fireEvent, render, screen } from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as ReactQuery from '@tanstack/react-query'
import { AntigravityPane } from './AntigravityPane'

const patchMutate = vi.fn()
const installMutate = vi.fn()
const uninstallMutate = vi.fn()
const openLogin = vi.fn()
const authRefetch = vi.fn()

interface AuthData {
  authenticated: boolean
  error?: string | null
  timedOut?: boolean
}
let authData: AuthData = { authenticated: true }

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
  usePreferences: () => ({
    data: {
      antigravity_cli_source: 'jean',
      selected_antigravity_model: 'antigravity/auto',
    },
  }),
  usePatchPreferences: () => ({ mutate: patchMutate }),
}))

vi.mock('@/services/antigravity-cli', () => ({
  antigravityCliQueryKeys: { all: ['antigravity-cli'] },
  useAntigravityCliStatus: () => ({
    data: { installed: true, version: '0.54.4', path: '/managed/antigravity' },
  }),
  useAntigravityCliAuth: () => ({
    data: authData,
    isFetching: false,
    refetch: authRefetch,
  }),
  useAvailableAntigravityModels: () => ({
    data: [{ id: 'auto', label: 'Auto' }],
  }),
  useAvailableAntigravityVersions: () => ({
    data: [
      { version: '0.54.4', prerelease: false },
      { version: '0.55.0-preview', prerelease: true },
    ],
    isFetching: false,
  }),
  useAntigravityPathDetection: () => ({
    data: {
      found: true,
      path: '/usr/local/bin/antigravity',
      version: '0.53.0',
    },
    isLoading: false,
    refetch: vi.fn(),
  }),
  useInstallAntigravityCli: () => ({ mutate: installMutate, isPending: false }),
  useUninstallAntigravityCli: () => ({
    mutate: uninstallMutate,
    isPending: false,
  }),
}))

beforeAll(() => {
  HTMLElement.prototype.hasPointerCapture = vi.fn(() => false)
  HTMLElement.prototype.setPointerCapture = vi.fn()
  HTMLElement.prototype.releasePointerCapture = vi.fn()
  HTMLElement.prototype.scrollIntoView = vi.fn()
})

describe('AntigravityPane', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authData = { authenticated: true }
  })

  it('saves a custom model absent from the CLI list', () => {
    render(<AntigravityPane />)
    const input = screen.getByRole('textbox', { name: 'Custom model' })
    fireEvent.change(input, { target: { value: 'gemini-future' } })
    fireEvent.blur(input)

    expect(patchMutate).toHaveBeenCalledWith({
      selected_antigravity_model: 'antigravity/gemini-future',
    })
  })

  it('shows Jean-managed and system PATH sources', async () => {
    const user = userEvent.setup()
    render(<AntigravityPane />)

    expect(
      screen.getByRole('combobox', { name: 'Antigravity CLI source' })
    ).toHaveTextContent('Jean managed')
    await user.click(
      screen.getByRole('combobox', { name: 'Antigravity CLI source' })
    )
    expect(screen.getByRole('option', { name: /System PATH/ })).toHaveAttribute(
      'title',
      expect.stringContaining('/usr/local/bin/antigravity')
    )
  })

  it('installs the selected stable managed version', () => {
    render(<AntigravityPane />)

    fireEvent.click(screen.getByRole('button', { name: 'Install version' }))

    expect(installMutate).toHaveBeenCalledWith('0.54.4')
    expect(screen.queryByText('0.55.0-preview')).not.toBeInTheDocument()
  })

  it('persists PATH source selection', async () => {
    const user = userEvent.setup()
    render(<AntigravityPane />)

    await user.click(
      screen.getByRole('combobox', { name: 'Antigravity CLI source' })
    )
    await user.click(screen.getByRole('option', { name: /System PATH/ }))

    expect(patchMutate).toHaveBeenCalledWith(
      { antigravity_cli_source: 'path' },
      expect.any(Object)
    )
  })

  it('opens the selected Antigravity binary in the interactive login terminal', () => {
    render(<AntigravityPane />)

    fireEvent.click(screen.getByRole('button', { name: 'Sign in again' }))

    expect(openLogin).toHaveBeenCalledWith(
      'antigravity',
      '/managed/antigravity',
      [],
      'login'
    )
  })

  it('reports a timed-out auth check separately from being signed out', () => {
    authData = {
      authenticated: false,
      error: 'Antigravity CLI status check timed out',
      timedOut: true,
    }

    render(<AntigravityPane />)

    expect(screen.getByText(/Auth check timed out/)).toBeInTheDocument()
    expect(screen.queryByText(/Not authenticated/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument()
  })

  it('retries a timed-out auth check without opening login', () => {
    authData = {
      authenticated: false,
      error: 'Antigravity CLI status check timed out',
      timedOut: true,
    }

    render(<AntigravityPane />)
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))

    expect(authRefetch).toHaveBeenCalled()
    expect(openLogin).not.toHaveBeenCalled()
  })

  it('still reports a genuine signed-out state', () => {
    authData = {
      authenticated: false,
      error: 'Please sign in',
      timedOut: false,
    }

    render(<AntigravityPane />)

    expect(
      screen.getByText(/Not authenticated · Please sign in/)
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Retry' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument()
  })
})
