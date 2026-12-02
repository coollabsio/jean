import { describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen } from '@/test/test-utils'
import type { ComponentProps } from 'react'
import { DesktopToolbarControls } from './DesktopToolbarControls'

class ResizeObserverMock {
  observe() {
    return undefined
  }
  unobserve() {
    return undefined
  }
  disconnect() {
    return undefined
  }
}

vi.stubGlobal('ResizeObserver', ResizeObserverMock)
HTMLCanvasElement.prototype.getContext = vi.fn(() => null)
Element.prototype.scrollIntoView = vi.fn()

vi.mock('@/lib/platform', async () => {
  const actual =
    await vi.importActual<typeof import('@/lib/platform')>('@/lib/platform') // eslint-disable-line @typescript-eslint/consistent-type-imports

  return {
    ...actual,
    openExternal: vi.fn(),
  }
})

type DesktopToolbarControlsProps = ComponentProps<typeof DesktopToolbarControls>

function renderDesktopToolbarControls(
  props: Partial<DesktopToolbarControlsProps> = {}
) {
  const defaultProps: DesktopToolbarControlsProps = {
    hasPendingQuestions: false,
    selectedBackend: 'codex',
    selectedModel: 'gpt-5.4',
    selectedProvider: null,
    selectedThinkingLevel: 'think',
    selectedEffortLevel: 'medium',
    executionMode: 'plan',
    useAdaptiveThinking: false,
    hideThinkingLevel: false,
    sessionHasMessages: false,
    providerLocked: false,
    customCliProfiles: [],
    isCodex: true,
    prUrl: undefined,
    prNumber: undefined,
    displayStatus: undefined,
    activeWorktreePath: undefined,
    worktreeId: null,
    availableMcpServers: [],
    enabledMcpServers: [],
    isHealthChecking: false,
    mcpStatuses: undefined,
    loadedIssueContexts: [],
    loadedPRContexts: [],
    loadedDiscussionContexts: [],
    loadedSecurityContexts: [],
    loadedAdvisoryContexts: [],
    loadedLinearContexts: [],
    loadedSentryContexts: [],
    attachedSavedContexts: [],
    mcpDropdownOpen: false,
    onMcpDropdownOpenChange: vi.fn(),
    onOpenMagicModal: vi.fn(),
    onOpenProjectSettings: vi.fn(),
    onLoadContext: vi.fn(),
    onAttach: vi.fn(),
    installedBackends: ['claude', 'codex', 'opencode'],
    onSetExecutionMode: vi.fn(),
    availableExecutionModes: ['plan', 'build', 'yolo', 'supervised', 'auto'],
    onToggleMcpServer: vi.fn(),
    handleModelChange: vi.fn(),
    handleBackendModelChange: vi.fn(),
    handleProviderChange: vi.fn(),
    handleThinkingLevelChange: vi.fn(),
    handleEffortLevelChange: vi.fn(),
    handleViewIssue: vi.fn(),
    handleViewPR: vi.fn(),
    handleViewDiscussion: vi.fn(),
    handleViewSecurityAlert: vi.fn(),
    handleViewAdvisory: vi.fn(),
    handleViewLinear: vi.fn(),
    handleViewSentry: vi.fn(),
    handleViewSavedContext: vi.fn(),
  }

  return render(<DesktopToolbarControls {...defaultProps} {...props} />)
}

async function openPicker(user = userEvent.setup()) {
  await user.click(
    screen.getByRole('button', { name: /choose backend and model/i })
  )
  return user
}

