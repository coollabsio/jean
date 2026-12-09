import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  handleCliAuthError,
  isCliAuthError,
  isCodexBubblewrapError,
  isLoginSlashCommand,
  loginArgsForBackend,
  openBackendLoginModal,
  rewriteCliAuthErrorMessage,
  rewriteCodexBubblewrapErrorMessage,
} from './cli-auth'
import { toast } from 'sonner'
import { invokeForOptionalServer } from '@/lib/transport'
import { useUIStore } from '@/store/ui-store'

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), message: vi.fn() },
}))

vi.mock('@/lib/transport', () => ({
  invokeForOptionalServer: vi.fn(),
}))

describe('isCliAuthError', () => {
  it('detects Claude not-logged-in guidance', () => {
    expect(isCliAuthError('Not logged in · Please run /login')).toBe(true)
  })

  it('detects headless /login unavailable message', () => {
    expect(isCliAuthError("/login isn't available in this environment.")).toBe(
      true
    )
  })

  it('detects codex re-auth prompts', () => {
    expect(
      isCliAuthError('Codex token expired. Run `codex` to log in again.')
    ).toBe(true)
  })

  it('ignores unrelated errors', () => {
    expect(isCliAuthError('worktree path already exists')).toBe(false)
    expect(isCliAuthError('network timeout')).toBe(false)
  })
})

describe('rewriteCliAuthErrorMessage', () => {
  it('does not recommend interactive /login in chat', () => {
    const msg = rewriteCliAuthErrorMessage(
      'Not logged in · Please run /login',
      'claude'
    )
    expect(msg.toLowerCase()).toContain('not authenticated')
    expect(msg.toLowerCase()).toContain('settings')
    expect(msg).toMatch(/not available in Jean chat/i)
  })
})

describe('isLoginSlashCommand', () => {
  it('matches bare /login only', () => {
    expect(isLoginSlashCommand('/login')).toBe(true)
    expect(isLoginSlashCommand('  /login  ')).toBe(true)
    expect(isLoginSlashCommand('/login please')).toBe(false)
    expect(isLoginSlashCommand('please /login')).toBe(false)
  })
})

describe('loginArgsForBackend', () => {
  it('uses auth login for modern Claude', () => {
    expect(loginArgsForBackend('claude', true)).toEqual(['auth', 'login'])
    expect(loginArgsForBackend('claude', false)).toEqual(['login'])
  })

  it('uses device-auth for codex and auth login for opencode', () => {
    expect(loginArgsForBackend('codex')).toEqual(['login', '--device-auth'])
    expect(loginArgsForBackend('opencode')).toEqual(['auth', 'login'])
  })

  it('uses the browser login subcommand for Muse', () => {
    expect(loginArgsForBackend('muse')).toEqual(['login'])
  })

  it('uses auth login for Devin', () => {
    expect(loginArgsForBackend('devin')).toEqual(['auth', 'login'])
  })
})

describe('isCodexBubblewrapError', () => {
  it('detects missing bubblewrap / bwrap sandbox errors', () => {
    expect(
      isCodexBubblewrapError(
        'bubblewrap is unavailable: no system bwrap was found on PATH'
      )
    ).toBe(true)
    expect(
      isCodexBubblewrapError(
        'Codex could not find bubblewrap on PATH. Install bubblewrap'
      )
    ).toBe(true)
    expect(isCodexBubblewrapError('network timeout')).toBe(false)
  })
})

describe('rewriteCodexBubblewrapErrorMessage', () => {
  it('suggests installing bubblewrap', () => {
    const msg = rewriteCodexBubblewrapErrorMessage('bwrap not found')
    expect(msg.toLowerCase()).toContain('bubblewrap')
    expect(msg).toContain('sudo apt install bubblewrap')
  })
})

describe('openBackendLoginModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useUIStore.getState().closeCliLoginModal()
    vi.mocked(invokeForOptionalServer).mockResolvedValue({
      installed: true,
      path: '/usr/local/bin/codex',
    })
  })

  it('checks status and opens the login terminal on the session server', async () => {
    await expect(openBackendLoginModal('codex', 'remote-1')).resolves.toBe(true)

    expect(invokeForOptionalServer).toHaveBeenCalledWith(
      'remote-1',
      'check_codex_cli_installed'
    )
    const state = useUIStore.getState()
    expect(state.cliLoginModalCommand).toBe('/usr/local/bin/codex')
    expect(state.cliLoginModalCommandArgs).toEqual(['login', '--device-auth'])
    expect(state.cliLoginModalServerId).toBe('remote-1')
  })

  it('stays local without a server', async () => {
    await openBackendLoginModal('codex')

    expect(invokeForOptionalServer).toHaveBeenCalledWith(
      undefined,
      'check_codex_cli_installed'
    )
    expect(useUIStore.getState().cliLoginModalServerId).toBeNull()
  })

  it('opens the login on the session server from the auth-error toast', async () => {
    handleCliAuthError('Not logged in', 'codex', 'remote-1')
    const options = vi.mocked(toast.error).mock.calls[0]?.[1] as unknown as {
      action: { onClick: () => void }
    }

    options.action.onClick()

    await vi.waitFor(() =>
      expect(useUIStore.getState().cliLoginModalServerId).toBe('remote-1')
    )
  })
})
