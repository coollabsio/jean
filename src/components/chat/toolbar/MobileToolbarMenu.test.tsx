import { describe, expect, it, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@/test/test-utils'
import { MobileToolbarMenu } from './MobileToolbarMenu'

const mocks = vi.hoisted(() => ({
  favoriteMagicOptions: [] as string[],
  patchPreferences: vi.fn(),
  customCommands: [] as { id: string; name: string }[],
  provider: 'github',
}))

vi.mock('@/services/git-provider', () => ({
  useProjectGitProvider: () => ({
    data: { provider: mocks.provider, host: 'example.com' },
  }),
}))

vi.mock('@/services/magic', () => ({
  useEffectiveMagic: () => ({
    data: { custom_magic_commands: mocks.customCommands },
  }),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: { favorite_magic_options: mocks.favoriteMagicOptions },
  }),
  usePatchPreferences: () => ({ mutate: mocks.patchPreferences }),
}))

beforeEach(() => {
  mocks.favoriteMagicOptions = []
  mocks.patchPreferences.mockReset()
  mocks.customCommands = []
  mocks.provider = 'github'
  vi.stubGlobal(
    'matchMedia',
    vi.fn().mockImplementation(() => ({
      matches: false,
      media: '',
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))
  )
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
    cb(0)
    return 1
  })
  vi.stubGlobal('cancelAnimationFrame', vi.fn())
})