describe('DesktopToolbarControls', () => {
  it('shows loaded Sentry issues in the context dropdown', async () => {
    const user = userEvent.setup()
    const handleViewSentry = vi.fn()
    renderDesktopToolbarControls({
      loadedSentryContexts: [
        {
          id: '123',
          shortId: 'COOLIFY-BXB',
          title: 'Backup failed',
          permalink: 'https://sentry.io/issues/123',
          content: '# Sentry context',
        },
      ],
      handleViewSentry,
    })

    await user.click(screen.getByRole('button', { name: /loaded contexts/i }))
    await user.click(await screen.findByText(/COOLIFY-BXB/))
    expect(handleViewSentry).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['build', 'Auto-accept edits'],
    ['yolo', 'Full access'],
  ] as const)(
    'shows %s label in the picker mode trigger',
    async (mode, label) => {
      renderDesktopToolbarControls({ executionMode: mode })
      await openPicker()

      expect(
        screen.getByRole('button', {
          name: new RegExp(`^Permissions: ${label}$`, 'i'),
        })
      ).toBeInTheDocument()
    }
  )

  it('shows Plan in the picker trigger and mode trigger', async () => {
    renderDesktopToolbarControls({ executionMode: 'plan' })
    expect(
      screen.getByRole('button', { name: /choose backend and model/i })
    ).toHaveTextContent('Plan')
    await openPicker()

    expect(
      screen.getByRole('button', { name: 'Workflow: Plan' })
    ).toBeInTheDocument()
  })

  it('leaves Plan when a permission is selected', async () => {
    const user = userEvent.setup()
    const onSetExecutionMode = vi.fn()

    renderDesktopToolbarControls({
      executionMode: 'plan',
      onSetExecutionMode,
    })
    await openPicker(user)

    await user.click(screen.getByRole('button', { name: 'Workflow: Plan' }))
    await user.click(screen.getByRole('menuitemradio', { name: /Supervised/ }))
    expect(onSetExecutionMode).toHaveBeenCalledWith('supervised')
  })

  it('shows a desktop Magic button that opens the magic modal', async () => {
    const user = userEvent.setup()
    const onOpenMagicModal = vi.fn()

    renderDesktopToolbarControls({ onOpenMagicModal })

    await user.click(screen.getByRole('button', { name: /magic/i }))

    expect(onOpenMagicModal).toHaveBeenCalledTimes(1)
  })

  it('shows a desktop Attachments button after Magic that opens file picker', async () => {
    const user = userEvent.setup()
    const onAttach = vi.fn()

    renderDesktopToolbarControls({ onAttach })

    const magicButton = screen.getByRole('button', { name: /magic/i })
    const attachmentsButton = screen.getByRole('button', {
      name: /attachments/i,
    })

    expect(
      magicButton.compareDocumentPosition(attachmentsButton) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()

    await user.click(attachmentsButton)

    expect(onAttach).toHaveBeenCalledTimes(1)
  })

  it('keeps desktop Magic and settings controls usable while questions are pending', () => {
    renderDesktopToolbarControls({ hasPendingQuestions: true })

    expect(screen.getByRole('button', { name: /magic/i })).toBeEnabled()
    const picker = screen.getByRole('button', {
      name: /choose backend and model/i,
    })
    expect(picker).toBeEnabled()
    expect(picker).toHaveTextContent('Medium')
  })

  it('keeps Claude provider switcher available after messages exist', async () => {
    renderDesktopToolbarControls({
      selectedBackend: 'claude',
      selectedModel: 'sonnet',
      selectedProvider: null,
      customCliProfiles: [{ name: 'OpenRouter', settings_json: '{}' }],
      providerLocked: true,
      sessionHasMessages: true,
      isCodex: false,
    })
    await openPicker()

    expect(
      screen.getByRole('button', { name: 'Provider: Anthropic' })
    ).toBeInTheDocument()
  })

  it('hides reasoning control for Command Code on desktop', () => {
    renderDesktopToolbarControls({
      selectedBackend: 'commandcode',
      selectedModel: 'commandcode/default',
      isCodex: false,
      useAdaptiveThinking: false,
      hideThinkingLevel: false,
    })

    expect(
      screen.queryByRole('button', { name: /think/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Effort')).not.toBeInTheDocument()
  })

  it('hides Claude-only Max and Ultracode effort for Codex', async () => {
    renderDesktopToolbarControls({
      isCodex: true,
      selectedBackend: 'codex',
      useAdaptiveThinking: false,
      selectedEffortLevel: 'max',
    })
    await openPicker()

    expect(screen.getByText('xHigh')).toBeInTheDocument()
    expect(screen.queryByText('Max')).not.toBeInTheDocument()
    expect(screen.queryByText('Ultracode')).not.toBeInTheDocument()
  })

  it('renders effort levels supplied by the selected model catalog entry', async () => {
    renderDesktopToolbarControls({
      selectedBackend: 'codex',
      selectedModel: 'gpt-5.6-sol',
      selectedEffortLevel: 'ultra',
      modelReasoning: {
        type: 'effort',
        default: 'medium',
        levels: [
          { value: 'medium', label: 'Medium', description: 'Balanced' },
          {
            value: 'ultra',
            label: 'Ultra',
            description: 'Automatic delegation',
          },
        ],
      },
    })
    await openPicker()

    expect(screen.getAllByText('Ultra').length).toBeGreaterThan(0)
    expect(screen.getByText('Automatic delegation')).toBeInTheDocument()
    expect(screen.queryByText('xHigh')).not.toBeInTheDocument()
  })

  it('renders thinking levels supplied by the selected model catalog entry', async () => {
    renderDesktopToolbarControls({
      selectedBackend: 'claude',
      selectedModel: 'claude-legacy',
      isCodex: false,
      selectedThinkingLevel: 'megathink',
      modelReasoning: {
        type: 'thinking',
        default: 'think',
        levels: [
          { value: 'think', label: 'Think', description: '4K' },
          { value: 'megathink', label: 'Mega', description: '10K' },
        ],
      },
    })
    await openPicker()

    expect(screen.getAllByText('Mega').length).toBeGreaterThan(0)
    expect(screen.getByText('10K')).toBeInTheDocument()
    expect(screen.queryByText('Ultrathink')).not.toBeInTheDocument()
  })

  it('shows PI effort options instead of Claude thinking on desktop', async () => {
    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'pi',
      selectedModel: 'pi/openai-codex/gpt-5.5',
      selectedEffortLevel: 'xhigh',
      useAdaptiveThinking: false,
      selectedThinkingLevel: 'megathink',
    })
    await openPicker()

    expect(screen.getByRole('radio', { name: /xhigh/i })).toBeInTheDocument()
    expect(screen.getByRole('radio', { name: /minimal/i })).toBeInTheDocument()
    expect(screen.queryByText('Megathink')).not.toBeInTheDocument()
    expect(screen.queryByText('Max')).not.toBeInTheDocument()
    expect(screen.queryByText('Ultracode')).not.toBeInTheDocument()
  })

  it('shows only native Antigravity effort options', async () => {
    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'antigravity',
      selectedModel: 'antigravity/auto',
      selectedEffortLevel: 'medium',
      selectedThinkingLevel: 'megathink',
    })
    await openPicker()

    for (const name of ['Adaptive/Default', 'Low', 'Medium', 'xHigh', 'Max']) {
      expect(
        screen.getByRole('radio', { name: new RegExp(name, 'i') })
      ).toBeInTheDocument()
    }
    expect(screen.getByRole('radio', { name: /^High/i })).toBeInTheDocument()
    expect(screen.queryByText('Megathink')).not.toBeInTheDocument()
    expect(screen.queryByText('Ultracode')).not.toBeInTheDocument()
  })

  it('offers exactly the Muse reasoning efforts and applies the chosen one', async () => {
    const user = userEvent.setup()
    const handleEffortLevelChange = vi.fn()
    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'muse',
      selectedModel: 'muse/default',
      selectedEffortLevel: 'high',
      selectedThinkingLevel: 'megathink',
      handleEffortLevelChange,
    })
    await openPicker(user)

    const items = screen.getAllByRole('radio')
    expect(items.map(item => item.textContent)).toEqual([
      'NoneNo reasoning',
      'MinimalMinimal',
      'LowLow',
      'MediumModerate',
      'HighDeep',
      'xHighExtra high',
      'MaxMaximum',
      'UltraBeyond max',
    ])
    const ultraItem = items[7]
    if (!ultraItem) throw new Error('missing Ultra effort item')
    await user.click(ultraItem)
    expect(handleEffortLevelChange).toHaveBeenCalledWith('ultra')
  })

  it('shows High for a Claude-only effort that Muse cannot run', async () => {
    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'muse',
      selectedModel: 'muse/muse-spark-1.2',
      selectedEffortLevel: 'ultracode',
    })
    await openPicker()

    expect(
      screen.getByRole('button', { name: /choose backend and model/i })
    ).toHaveTextContent('High')
    expect(screen.getByRole('radio', { name: /^HighDeep/ })).toHaveAttribute(
      'aria-checked',
      'true'
    )
  })

  it('calls effort change handler when selecting an effort on desktop', async () => {
    const user = userEvent.setup()
    const handleEffortLevelChange = vi.fn()

    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'claude',
      useAdaptiveThinking: true,
      selectedEffortLevel: 'medium',
      handleEffortLevelChange,
    })
    await openPicker(user)

    const xHighItem = screen
      .getAllByRole('radio', { name: /xhigh/i })
      .find(item => item.textContent?.startsWith('xHigh'))
    expect(xHighItem).toBeDefined()
    if (!xHighItem) return
    await user.click(xHighItem)

    expect(handleEffortLevelChange).toHaveBeenCalledWith('xhigh')
  })

  it('keeps Max effort available for Claude adaptive thinking', async () => {
    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'claude',
      useAdaptiveThinking: true,
      selectedEffortLevel: 'max',
    })
    await openPicker()

    expect(screen.getAllByText('Max').length).toBeGreaterThan(0)
  })

  it('keeps Ultracode effort available for Claude adaptive thinking', async () => {
    renderDesktopToolbarControls({
      isCodex: false,
      selectedBackend: 'claude',
      useAdaptiveThinking: true,
      selectedEffortLevel: 'ultracode',
    })
    await openPicker()

    expect(screen.getAllByText('Ultracode').length).toBeGreaterThan(0)
  })
})
