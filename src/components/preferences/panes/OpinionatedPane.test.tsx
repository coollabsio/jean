import { describe, expect, it, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@/test/test-utils'
import { invoke, invokeForOptionalServer } from '@/lib/transport'
import { SettingsTargetProvider } from '@/lib/settings-target'
import { openExternal } from '@/lib/platform'
import { OpinionatedPane } from './OpinionatedPane'

vi.mock('@/lib/transport', () => {
  const invoke = vi.fn()
  return {
    invoke,
    invokeForOptionalServer: vi.fn(
      (_serverId: string | undefined, command: string, args?: unknown) =>
        invoke(command, args)
    ),
  }
})

vi.mock('@/lib/platform', () => ({
  openExternal: vi.fn(),
  getServerPlatform: () => 'linux',
  isServerWindows: () => false,
}))

const prefs = vi.hoisted(() => ({
  data: { opinionated_auto_update: ['caveman'] },
  patch: vi.fn(),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({ data: prefs.data }),
  usePatchPreferences: () => ({ mutate: prefs.patch }),
}))

vi.mock('sonner', () => ({
  toast: {
    loading: vi.fn(() => 'toast-id'),
    success: vi.fn(),
    error: vi.fn(),
  },
}))

describe('OpinionatedPane', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(invoke).mockImplementation(async command => {
      if (command === 'check_opinionated_plugin_status') {
        return {
          installed: true,
          version: 'codex',
          backends: [
            { id: 'claude', label: 'Claude', installed: false },
            { id: 'codex', label: 'Codex', installed: true },
            { id: 'opencode', label: 'OpenCode', installed: false },
            { id: 'cursor', label: 'Cursor', installed: true },
            { id: 'pi', label: 'Pi', installed: false },
            { id: 'commandcode', label: 'Command Code', installed: false },
            { id: 'grok', label: 'Grok', installed: false },
          ],
        }
      }
      if (command === 'uninstall_opinionated_plugin') {
        return 'Uninstalled'
      }
      throw new Error(`Unexpected command ${command}`)
    })
  })

  it('shows uninstall for installed skill packs and invokes uninstall command', async () => {
    const user = userEvent.setup()

    render(<OpinionatedPane />)

    await screen.findByRole('button', { name: /Superpowers/i })

    const superpowersLabel = screen.getByText('Superpowers')
    const superpowersRow = superpowersLabel.closest('.min-h-8')
    if (!superpowersRow) throw new Error('Expected Superpowers row')
    const superpowersUninstall = within(
      superpowersRow as HTMLElement
    ).getByRole('button', { name: /Uninstall/i })
    await user.click(superpowersUninstall)

    await waitFor(() => {
      expect(invoke).toHaveBeenCalledWith('uninstall_opinionated_plugin', {
        pluginName: 'superpowers',
      })
    })
  })

  it('adds and removes a plugin from the auto-update list', async () => {
    const user = userEvent.setup()

    render(<OpinionatedPane />)

    const superpowers = await screen.findByRole('switch', {
      name: 'Auto-update Superpowers',
    })
    const caveman = screen.getByRole('switch', { name: 'Auto-update Caveman' })
    expect(superpowers).not.toBeChecked()
    expect(caveman).toBeChecked()

    await user.click(superpowers)
    expect(prefs.patch).toHaveBeenLastCalledWith({
      opinionated_auto_update: ['caveman', 'superpowers'],
    })

    await user.click(caveman)
    expect(prefs.patch).toHaveBeenLastCalledWith({
      opinionated_auto_update: [],
    })
  })

  it('sends plugin commands to the server picked in Settings', async () => {
    const user = userEvent.setup()

    render(
      <SettingsTargetProvider serverId="devserver">
        <OpinionatedPane />
      </SettingsTargetProvider>
    )

    await screen.findByRole('button', { name: /Superpowers/i })
    const row = screen.getByText('Superpowers').closest('.min-h-8')
    if (!row) throw new Error('Expected Superpowers row')
    await user.click(
      within(row as HTMLElement).getByRole('button', { name: /Uninstall/i })
    )

    await waitFor(() => {
      expect(invokeForOptionalServer).toHaveBeenCalledWith(
        'devserver',
        'uninstall_opinionated_plugin',
        { pluginName: 'superpowers' }
      )
    })
    expect(invokeForOptionalServer).toHaveBeenCalledWith(
      'devserver',
      'check_opinionated_plugin_status',
      { pluginName: 'superpowers' }
    )
  })

  it('sorts plugins by name, whatever is installed', async () => {
    const installed = new Set(['tstack', 'superpowers'])
    vi.mocked(invoke).mockImplementation(async (command, args) => {
      if (command === 'check_opinionated_plugin_status') {
        return {
          installed: installed.has((args as { pluginName: string }).pluginName),
          version: null,
        }
      }
      throw new Error(`Unexpected command ${command}`)
    })

    render(<OpinionatedPane />)

    const section = (
      await screen.findByRole('heading', { name: 'AI backend skills' })
    ).closest('section')
    if (!section) throw new Error('Expected AI backend skills section')

    await waitFor(() => {
      const names = within(section)
        .getAllByText(/^(Caveman|Superpowers|pstack|tstack|Security Audit)$/)
        .map(el => el.textContent)
      expect(names).toEqual([
        'Caveman',
        'pstack',
        'Security Audit',
        'Superpowers',
        'tstack',
      ])
    })
  })

  it('offers pstack for every Jean AI backend', async () => {
    render(<OpinionatedPane />)

    const pstackLabel = await screen.findByText('pstack')
    const pstackCard = pstackLabel.closest('.min-h-8')?.parentElement
    if (!pstackCard) throw new Error('Expected pstack card')

    await userEvent.click(pstackLabel)

    expect(
      within(pstackCard as HTMLElement).getByText('Codex')
    ).toBeInTheDocument()
    expect(
      within(pstackCard as HTMLElement).getByText('Claude')
    ).toBeInTheDocument()
    expect(
      within(pstackCard as HTMLElement).getByText('Command Code')
    ).toBeInTheDocument()
    expect(
      within(pstackCard as HTMLElement).getByText('/poteto-mode')
    ).toBeInTheDocument()
    expect(
      within(pstackCard as HTMLElement).queryByText('/setup-pstack')
    ).not.toBeInTheDocument()
  })

  it('offers tstack for every Jean AI backend', async () => {
    render(<OpinionatedPane />)

    const tstackLabel = await screen.findByText('tstack')
    const tstackCard = tstackLabel.closest('.min-h-8')?.parentElement
    if (!tstackCard) throw new Error('Expected tstack card')

    await userEvent.click(tstackLabel)

    expect(
      within(tstackCard as HTMLElement).getByText('Codex')
    ).toBeInTheDocument()
    expect(
      within(tstackCard as HTMLElement).getByText('Claude')
    ).toBeInTheDocument()
    expect(
      within(tstackCard as HTMLElement).getByText('Command Code')
    ).toBeInTheDocument()
    expect(
      within(tstackCard as HTMLElement).getByText('council')
    ).toBeInTheDocument()
    expect(
      within(tstackCard as HTMLElement).getByText('full send')
    ).toBeInTheDocument()
  })

  it('offers Security Audit for every Jean AI backend', async () => {
    render(<OpinionatedPane />)

    const label = await screen.findByText('Security Audit')
    const card = label.closest('.min-h-8')?.parentElement
    if (!card) throw new Error('Expected Security Audit card')

    await userEvent.click(label)

    expect(within(card as HTMLElement).getByText('Codex')).toBeInTheDocument()
    expect(within(card as HTMLElement).getByText('Claude')).toBeInTheDocument()
    expect(
      within(card as HTMLElement).getByText('Command Code')
    ).toBeInTheDocument()
    expect(
      within(card as HTMLElement).getByText('security audit this codebase')
    ).toBeInTheDocument()

    await userEvent.click(
      within(card as HTMLElement).getByRole('button', { name: 'GitHub' })
    )
    expect(openExternal).toHaveBeenCalledWith(
      'https://github.com/cloudflare/security-audit-skill'
    )
  })

  it('shows opinionated skill installation status for each backend', async () => {
    render(<OpinionatedPane />)

    await screen.findByRole('button', { name: /Superpowers/i })

    const superpowersLabel = screen.getByText('Superpowers')
    const superpowersRow = superpowersLabel.closest('.min-h-8')
    if (!superpowersRow) throw new Error('Expected Superpowers row')

    await userEvent.click(
      within(superpowersRow as HTMLElement).getByText('Superpowers')
    )

    expect(screen.getByText('Backend status')).toBeInTheDocument()
    expect(screen.getByText('Claude')).toBeInTheDocument()
    expect(screen.getByText('Codex')).toBeInTheDocument()
    expect(screen.getByText('OpenCode')).toBeInTheDocument()
    expect(screen.getByText('Cursor')).toBeInTheDocument()
    expect(screen.getByText('Pi')).toBeInTheDocument()
    expect(screen.getByText('Command Code')).toBeInTheDocument()
    expect(screen.getByText('Grok')).toBeInTheDocument()
    expect(screen.getAllByText('Not installed').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Installed').length).toBeGreaterThan(0)
  })

  it('shows partial status when an installed skill pack is missing backends', async () => {
    render(<OpinionatedPane />)

    await screen.findByRole('button', { name: /Caveman/i })

    const cavemanLabel = screen.getByText('Caveman')
    const cavemanHeader = cavemanLabel.closest('.min-h-8')
    if (!cavemanHeader) throw new Error('Expected Caveman card header')

    expect(
      within(cavemanHeader as HTMLElement).getByText('Partial')
    ).toBeInTheDocument()
    expect(
      within(cavemanHeader as HTMLElement).getByText('Reinstall')
    ).toBeInTheDocument()
  })

  it('shows partial status when some backends have the pack but not all detected CLIs', async () => {
    vi.mocked(invoke).mockImplementation(async (command, args) => {
      const pluginName = (args as { pluginName?: string })?.pluginName
      if (command === 'check_opinionated_plugin_status') {
        if (pluginName === 'pstack') {
          return {
            installed: false,
            version: 'claude',
            backends: [
              { id: 'claude', label: 'Claude', installed: true },
              { id: 'codex', label: 'Codex', installed: false },
            ],
          }
        }
        return { installed: false, version: null, install_supported: true }
      }
      throw new Error(`Unexpected command ${command}`)
    })

    render(<OpinionatedPane />)

    const pstackLabel = await screen.findByText('pstack')
    const pstackHeader = pstackLabel.closest('.min-h-8')
    if (!pstackHeader) throw new Error('Expected pstack card header')

    await within(pstackHeader as HTMLElement).findByText('Partial')
    expect(
      within(pstackHeader as HTMLElement).getByText('Reinstall')
    ).toBeInTheDocument()
    expect(
      within(pstackHeader as HTMLElement).queryByText('Not installed')
    ).not.toBeInTheDocument()
  })

  it('groups recommended plugins into kind sections', async () => {
    render(<OpinionatedPane />)

    await screen.findByRole('button', { name: /RTK/i })

    expect(
      screen
        .getAllByRole('heading', { level: 4 })
        .map(heading => heading.textContent)
    ).toEqual(['System-wide (shell)', 'AI backend skills'])

    const shell = screen.getByRole('region', { name: 'System-wide (shell)' })
    expect(within(shell).getByText('RTK')).toBeInTheDocument()
    expect(within(shell).queryByText('Caveman')).not.toBeInTheDocument()

    const skills = screen.getByRole('region', { name: 'AI backend skills' })
    for (const name of [
      'Caveman',
      'Superpowers',
      'pstack',
      'tstack',
      'Security Audit',
    ]) {
      expect(within(skills).getByText(name)).toBeInTheDocument()
    }
    expect(within(skills).queryByText('RTK')).not.toBeInTheDocument()
  })

  it('keeps installed and not-installed rows on the same layout', async () => {
    vi.mocked(invoke).mockImplementation(async (command, args) => {
      const pluginName = (args as { pluginName?: string })?.pluginName
      if (command === 'check_opinionated_plugin_status') {
        if (pluginName === 'superpowers') {
          return {
            installed: true,
            version: 'claude, codex, opencode, cursor, pi, commandcode, grok',
            backends: [
              { id: 'claude', label: 'Claude', installed: false },
              { id: 'codex', label: 'Codex', installed: true },
            ],
          }
        }
        return { installed: false, version: null, install_supported: true }
      }
      throw new Error(`Unexpected command ${command}`)
    })

    render(<OpinionatedPane />)

    const superpowersLabel = await screen.findByText('Superpowers')
    const tstackLabel = screen.getByText('tstack')
    const superpowersHeader = superpowersLabel.closest('.min-h-8')
    const tstackHeader = tstackLabel.closest('.min-h-8')
    if (!superpowersHeader || !tstackHeader) {
      throw new Error('Expected plugin rows')
    }

    for (const header of [superpowersHeader, tstackHeader]) {
      expect(header).toHaveClass('flex-col')
      expect(header).toHaveClass('sm:flex-row')
      expect(header).toHaveClass('sm:items-center')
    }

    const superpowersIdentity = within(
      superpowersHeader as HTMLElement
    ).getByRole('button', { expanded: false })
    const tstackIdentity = within(tstackHeader as HTMLElement).getByRole(
      'button',
      { expanded: false }
    )
    expect(superpowersIdentity).not.toHaveClass('flex-wrap')
    expect(tstackIdentity).not.toHaveClass('flex-wrap')
    expect(superpowersIdentity.className).toBe(tstackIdentity.className)
    expect(
      within(superpowersHeader as HTMLElement).getByText('Partial')
    ).toBeInTheDocument()
    expect(
      within(tstackHeader as HTMLElement).getByText('Not installed')
    ).toBeInTheDocument()
    const superpowersActions = within(superpowersHeader as HTMLElement)
      .getByText('Reinstall')
      .closest('span')
    expect(superpowersActions).toHaveClass('flex-wrap')
    expect(superpowersActions).toHaveClass('sm:flex-nowrap')
    expect(superpowersActions).not.toHaveClass('flex-nowrap')
    expect(
      within(tstackHeader as HTMLElement).getByRole('button', {
        name: 'Install',
      })
    ).toBeInTheDocument()
  })

  it('disables unsupported RTK installation and explains why', async () => {
    vi.mocked(invoke).mockImplementation(async (command, args) => {
      if (
        command === 'check_opinionated_plugin_status' &&
        (args as { pluginName?: string })?.pluginName === 'rtk'
      ) {
        return {
          installed: false,
          version: null,
          install_supported: false,
          unsupported_reason:
            "RTK's Linux ARM64 binary requires glibc 2.39 or newer; this system has glibc 2.35",
        }
      }
      if (command === 'check_opinionated_plugin_status') {
        return { installed: false, version: null, install_supported: true }
      }
      throw new Error(`Unexpected command ${command}`)
    })

    render(<OpinionatedPane />)

    const rtkLabel = await screen.findByText('RTK')
    const rtkCard = rtkLabel.closest('.min-h-8')
    if (!rtkCard) throw new Error('Expected RTK card')

    expect(
      within(rtkCard as HTMLElement).getByRole('button', {
        name: 'Unsupported',
      })
    ).toBeDisabled()

    await userEvent.click(rtkLabel)
    expect(
      screen.getByText(/requires glibc 2\.39 or newer/)
    ).toBeInTheDocument()
  })

  it('offers an RTK update only when a newer release exists', async () => {
    const user = userEvent.setup()
    let installed = '0.49.0'
    vi.mocked(invoke).mockImplementation(async (command, args) => {
      const pluginName = (args as { pluginName?: string })?.pluginName
      if (command === 'check_opinionated_plugin_status') {
        return pluginName === 'rtk'
          ? { installed: true, version: installed, latest_version: '0.50.1' }
          : { installed: false, version: null, install_supported: true }
      }
      if (command === 'install_opinionated_plugin' && pluginName === 'rtk') {
        installed = '0.50.1'
        return 'RTK installed'
      }
      throw new Error(`Unexpected command ${command}`)
    })

    render(<OpinionatedPane />)

    await user.click(
      await screen.findByRole('button', { name: 'Update to v0.50.1' })
    )

    expect(invoke).toHaveBeenCalledWith('install_opinionated_plugin', {
      pluginName: 'rtk',
    })
    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: /Update to/ })
      ).not.toBeInTheDocument()
    )
  })

  it('offers a pstack update from its installed release, not its backend list', async () => {
    const user = userEvent.setup()
    let installed = '0.9.84'
    vi.mocked(invoke).mockImplementation(async (command, args) => {
      const pluginName = (args as { pluginName?: string })?.pluginName
      if (command === 'check_opinionated_plugin_status') {
        return pluginName === 'pstack'
          ? {
              installed: true,
              version: 'claude, codex',
              installed_version: installed,
              latest_version: '0.9.162',
              backends: [],
            }
          : { installed: false, version: null, install_supported: true }
      }
      if (command === 'install_opinionated_plugin' && pluginName === 'pstack') {
        installed = '0.9.162'
        return 'pstack installed'
      }
      throw new Error(`Unexpected command ${command}`)
    })

    render(<OpinionatedPane />)

    await user.click(
      await screen.findByRole('button', { name: 'Update to v0.9.162' })
    )

    expect(invoke).toHaveBeenCalledWith('install_opinionated_plugin', {
      pluginName: 'pstack',
    })
    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: /Update to/ })
      ).not.toBeInTheDocument()
    )
    expect(
      screen.getByRole('button', { name: /Install again/ })
    ).toBeInTheDocument()
  })
})
