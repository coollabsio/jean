import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('RecentWorktreesList structure', () => {
  // The row ⋯ menu lives in its own file but is part of the list.
  const source = [
    'src/components/projects/RecentWorktreesList.tsx',
    'src/components/projects/RecentSessionOptionsMenu.tsx',
  ]
    .map(file => readFileSync(file, 'utf8'))
    .join('\n')

  it('loads ten rows first and adds older rows in pages of 25', () => {
    expect(source).toContain('const INITIAL_RECENT_LIMIT = 10')
    expect(source).toContain('const RECENT_PAGE_SIZE = 25')
    expect(source).toContain('{Math.min(hiddenCount, RECENT_PAGE_SIZE)} more')
    expect(source).toContain('setLimit(pageSize + RECENT_PAGE_SIZE)')
    // Paging actions scroll with the list instead of a fixed sidebar footer.
    expect(source).not.toContain('createPortal')
    expect(source).toContain(
      'const showLoadMore = showSnoozed && snoozedExpanded && hiddenCount > 0'
    )
    expect(source).toContain('aria-label="Snoozed sessions"')
    expect(source).toContain('aria-expanded={snoozedExpanded}')
    expect(source).toContain('isSnoozedSession(row.lastActivityAt, now)')
  })

  it('keeps keyboard order equal to the Inbox visual order', () => {
    // Visual order: Pinned, Needs you, Recent, Working, then the Snoozed shelf.
    expect(source).toMatch(
      /\.\.\.inbox\.pinned,\s+\.\.\.inbox\.needsYou,\s+\.\.\.inbox\.recent,\s+\.\.\.inbox\.working,\s+\.\.\.visibleSnoozedRows,/
    )
    expect(source).toContain('setInboxHasRows(hasKeyboardRows)')
  })

  it('shows session, project, worktree, and activity without Git diff information', () => {
    expect(source).toContain(': row.session.name')
    expect(source).toContain(
      'isGeneratingSessionName(namingSessionIds, row.session)'
    )
    expect(source).toContain("'Generating…'")
    expect(source).toContain('`${row.projectName} · ${row.worktree.name}`')
    expect(source).toContain('formatRecentActivity(row.lastActivityAt)')
    expect(source).not.toContain('+{row.added}')
    expect(source).not.toContain('-{row.removed}')
    expect(source).not.toContain('fetchWorktreesStatus')
    expect(source).toContain('text-[13px] font-medium')
    expect(source).toContain('text-2xs')
  })

  it('aligns status and activity in grid rows', () => {
    expect(source).toContain(": 'flex-col gap-y-1'")
    expect(source).toContain('min-w-0 flex-1 truncate text-[13px]')
    expect(source).not.toContain('min-w-14')
    expect(source).toContain('<WorkingWaveform />')
    expect(source).toContain(
      'className="flex shrink-0 items-center justify-end text-2xs tabular-nums"'
    )
    expect(source).toContain('@container flex flex-col')
    expect(source).not.toContain('pt-4')
    expect(source).not.toContain('absolute right-3 top-2')
  })

  it('shows the finished-session bell on unread recent sessions', () => {
    expect(source).toContain(
      "import { isUnreadSession } from '@/components/unread/unread-utils'"
    )
    expect(source).toContain('const isUnread = isUnreadSession(row.session)')
    expect(source).toContain('{isUnread && (')
    expect(source).toContain('aria-label="Unread session"')
    expect(source).toContain('text-warning')
  })

  it('uses fully rounded rows and a full background for the current row', () => {
    expect(source).toContain("isCompact ? 'gap-px' : 'gap-2'")
    expect(source).toContain('flex-col gap-y-1 rounded-lg py-2.5 pl-3 pr-3')
    expect(source).toContain('h-8 items-center rounded-md pl-2.5 pr-1')
    expect(source).toContain("? 'bg-muted/50 text-foreground shadow'")
    expect(source).toContain(": 'bg-transparent text-muted-foreground'")
    expect(source).not.toContain('rounded-r-lg')
    expect(source).not.toContain('border-l-2')
    expect(source).not.toContain('bg-card/40')
    expect(source).not.toContain('shadow-sm')
    expect(source).not.toContain('divide-y divide-border/30')
  })

  it('keeps current-row, keyboard, partial failure, and accessibility behavior', () => {
    expect(source).toContain("'open-adjacent-recent-session'")
    expect(source).not.toContain("addEventListener('keydown'")
    expect(source).toContain('getAdjacentRecentRow(')
    expect(source).toContain('displayedRows,')
    expect(source).not.toContain('ignoresNavigationShortcut')
    expect(source).toContain("aria-current={isCurrent ? 'page' : undefined}")
    expect(source).toContain("label: 'Sessions that need you'")
    expect(source).toContain('Some recent sessions could')
    expect(source).toContain('selectedSessionId')
    expect(source).toContain('getRecentSessionStatus(row.session')
    expect(source).toContain("const isWorking = status.tone === 'working'")
    expect(source).toContain('{isWorking || !showStatusText')
    expect(source).not.toContain('vibing')
    expect(source).not.toContain('planning')
    expect(source).not.toContain('executingModes[row.session.id]')
    expect(source).not.toContain('executionModes[row.session.id]')
    expect(source).not.toContain('border-l-destructive')
    expect(source).not.toContain('border-l-yellow-500')
    expect(source).not.toContain('border-l-green-500')
    expect(source).toContain("status.tone !== 'completed'")
  })

  it('fetches pinned sessions without creating a list for each selected session', () => {
    expect(source).toMatch(
      /queryKey: \[\s*'recent-worktrees',\s*projectKey,\s*limit,\s*pinnedSessionIds,?\s*\]/
    )
    expect(source).toMatch(
      /fetchRecentWorktrees\(\s*projects,\s*limit,\s*pinnedSessionIds,/
    )
    expect(source).not.toContain(
      "queryKey: ['recent-worktrees', projectKey, limit, selectedSessionId]"
    )
  })

  it('keeps the snoozed footer stable during background refreshes', () => {
    expect(source).not.toContain('query.isFetching')
    expect(source).not.toContain('Updating…')
  })

  it('pins sessions from the row options menu into a Pinned section', () => {
    expect(source).toContain('aria-label="Session options"')
    expect(source).toContain("{isPinned ? 'Unpin' : 'Pin to top'}")
    expect(source).toContain('void setRecentSessionPinned(queryClient,')
    expect(source).toContain('pinned.has(row.session.id)')
    expect(source).toContain("label: 'Pinned sessions'")
    // The old hover pin and divider are gone.
    expect(source).not.toContain('absolute -left-1.5 -top-1.5')
    expect(source).not.toContain('role="separator"')
    expect(source).not.toContain('firstUnpinnedSessionId')
    // Close is offered for every row, server rows too, matching the swipe action.
    expect(source).not.toContain('{!isServer && (')
    expect(source).toContain('enabled={isMobile}')
  })

  it('opens a session from the full card without treating the options menu as an open action', () => {
    expect(source).toContain('onClick={() => handleOpen(row)}')
    expect(source).toContain('onClick={event => event.stopPropagation()}')
  })
})