describe('MobileToolbarMenu', () => {
  it('opens a bottom sheet on mobile and closes it after an action', async () => {
    const user = userEvent.setup()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })
    const handleSyncClick = vi.fn()

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={handleSyncClick}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    const sheet = screen.getByRole('dialog', { name: 'Magic' })
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(
      within(sheet).getByRole('region', { name: 'Context' })
    ).toBeInTheDocument()
    expect(
      within(sheet).getByRole('button', { name: 'Comment & Close Issue' })
    ).toBeDisabled()

    await user.click(within(sheet).getByRole('button', { name: 'Sync' }))

    expect(handleSyncClick).toHaveBeenCalledTimes(1)
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )

    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: originalInnerWidth,
    })
  })

  it.each([
    ['mobile', 390],
    ['narrow desktop', 1024],
  ])(
    'forwards a custom command to the magic modal (%s)',
    async (_label, width) => {
      const user = userEvent.setup()
      const originalInnerWidth = window.innerWidth
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        value: width,
      })
      mocks.customCommands = [{ id: 'lint', name: 'Lint Fix' }]
      const options: unknown[] = []
      const onOption = (event: Event) =>
        options.push((event as CustomEvent).detail)
      window.addEventListener('magic-option', onOption)
      try {
        render(
          <MobileToolbarMenu
            isDisabled={false}
            worktreeId="wt-1"
            hasOpenPr={false}
            hasIssueContexts={false}
            hasPrContexts={false}
            onLoadContext={vi.fn()}
            onCommit={vi.fn()}
            onCommitAndPush={vi.fn()}
            onRevertLastCommit={vi.fn()}
            onOpenPr={vi.fn()}
            onReview={vi.fn()}
            onMerge={vi.fn()}
            onMergePr={vi.fn()}
            handleSyncClick={vi.fn()}
            handlePullClick={vi.fn()}
            handlePushClick={vi.fn()}
          />
        )

        await user.click(screen.getByRole('button', { name: /more actions/i }))
        expect(screen.getByText('Custom')).toBeInTheDocument()
        // Custom digit keys are native-only hints.
        expect(screen.queryByText('1')).not.toBeInTheDocument()
        await user.click(screen.getByText('Lint Fix'))

        expect(options).toEqual(['custom:lint'])
      } finally {
        window.removeEventListener('magic-option', onOption)
        Object.defineProperty(window, 'innerWidth', {
          configurable: true,
          value: originalInnerWidth,
        })
      }
    }
  )

  it('renders verb sections only and excludes settings/contexts', async () => {
    const user = userEvent.setup()

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    expect(screen.queryByText('Save Context')).not.toBeInTheDocument()
    expect(screen.getByText('Reference Session')).toBeInTheDocument()
    expect(screen.queryByText('Load Context')).not.toBeInTheDocument()
    expect(screen.getByText('Link PR')).toBeInTheDocument()
    expect(screen.getByText('Advisory')).toBeInTheDocument()
    expect(screen.getByText('Generate Release Notes')).toBeInTheDocument()
    expect(screen.getByText('Generate PR Description')).toBeInTheDocument()
    expect(screen.getByText('Commit & Push')).toBeInTheDocument()
    expect(screen.getByText('Comment & Close Issue')).toBeInTheDocument()
    expect(
      screen.getByText('Comment & Close Issue').closest('[role="menuitem"]')
    ).toHaveAttribute('data-disabled')
    expect(screen.getByRole('menuitem', { name: /sync/i })).toBeInTheDocument()
    expect(screen.getByText('Pull')).toBeInTheDocument()
    expect(screen.getByText('Push')).toBeInTheDocument()
    expect(screen.getByText('Review')).toBeInTheDocument()
    expect(screen.getByText('Merge to Base')).toBeInTheDocument()

    expect(screen.queryByText('Backend / Model')).not.toBeInTheDocument()
    expect(screen.queryByText('MCP')).not.toBeInTheDocument()
    expect(screen.queryByText('Provider')).not.toBeInTheDocument()
    expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument()
    expect(screen.queryByText('Branch diff')).not.toBeInTheDocument()
  })

  it('dispatches the comment and close issue action with issue context', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')
    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={true}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByText('Comment & Close Issue'))

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'comment-and-close-issue' },
      })
    )
    dispatchSpy.mockRestore()
  })

  it('disables investigate issue and PR when no contexts are loaded', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    const issueItem = screen.getByText('Issue').closest('[role="menuitem"]')
    const prItem = screen.getByText('PR').closest('[role="menuitem"]')

    expect(issueItem).toHaveAttribute('aria-disabled', 'true')
    expect(prItem).toHaveAttribute('aria-disabled', 'true')

    if (issueItem) await user.click(issueItem)
    if (prItem) await user.click(prItem)

    expect(dispatchSpy).not.toHaveBeenCalledWith(
      expect.objectContaining({ type: 'magic-command' })
    )

    dispatchSpy.mockRestore()
  })

  it('enables investigate issue and PR when contexts are loaded', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={true}
        hasPrContexts={true}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    const issueItem = screen.getByText('Issue').closest('[role="menuitem"]')
    expect(issueItem).not.toHaveAttribute('aria-disabled', 'true')

    if (issueItem) await user.click(issueItem)

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'investigate', type: 'issue' },
      })
    )

    dispatchSpy.mockRestore()
  })

  it('dispatches Link PR and advisory actions', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        hasAdvisoryContexts={true}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByText('Link PR'))
    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({ type: 'magic-option', detail: 'link-pr' })
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByText('Advisory'))
    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'investigate', type: 'advisory' },
      })
    )

    dispatchSpy.mockRestore()
  })

  it('enables Issue for a loaded Sentry context and dispatches the Sentry investigation type', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')
    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasSentryContexts={true}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByText('Issue'))

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'investigate', type: 'sentry-issue' },
      })
    )
    dispatchSpy.mockRestore()
  })

  it('shows fork session in the context section and dispatches the magic command', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByText('Fork Session'))

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'fork-session' },
      })
    )

    dispatchSpy.mockRestore()
  })

  it.each([
    ['github', true],
    ['gitlab', false],
  ])('offers release notes only on GitHub (%s)', async (provider, shown) => {
    mocks.provider = provider
    const user = userEvent.setup()
    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    expect(screen.getByText('Check Issues')).toBeInTheDocument()
    expect(Boolean(screen.queryByText('Generate Release Notes'))).toBe(shown)
  })

  it('shows check issues and dispatches the magic command', async () => {
    const user = userEvent.setup()
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByText('Check Issues'))

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'check-github-issues' },
      })
    )

    dispatchSpy.mockRestore()
  })

  it('shows revert commit in the commit section and invokes its handler', async () => {
    const user = userEvent.setup()
    const onRevertLastCommit = vi.fn()

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={onRevertLastCommit}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    expect(screen.getByText('Revert Commit')).toBeInTheDocument()
    await user.click(screen.getByText('Revert Commit'))

    expect(onRevertLastCommit).toHaveBeenCalledTimes(1)
  })

  it('shows sync in the sync section and invokes its handler', async () => {
    const user = userEvent.setup()
    const handleSyncClick = vi.fn()

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={handleSyncClick}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    await user.click(screen.getByRole('menuitem', { name: /sync/i }))

    expect(handleSyncClick).toHaveBeenCalledTimes(1)
  })

  it('does not expose the desktop Magic modal from the mobile actions menu', async () => {
    const user = userEvent.setup()
    const onOpenMagicModal = vi.fn()

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    expect(screen.queryByText('Magic')).not.toBeInTheDocument()
    expect(onOpenMagicModal).not.toHaveBeenCalled()
  })

  it('shows favorited options first on mobile and toggles favorites', async () => {
    const user = userEvent.setup()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })
    mocks.favoriteMagicOptions = ['sync', 'not-a-real-option']

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={vi.fn()}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))

    const sheet = screen.getByRole('dialog', { name: 'Magic' })
    const [favorites] = within(sheet).getAllByRole('region')
    if (!favorites) throw new Error('missing Favorites region')
    expect(favorites).toHaveAccessibleName('Favorites')
    expect(
      within(favorites).getByRole('button', { name: 'Sync' })
    ).toBeInTheDocument()
    expect(
      within(within(sheet).getByRole('region', { name: 'Sync' })).queryByRole(
        'button',
        { name: 'Sync' }
      )
    ).not.toBeInTheDocument()

    await user.click(
      within(sheet).getByRole('button', { name: 'Favorite Commit' })
    )
    expect(mocks.patchPreferences).toHaveBeenCalledWith({
      favorite_magic_options: ['sync', 'not-a-real-option', 'commit'],
    })

    await user.click(
      within(sheet).getByRole('button', { name: 'Unfavorite Sync' })
    )
    expect(mocks.patchPreferences).toHaveBeenLastCalledWith({
      favorite_magic_options: ['not-a-real-option'],
    })
    expect(screen.getByRole('dialog', { name: 'Magic' })).toBeInTheDocument()

    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: originalInnerWidth,
    })
  })

  it('the Commit dropdown offers Commit & close session', async () => {
    const user = userEvent.setup()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })
    const onCommit = vi.fn()
    const magicOption = vi.fn()
    const onMagicOption = (e: Event) => magicOption((e as CustomEvent).detail)
    window.addEventListener('magic-option', onMagicOption)

    render(
      <MobileToolbarMenu
        isDisabled={false}
        hasOpenPr={false}
        hasIssueContexts={false}
        hasPrContexts={false}
        onLoadContext={vi.fn()}
        onCommit={onCommit}
        onCommitAndPush={vi.fn()}
        onRevertLastCommit={vi.fn()}
        onOpenPr={vi.fn()}
        onReview={vi.fn()}
        onMerge={vi.fn()}
        onMergePr={vi.fn()}
        handleSyncClick={vi.fn()}
        handlePullClick={vi.fn()}
        handlePushClick={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: /more actions/i }))
    const sheet = screen.getByRole('dialog', { name: 'Magic' })
    await user.click(
      within(sheet).getByRole('button', { name: 'Commit options' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Commit & close session' })
    )

    expect(magicOption).toHaveBeenCalledWith({
      option: 'commit',
      closeSession: true,
    })
    expect(onCommit).not.toHaveBeenCalled()

    window.removeEventListener('magic-option', onMagicOption)
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: originalInnerWidth,
    })
  })
})
