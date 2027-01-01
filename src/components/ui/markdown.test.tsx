import { describe, expect, it, vi } from 'vitest'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@/test/test-utils'
import { Markdown, headingBefore } from './markdown'
import { MessageThreadContextMenu } from '@/components/chat/message-thread-context-menu'
import { PreviewDialogHost } from './preview-dialog-host'
import { useChatStore } from '@/store/chat-store'
import { useUIStore } from '@/store/ui-store'
import { usePreviewStore } from '@/store/preview-store'

const { mockSetRow, mockReadImage } = vi.hoisted(() => ({
  mockSetRow: vi.fn(),
  mockReadImage: vi.fn(),
}))
vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<object>()),
  invokeForOptionalServer: mockReadImage,
  convertProjectFileSrc: (server: string | undefined, path: string) =>
    `/${server ?? 'local'}/${path}`,
}))
vi.mock('@/lib/remote-connections', () => ({
  getActiveRemoteConnection: () => null,
  setSshProfileLifecycle: vi.fn(),
  getRemoteConnections: () => [
    { id: 'remote-1', url: 'https://jean.example', token: 'image-token' },
  ],
}))
vi.mock('@/lib/table-rows-prompt', async importOriginal => ({
  ...(await importOriginal<object>()),
  setTableRowInPrompt: mockSetRow,
}))

describe('Markdown', () => {
  it('separates recap rows and pins only the selected group with its original links', () => {
    useChatStore.setState({ pinnedTables: {} })
    const header = '| Item | Fix / status |\n| --- | --- |'
    const fixed = '| [first](https://x.dev) | **Done** |'
    const open = '| second | Not fixed |'
    const last = '| third | Fixed |'
    const content = [
      '## Recap',
      'Summary',
      [header, fixed, open, last].join('\n'),
      '### How to test',
      '1. Run it',
      '## Next',
      'More',
    ].join('\n\n')
    render(
      <Markdown messageId="recap" sessionId="s">
        {content}
      </Markdown>
    )
    const group = screen.getByText('Fixed issues (2)').closest('details')
    const pending = screen.getByText('Open issues (1)').closest('details')
    const tests = screen.getByText('How to test').closest('details')
    if (!group || !pending || !tests) throw new Error('Missing recap section')
    expect(
      [...document.querySelectorAll('summary')].map(el => el.textContent)
    ).toEqual(['Fixed issues (2)', 'How to test', 'Open issues (1)'])
    expect(group.open || pending.open || tests.open).toBe(false)
    fireEvent.click(screen.getByText('Fixed issues (2)'))
    expect(group.open).toBe(true)
    expect(pending.open).toBe(false)
    expect(within(pending).getByText('second')).toBeTruthy()
    expect(within(tests).getByText('Run it')).toBeTruthy()
    expect(screen.getByText('Summary').closest('details')).toBeNull()
    expect(
      tests.compareDocumentPosition(screen.getByText('Summary')) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    for (const section of [group, pending]) {
      fireEvent.click(
        within(section).getByRole('button', { name: 'Pin table', hidden: true })
      )
    }
    expect(
      useChatStore.getState().pinnedTables.s?.map(pin => pin.markdown)
    ).toEqual([[header, fixed, last].join('\n'), [header, open].join('\n')])
  })

  it('moves the title of a recap table into the fold with the table', () => {
    const table = (row: string) => `| Item | Status |\n| --- | --- |\n${row}`
    render(
      <Markdown recapBody>
        {[
          'Summary',
          '**Risks**',
          table('| a | Open |\n| b | Fixed |'),
          '### Later',
          table('| c | Open |'),
          '**Note:** read this.',
          table('| d | Open |'),
        ].join('\n\n')}
      </Markdown>
    )
    const folds = screen.getAllByText('Risks').map(el => el.closest('details'))
    expect(folds).toHaveLength(2)
    expect(folds).not.toContain(null)
    expect(screen.getByText('Later').closest('details')).not.toBeNull()
    expect(screen.getByText('Note:').closest('details')).toBeNull()
    expect(screen.getByText('Summary').closest('details')).toBeNull()
  })

  it('folds compact recap bodies without changing ordinary messages', () => {
    const body =
      '| Item | Status |\n| --- | --- |\n| check | Done |\n\n### How to test\n\n1. Try it'
    const { rerender } = render(<Markdown>{body}</Markdown>)
    expect(screen.getByText('check').closest('details')).toBeNull()
    rerender(<Markdown recapBody>{body}</Markdown>)
    expect(screen.getByText('check').closest('details')?.open).toBe(false)
    expect(screen.getByText('Try it').closest('details')?.open).toBe(false)
    expect(screen.queryByText('Open issues (0)')).toBeNull()
  })

  it('pins a table with its exact markdown source and shares state by key', () => {
    useChatStore.setState({ pinnedTables: {} })
    const table = '| Name | Value |\n| --- | --- |\n| **a** | `1` |'
    const content = `Intro text\n\n${table}\n\nOutro`

    const { unmount } = render(
      <Markdown messageId="msg-1" sessionId="session-1">
        {content}
      </Markdown>
    )
    fireEvent.click(screen.getByRole('button', { name: 'Pin table' }))

    const pins = useChatStore.getState().pinnedTables['session-1']
    expect(pins).toEqual([
      { key: `msg-1:${content.indexOf(table)}`, markdown: table },
    ])
    unmount()

    // Rendered alone (pinned view), the fixed key keeps it pinned.
    render(
      <Markdown sessionId="session-1" tableKey={pins?.[0]?.key}>
        {table}
      </Markdown>
    )
    fireEvent.click(screen.getByRole('button', { name: 'Unpin table' }))
    expect(useChatStore.getState().pinnedTables['session-1']).toBeUndefined()
  })

  it('adds a row to the prompt on row click, but not on link clicks', async () => {
    mockSetRow.mockReset()
    const table =
      '| Name | Link |\n| --- | --- |\n| a | [docs](https://x.dev) |'
    render(
      <Markdown sessionId="s1" tableKey="t1">
        {table}
      </Markdown>
    )
    expect(screen.getByText('Click a row to add it to the prompt')).toBeTruthy()

    fireEvent.click(screen.getByRole('link', { name: 'docs' }))
    expect(mockSetRow).not.toHaveBeenCalled()

    const focusChat = vi.fn()
    window.addEventListener('focus-chat-input', focusChat)
    fireEvent.click(screen.getByText('a'))
    expect(mockSetRow).toHaveBeenCalledWith(
      's1',
      't1',
      0,
      expect.any(Array),
      ''
    )
    // One click adds the row and opens the note form with focus in it.
    const note = screen.getByLabelText(/row 1/i)
    await waitFor(() => expect(document.activeElement).toBe(note))
    expect(focusChat).not.toHaveBeenCalled()

    // Enter saves the note, then focus goes on to the chat input.
    fireEvent.change(note, { target: { value: 'fix it' } })
    fireEvent.keyDown(note, { key: 'Enter' })
    expect(mockSetRow).toHaveBeenLastCalledWith(
      's1',
      't1',
      0,
      expect.any(Array),
      'fix it'
    )
    await waitFor(() => expect(focusChat).toHaveBeenCalledTimes(1))
    window.removeEventListener('focus-chat-input', focusChat)
  })

  it('keeps table media gestures out of the row prompt and response menu', () => {
    mockSetRow.mockReset()
    const table =
      '| Clip | Icon |\n| --- | --- |\n| [Watch](sandbox:/mnt/data/demo.mp4) | <img src="/api/icon.svg" width="16" alt="icon"> |'
    render(
      <MessageThreadContextMenu messageText={table}>
        <div>
          <Markdown sessionId="media" tableKey="media-table">
            {table}
          </Markdown>
        </div>
      </MessageThreadContextMenu>
    )
    const video = screen.getByLabelText('demo.mp4')
    const icon = screen.getByAltText('icon')
    vi.useFakeTimers()
    try {
      for (const media of [video, icon]) {
        fireEvent.pointerDown(media, { pointerType: 'touch' })
        act(() => {
          vi.advanceTimersByTime(800)
        })
        fireEvent.pointerUp(media, { pointerType: 'touch' })
        fireEvent.click(media)
        expect(screen.queryByRole('menu')).toBeNull()
        expect(screen.queryByLabelText(/row 1/i)).toBeNull()
      }
    } finally {
      vi.useRealTimers()
    }
  })

  it('checks the checklist row when the row is added to the prompt', () => {
    mockSetRow.mockReset()
    useChatStore.setState({ tableCheckedRows: {} })
    useChatStore.getState().enableTableChecklist('s2', 't2')
    render(
      <Markdown sessionId="s2" tableKey="t2">
        {'| Name |\n| --- |\n| a |\n| b |'}
      </Markdown>
    )

    fireEvent.click(screen.getByText('b'))
    expect(
      useChatStore.getState().tableCheckedRows.s2?.t2 ?? new Set()
    ).toEqual(new Set([1]))
  })

  it('checks the row in the background when checklist mode is off', () => {
    mockSetRow.mockReset()
    useChatStore.setState({ tableCheckedRows: {}, hiddenTableChecklists: {} })
    render(
      <Markdown sessionId="s3" tableKey="t3">
        {'| Name |\n| --- |\n| a |\n| b |'}
      </Markdown>
    )

    fireEvent.click(screen.getByText('b'))
    // No checklist column while checklist mode is off.
    expect(screen.queryByLabelText(/Toggle row/)).toBeNull()

    act(() => useChatStore.getState().enableTableChecklist('s3', 't3'))
    expect(
      (screen.getByLabelText('Toggle row 2') as HTMLElement).dataset.state
    ).toBe('checked')
  })

  it('supports keyboard row navigation, add with note, and removal', () => {
    mockSetRow.mockReset()
    const table = '| Name |\n| --- |\n| a |\n| b |'
    const { rerender } = render(
      <Markdown sessionId="s2" tableKey="t2">
        {table}
      </Markdown>
    )
    const rowA = screen.getByText('a').closest('tr') as HTMLElement
    const rowB = screen.getByText('b').closest('tr') as HTMLElement

    rowA.focus()
    fireEvent.keyDown(rowA, { key: 'ArrowDown' })
    expect(document.activeElement).toBe(rowB)
    fireEvent.keyDown(rowB, { key: 'ArrowUp' })
    expect(document.activeElement).toBe(rowA)

    // Enter opens the note form without adding the row yet.
    fireEvent.keyDown(rowA, { key: 'Enter' })
    expect(mockSetRow).not.toHaveBeenCalled()
    const note = screen.getByLabelText(/Add row 1 to the prompt/)
    fireEvent.change(note, { target: { value: 'first' } })
    fireEvent.keyDown(note, { key: 'Enter' })
    expect(mockSetRow).toHaveBeenCalledWith(
      's2',
      't2',
      0,
      expect.any(Array),
      'first'
    )

    // Delete does nothing for a row not in the prompt.
    mockSetRow.mockReset()
    fireEvent.keyDown(rowB, { key: 'Delete' })
    expect(mockSetRow).not.toHaveBeenCalled()

    // Backspace removes a row that is in the prompt.
    act(() => {
      useChatStore.setState({
        pendingTextFiles: {
          s2: [
            {
              id: 'tf',
              tableRows: { tableKey: 't2', rows: [0], notes: { 0: 'first' } },
            },
          ],
        },
      } as never)
    })
    rerender(
      <Markdown sessionId="s2" tableKey="t2">
        {table}
      </Markdown>
    )
    fireEvent.keyDown(rowA, { key: 'Backspace' })
    expect(mockSetRow).toHaveBeenCalledWith(
      's2',
      't2',
      0,
      expect.any(Array),
      null
    )
  })

  it('keeps focus on the next note form when one form closes another', async () => {
    useChatStore.setState({
      pendingTextFiles: {
        s4: [{ id: 'tf', tableRows: { tableKey: 't4', rows: [0, 1] } }],
      },
    } as never)
    render(
      <Markdown sessionId="s4" tableKey="t4">
        {'| Name |\n| --- |\n| a |\n| b |'}
      </Markdown>
    )

    fireEvent.click(screen.getByText('a'))
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByLabelText(/Row 1 is in the prompt/)
      )
    )

    // A click on the next row closes the first form and opens the next one.
    // The first form's deferred close must not pull focus back to its row.
    const rowB = screen.getByText('b')
    fireEvent.pointerDown(rowB)
    fireEvent.click(rowB)
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))
    expect(screen.queryByLabelText(/Row 1 is in the prompt/)).toBeNull()
    expect(document.activeElement).toBe(
      screen.getByLabelText(/Row 2 is in the prompt/)
    )
  })

  it('keeps a typed note when the user clicks its row or outside the form', async () => {
    mockSetRow.mockReset()
    useChatStore.setState({
      pendingTextFiles: {
        s5: [{ id: 'tf', tableRows: { tableKey: 't5', rows: [0] } }],
      },
    } as never)
    render(
      <Markdown sessionId="s5" tableKey="t5">
        {'| Name |\n| --- |\n| a |\n| b |'}
      </Markdown>
    )
    const rowA = screen.getByText('a')
    const noteLabel = /Row 1 is in the prompt/

    fireEvent.click(rowA)
    fireEvent.change(screen.getByLabelText(noteLabel), {
      target: { value: 'draft' },
    })
    // Radix starts to listen for outside clicks one tick after it opens.
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))

    // A click on the row of the open form keeps the form and the draft.
    fireEvent.pointerDown(rowA)
    fireEvent.click(rowA)
    const note = screen.getByLabelText(noteLabel) as HTMLTextAreaElement
    expect(note.value).toBe('draft')
    expect(document.activeElement).toBe(note)

    // Escape discards the draft and returns focus to the row.
    fireEvent.keyDown(note, { key: 'Escape' })
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))
    expect(screen.queryByLabelText(noteLabel)).toBeNull()
    expect(mockSetRow).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(rowA.closest('tr'))

    // A click outside the form saves a changed note.
    fireEvent.click(rowA)
    fireEvent.change(screen.getByLabelText(noteLabel), {
      target: { value: 'kept' },
    })
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))
    // Radix Popover dismisses on the click that follows the outside pointerdown.
    fireEvent.pointerDown(document.body)
    fireEvent.click(document.body)
    expect(mockSetRow).toHaveBeenCalledWith(
      's5',
      't5',
      0,
      expect.any(Array),
      'kept'
    )
  })

  it('links inline code that holds only a web URL', () => {
    const { container } = render(
      <Markdown>
        {'Open `https://dev.example.ts.net:20420/app/x` and `npm test`.'}
      </Markdown>
    )
    const link = screen.getByRole('link', {
      name: 'https://dev.example.ts.net:20420/app/x',
    })
    expect(link.getAttribute('href')).toBe(
      'https://dev.example.ts.net:20420/app/x'
    )
    expect(link.querySelector('code')).not.toBeNull()
    expect(container.querySelectorAll('a')).toHaveLength(1)
  })

  it('does not nest a link for inline code already inside a link', () => {
    const { container } = render(
      <Markdown>{'[`https://a.example/x`](https://b.example/y)'}</Markdown>
    )
    const links = container.querySelectorAll('a')
    expect(links).toHaveLength(1)
    expect(links[0]?.getAttribute('href')).toBe('https://b.example/y')
  })

  it('puts a decorative link icon inside the link without changing its text', () => {
    const { container } = render(
      <Markdown>
        {
          'See [the report](out/report.pdf) and [docs](https://docs.example/x).\n\n```\n[x](y.ts)\n```'
        }
      </Markdown>
    )
    const report = screen.getByRole('link', { name: 'the report' })
    expect(report.textContent?.trim()).toBe('the report')
    expect(report.querySelector('[data-link-icon="pdf"]')).not.toBeNull()

    // Web links get a globe; no favicon request is made.
    const docs = screen.getByRole('link', { name: 'docs' })
    expect(docs.querySelector('[data-link-icon="web"]')).not.toBeNull()
    expect(container.querySelector('img')).toBeNull()

    // Fenced code stays plain text.
    expect(container.querySelector('pre svg')).toBeNull()
  })

  describe('remote images', () => {
    it('load only after a click on the placeholder', () => {
      const { container } = render(
        <Markdown>{'![Chart](https://cdn.click-a.example/chart.png)'}</Markdown>
      )
      expect(container.querySelector('img')).toBeNull()
      const placeholder = screen.getByRole('button', {
        name: 'Load image: Chart from cdn.click-a.example',
      })

      fireEvent.click(placeholder)

      expect(container.querySelector('img')?.getAttribute('src')).toBe(
        'https://cdn.click-a.example/chart.png'
      )
    })

    it('stay loaded when the message renders again', () => {
      const md = '![Chart](https://cdn.click-b.example/chart.png)'
      const { unmount } = render(<Markdown>{md}</Markdown>)
      fireEvent.click(screen.getByRole('button', { name: /Chart/ }))
      unmount()

      const { container } = render(<Markdown>{md}</Markdown>)
      expect(container.querySelector('img')).not.toBeNull()
    })

    it('load a badge inside a link without following the link', () => {
      const { container } = render(
        <Markdown>
          {'[![CI](https://img.click-c.example/b.svg)](https://ci.example/run)'}
        </Markdown>
      )
      const link = container.querySelector('a[href="https://ci.example/run"]')
      // A link around an image gets no link icon.
      expect(link?.querySelector('[data-link-icon]')).toBeNull()

      const placeholder = screen.getByRole('button', { name: /CI/ })
      const clicked = fireEvent.click(placeholder)

      expect(clicked).toBe(false) // default action (navigation) prevented
      expect(link?.querySelector('img')).not.toBeNull()
    })

    it('do not block data URLs or same-origin images', () => {
      const { container } = render(
        <Markdown>{`![b](${window.location.origin}/api/x.png)`}</Markdown>
      )
      expect(container.querySelector('img')).not.toBeNull()
      expect(container.querySelector('[data-remote-placeholder]')).toBeNull()
    })
  })

  describe('raw HTML sanitizing', () => {
    it('removes script vectors from raw HTML', () => {
      const { container } = render(
        <Markdown>
          {
            'hi\n\n<iframe srcdoc="<script>parent.x=1</script>"></iframe>\n\n<script>window.x=1</script>\n\n<img src="/api/a.png" onerror="alert(1)">\n\n<a href="javascript:alert(1)">bad</a>\n\n<div style="background:url(https://t.example/p.png)">styled</div>\n\n<object data="x"></object><embed src="x">'
          }
        </Markdown>
      )
      expect(
        container.querySelector('iframe, script, object, embed, [style]')
      ).toBeNull()
      expect(container.querySelector('img')?.getAttribute('onerror')).toBeNull()
      expect(container.querySelector('a[href^="javascript"]')).toBeNull()
      // Text content is kept.
      expect(container.textContent).toContain('styled')
    })

    it('drops <source srcset> so pictures cannot load remote images', () => {
      const { container } = render(
        <Markdown>
          {
            '<picture><source srcset="https://t.example/dark.png"><img src="https://t.example/light.png" alt="Logo"></picture>'
          }
        </Markdown>
      )
      expect(container.querySelector('source')).toBeNull()
      expect(container.querySelector('img')).toBeNull()
      expect(screen.getByRole('button', { name: /Logo/ })).toBeTruthy()
    })

    it('keeps the HTML that replies use (details, summary, sized icons)', () => {
      const { container } = render(
        <Markdown>
          {
            '<details open><summary>More</summary>\n\nBody <kbd>K</kbd> <sub>s</sub>\n\n</details>'
          }
        </Markdown>
      )
      expect(
        container.querySelector('details[open] summary')?.textContent
      ).toBe('More')
      expect(container.querySelector('kbd')?.textContent).toBe('K')
    })

    it('jumps to footnotes inside the message', () => {
      const scrollIntoView = vi.fn()
      Element.prototype.scrollIntoView = scrollIntoView
      render(<Markdown>{'Claim[^1].\n\n[^1]: Source.'}</Markdown>)

      const ref = screen.getByRole('link', { name: '1' })
      const clicked = fireEvent.click(ref)

      expect(clicked).toBe(false)
      expect(scrollIntoView).toHaveBeenCalledTimes(1)
      expect(ref.getAttribute('target')).toBeNull()
    })
  })

  it('opens relative file links in the active worktree viewer', () => {
    useChatStore.setState({ activeWorktreePath: '/repo/worktree' })
    useUIStore.getState().setViewingFilePath(null)

    render(<Markdown>{'[screenshot](coolify-sponsors.png)'}</Markdown>)
    fireEvent.click(screen.getByRole('link', { name: 'screenshot' }))

    expect(useUIStore.getState().viewingFilePath).toBe(
      '/repo/worktree/coolify-sponsors.png'
    )
  })

  it.each([
    ['/repo/app/Job.php:20', '/repo/app/Job.php'],
    ['/repo/app/Job.php:20:5', '/repo/app/Job.php'],
    ['app/Job.php#L20', '/repo/worktree/app/Job.php'],
    ['app/Job.php#L20-L30', '/repo/worktree/app/Job.php'],
  ])('strips the line reference from file link %s', (href, expected) => {
    useChatStore.setState({ activeWorktreePath: '/repo/worktree' })
    useUIStore.getState().setViewingFilePath(null)

    render(<Markdown>{`[Job](${href})`}</Markdown>)
    fireEvent.click(screen.getByRole('link', { name: 'Job' }))

    expect(useUIStore.getState().viewingFilePath).toBe(expected)
  })

  it('opens inline-code file paths in the viewer on click', () => {
    useChatStore.setState({ activeWorktreePath: '/repo/worktree' })
    useUIStore.getState().setViewingFilePath(null)

    render(<Markdown>{'See `docs/hello.txt` and `bun run dev`.'}</Markdown>)
    fireEvent.click(screen.getByText('bun run dev'))
    expect(useUIStore.getState().viewingFilePath).toBeNull()

    fireEvent.click(screen.getByText('docs/hello.txt'))
    expect(useUIStore.getState().viewingFilePath).toBe(
      '/repo/worktree/docs/hello.txt'
    )
  })

  it('preserves ordered-list start attributes from parsed markdown', () => {
    const { container } = render(
      <Markdown>{'1. First\n\nInterlude\n\n2. Second'}</Markdown>
    )

    const orderedLists = Array.from(container.querySelectorAll('ol'))

    expect(orderedLists).toHaveLength(2)
    expect(orderedLists[0]?.getAttribute('start')).toBeNull()
    expect(orderedLists[1]?.getAttribute('start')).toBe('2')
  })

  it('continues top-level numbering when 2nd-level bullets interrupt the list (issue #200)', () => {
    // LLMs often emit unindented sub-bullets and restart every parent at "1."
    const md = `1. **Define architecture**
- Pick default backend
- Decide on fallbacks

1. **Centralize resolution**
- Create helper
- Replace call sites

1. **Make migrations**
- Apply to all
- Ensure consistency`

    const { container } = render(<Markdown>{md}</Markdown>)

    const orderedLists = Array.from(container.querySelectorAll('ol'))
    // One continuous ordered list — browser markers are 1, 2, 3
    expect(orderedLists).toHaveLength(1)

    const topLevelItems = Array.from(orderedLists[0]?.children ?? []).filter(
      el => el.tagName === 'LI'
    )
    expect(topLevelItems).toHaveLength(3)

    // Each top-level item nests its bullet children
    for (const li of topLevelItems) {
      const nestedUl = li.querySelector(':scope > ul')
      expect(nestedUl).not.toBeNull()
      expect(nestedUl?.querySelectorAll(':scope > li').length).toBe(2)
    }

    expect(container.textContent).toContain('Define architecture')
    expect(container.textContent).toContain('Centralize resolution')
    expect(container.textContent).toContain('Make migrations')
  })

  it('keeps properly indented nested lists as a single ordered list', () => {
    const md = `1. First
   - a
   - b
2. Second
   - c
3. Third`

    const { container } = render(<Markdown>{md}</Markdown>)
    const orderedLists = Array.from(container.querySelectorAll('ol'))

    expect(orderedLists).toHaveLength(1)
    const topLevelItems = Array.from(orderedLists[0]?.children ?? []).filter(
      el => el.tagName === 'LI'
    )
    expect(topLevelItems).toHaveLength(3)
  })

  it('keeps list marker gutters inside the markdown box', () => {
    const { container } = render(
      <div className="overflow-x-hidden">
        <Markdown>{'1. First\n2. Second\n\n- Bullet'}</Markdown>
      </div>
    )

    const orderedList = container.querySelector('ol')
    const unorderedList = container.querySelector('ul')

    // Ordered lists need pl-8 so two-digit markers ("10.") are not clipped by
    // overflow-x-hidden ancestors (issue #542). Unordered bullets stay pl-6.
    expect(orderedList?.className).toContain('pl-8')
    expect(orderedList?.className).not.toContain('ml-6')
    expect(orderedList?.className).not.toMatch(/(?:^|\s)pl-6(?:\s|$)/)
    expect(unorderedList?.className).toContain('pl-6')
    expect(unorderedList?.className).not.toContain('ml-6')
  })

  it('uses a wide enough ordered-list gutter for double-digit markers (issue #542)', () => {
    const md = Array.from(
      { length: 12 },
      (_, i) => `${i + 1}. Item ${i + 1}`
    ).join('\n')

    const { container } = render(
      <div className="overflow-x-hidden">
        <Markdown>{md}</Markdown>
      </div>
    )

    const orderedList = container.querySelector('ol')

    expect(orderedList?.className).toContain('pl-8')
    expect(orderedList?.className).not.toMatch(/(?:^|\s)pl-6(?:\s|$)/)
    expect(screen.getByText('Item 10')).toBeInTheDocument()
    expect(screen.getByText('Item 11')).toBeInTheDocument()
    expect(screen.getByText('Item 12')).toBeInTheDocument()
  })

  it('uses a wider ordered-list gutter for tool-call markdown', () => {
    const { container } = render(
      <Markdown variant="tool-call">
        {
          '1. First\n2. Second\n3. Third\n4. Fourth\n5. Fifth\n6. Sixth\n7. Seventh\n8. Eighth\n9. Ninth\n10. Tenth\n11. Eleventh'
        }
      </Markdown>
    )

    const orderedList = container.querySelector('ol')

    expect(orderedList?.className).toContain('pl-8')
    expect(orderedList?.className).not.toMatch(/(?:^|\s)pl-6(?:\s|$)/)
    expect(screen.getByText('Tenth')).toBeInTheDocument()
    expect(screen.getByText('Eleventh')).toBeInTheDocument()
  })

  it('auto-completes incomplete markdown while streaming', () => {
    const { container } = render(
      <Markdown streaming>{'### Birds\n1. Sparrow\n2. Robin\n```ts'}</Markdown>
    )

    expect(container.querySelectorAll('ol')).toHaveLength(1)
    expect(container.querySelector('pre')).not.toBeNull()
  })

  it('renders raw HTML in completed messages', () => {
    const { container } = render(
      <Markdown>{'before <b>bold</b> after'}</Markdown>
    )

    expect(container.querySelector('b')).not.toBeNull()
    expect(container.querySelector('b')?.textContent).toBe('bold')
  })

  it('skips the rehype-raw HTML pass while streaming', () => {
    const { container } = render(
      <Markdown streaming>{'before <b>bold</b> after'}</Markdown>
    )

    expect(container.querySelector('b')).toBeNull()
    expect(container.textContent).toContain('<b>bold</b>')
  })

  it('converts app-data image paths into loadable file URLs', () => {
    const { container } = render(
      <Markdown>
        {
          '![Linear screenshot](</Users/me/Library/Application Support/com.jean.desktop/linear-context-images/ENG-123/image.png>)'
        }
      </Markdown>
    )

    const image = container.querySelector('img')

    expect(image?.getAttribute('src')).toBe(
      '/api/files/linear-context-images/ENG-123/image.png'
    )
  })

  it('routes app-data images through the session owner, not the local transport', () => {
    const path = '/root/.local/share/com.jean.desktop/pasted-images/shot.png'
    const { container, rerender } = render(
      <Markdown sessionId="remote-1:session-1">{`![Shot](${path})`}</Markdown>
    )
    expect(container.querySelector('img')?.getAttribute('src')).toBe(
      `https://jean.example/api/files/${encodeURIComponent(path)}?token=image-token`
    )

    rerender(
      <Markdown sessionId="local:session-1">{`![Shot](${path})`}</Markdown>
    )
    expect(container.querySelector('img')?.getAttribute('src')).toBe(
      '/api/files/pasted-images/shot.png'
    )
  })

  it.each([undefined, 'local:session-1', 'remote-1:session-1'])(
    'loads screenshots outside app data from their owner (%s)',
    async sessionId => {
      mockReadImage.mockReset()
      mockReadImage.mockResolvedValue('shot')
      const { container } = render(
        <Markdown sessionId={sessionId}>
          {'![Shot](/tmp/browser-shot.png)'}
        </Markdown>
      )
      await waitFor(() => {
        expect(container.querySelector('img')?.getAttribute('src')).toBe(
          `/${sessionId?.split(':')[0] ?? 'local'}/media-preview/shot`
        )
      })
      expect(mockReadImage).toHaveBeenCalledWith(
        sessionId?.split(':')[0],
        'open_media_preview',
        { path: '/tmp/browser-shot.png' }
      )
    }
  )

  it('renders a screenshots block as a card stack that opens a gallery', async () => {
    mockReadImage.mockReset()
    mockReadImage.mockImplementation(
      async (_server: unknown, _cmd: string, { path }: { path: string }) =>
        btoa(path)
    )
    const paths = ['/tmp/a.png', '/tmp/b.png', '/tmp/c.png', '/tmp/d.png']
    const content = `Done.\n\n\`\`\`screenshots\n${paths.join('\n')}\n- https://x.dev/e.png\n\`\`\``
    const { rerender } = render(
      <Markdown sessionId="remote-1:session-1" streaming>
        {content}
      </Markdown>
    )
    // Streaming keeps the raw block until the message completes
    expect(screen.getByRole('button', { name: 'Copy code' })).toBeTruthy()

    rerender(
      <>
        <Markdown sessionId="remote-1:session-1">{content}</Markdown>
        <PreviewDialogHost />
      </>
    )
    const stack = screen.getByRole('button', { name: 'Open 5 screenshots' })
    // Only the front card and two back cards load
    expect(mockReadImage).toHaveBeenCalledWith(
      'remote-1',
      'open_media_preview',
      {
        path: '/tmp/c.png',
      }
    )
    expect(mockReadImage).not.toHaveBeenCalledWith(
      'remote-1',
      'open_media_preview',
      { path: '/tmp/d.png' }
    )

    fireEvent.click(stack)
    expect(await screen.findByText('1 / 5')).toBeTruthy()
    // Keep the loaded slides through navigation, including wraparound.
    const first = await screen.findByRole('img', { name: 'a.png' })
    const gallery = within(screen.getByTestId('zoomable-image'))
    const next = await gallery.findByAltText('b.png')
    fireEvent.click(screen.getByRole('button', { name: 'Next image' }))
    expect(screen.getByText('2 / 5')).toBeTruthy()
    expect(screen.getByRole('img', { name: 'b.png' })).toBe(next)
    expect(first.isConnected).toBe(true)
    const downloads: string[] = []
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        downloads.push(this.getAttribute('href') ?? '')
      })
    try {
      fireEvent.click(screen.getByRole('button', { name: 'Download b.png' }))
      expect(downloads).toEqual(['/remote-1//tmp/b.png?download=true'])
    } finally {
      click.mockRestore()
    }
    fireEvent.click(screen.getByRole('button', { name: 'Previous image' }))
    fireEvent.click(screen.getByRole('button', { name: 'Previous image' }))
    expect(screen.getByText('5 / 5')).toBeTruthy()
    const last = await screen.findByRole('img', { name: 'e.png' })
    const wrapped = await gallery.findByAltText('a.png')
    expect(last.getAttribute('src')).toBe('https://x.dev/e.png')
    expect(
      screen.getByRole('link', { name: 'Download e.png' })
    ).toHaveAttribute('href', 'https://x.dev/e.png')

    // Arrow keys step while open, and reach the app again after close
    const right = () => fireEvent.keyDown(document.body, { key: 'ArrowRight' })
    expect(right()).toBe(false)
    expect(screen.getByRole('img', { name: 'a.png' })).toBe(wrapped)
    expect(screen.getByText('1 / 5')).toBeTruthy()
    act(() => usePreviewStore.getState().closePreview())
    expect(right()).toBe(true)
  })

  it('opens content images full screen but keeps small icons inline', async () => {
    act(() => usePreviewStore.getState().closePreview())
    render(
      <>
        <Markdown>
          {
            'Icon <img src="/api/icon.svg" width="16" height="16" alt="icon">\n\n<img src="/api/shot.png" width="1330" height="708" alt="Shot">'
          }
        </Markdown>
        <PreviewDialogHost />
      </>
    )
    expect(
      screen.queryByRole('button', { name: 'Open image: icon' })
    ).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Open image: Shot' }))
    const preview = await screen.findByAltText('shot.png')
    expect(preview.getAttribute('src')).toBe('/api/shot.png')
    expect(
      screen.getByRole('link', { name: 'Download shot.png' })
    ).toHaveAttribute('href', '/api/shot.png')
  })

  it('does not display the previous server image after switching sessions', async () => {
    mockReadImage.mockReset()
    let completeFirst!: (result: string) => void
    mockReadImage
      .mockImplementationOnce(
        () =>
          new Promise(resolve => {
            completeFirst = resolve
          })
      )
      .mockResolvedValueOnce('new')
    const content = '![Shot](/tmp/browser-shot.png)'
    const { container, rerender } = render(
      <Markdown sessionId="remote-1:session-1">{content}</Markdown>
    )
    rerender(<Markdown sessionId="remote-2:session-2">{content}</Markdown>)
    await waitFor(() => {
      expect(container.querySelector('img')?.getAttribute('src')).toBe(
        '/remote-2/media-preview/new'
      )
    })
    completeFirst('old')
    await waitFor(() => {
      expect(container.querySelector('img')?.getAttribute('src')).toBe(
        '/remote-2/media-preview/new'
      )
    })
  })

  it('keeps HTTPS images unchanged without reading them as files', () => {
    mockReadImage.mockReset()
    const url = 'https://example.com/screenshot.png'
    const { container } = render(
      <Markdown sessionId="remote-1:session-1">{`![Shot](${url})`}</Markdown>
    )
    fireEvent.click(screen.getByRole('button', { name: /Load image: Shot/ }))
    expect(container.querySelector('img')?.getAttribute('src')).toBe(url)
    expect(mockReadImage).not.toHaveBeenCalled()
  })

  it('preserves spaces from Grok-style word-boundary stream deltas', () => {
    const chunks = [
      "I'll",
      ' add',
      ' SQ',
      'Lite',
      ' backup',
      ' encryption',
      ' using',
      ' a',
      ' key',
      ' from',
      ' `.',
      'env',
      '`',
      ' (',
      'Bun',
      ' crypto',
      ',',
      ' no',
      ' `',
      'age',
      '`',
      ' dependency',
      ').',
      ' Checking',
      ' the',
      ' project',
    ]
    let acc = ''
    for (const c of chunks) {
      acc += c
      const { container } = render(<Markdown streaming>{acc}</Markdown>)
      const text = container.textContent ?? ''
      expect(text.includes("I'lladd")).toBe(false)
      if (acc.includes(' add')) {
        expect(text).toMatch(/I'll\s+add/)
      }
    }
    const { container } = render(<Markdown streaming>{acc}</Markdown>)
    expect(container.textContent).toContain("I'll add SQLite backup")
    expect(container.textContent).toContain('Bun crypto')
    expect(container.textContent).not.toContain('Buncrypto')
  })

  it('keeps mid-string spaces after remend when content ends with a single space', () => {
    // remend strips one trailing space for incomplete-markdown heuristics.
    // We restore it; HTML may still collapse the visual trailing space, but
    // mid-word spaces must remain so the next delta does not look glued on.
    const { container } = render(
      <Markdown streaming>{"I'll add SQLite "}</Markdown>
    )
    expect(container.textContent).toContain("I'll add SQLite")
    expect(container.textContent).not.toContain("I'lladd")
  })
})

describe('headingBefore', () => {
  it('returns the nearest heading above the table', () => {
    const source =
      '## Report\n\n### Storage, databases, DNS, proxy\n\nSome text.\n\n| a |\n| - |'
    expect(headingBefore(source, source.indexOf('| a |'))).toBe(
      'Storage, databases, DNS, proxy'
    )
  })

  it('accepts a bold-only line as a heading', () => {
    const source = '**High (fix before release):**\n\n| a |\n| - |'
    expect(headingBefore(source, source.indexOf('| a |'))).toBe(
      'High (fix before release)'
    )
  })

  it('returns null when there is no heading', () => {
    const source = 'Plain **bold** text.\n\n| a |\n| - |'
    expect(headingBefore(source, source.indexOf('| a |'))).toBeNull()
  })
})

describe('inline media links', () => {
  it('opens a sandbox video in the gallery with the owner’s range preview and download', async () => {
    mockReadImage.mockResolvedValue('clip')
    const { container } = render(
      <>
        <Markdown sessionId="remote-1:s">
          {'**[Watch](sandbox:/mnt/data/a%20clip.mp4)**'}
        </Markdown>
        <PreviewDialogHost />
      </>
    )
    const inline = container.querySelector('video')
    expect(inline?.getAttribute('src')).toBe('/remote-1//mnt/data/a clip.mp4')
    fireEvent.click(screen.getByText('Watch'))
    const dialog = await screen.findByRole('dialog')
    const player = within(dialog).getByLabelText('a clip.mp4')
    fireEvent.error(player)
    await waitFor(() =>
      expect(player.getAttribute('src')).toBe('/remote-1/media-preview/clip')
    )
    const downloads: string[] = []
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        downloads.push(this.getAttribute('href') ?? '')
      })
    try {
      fireEvent.click(
        within(dialog).getByRole('button', { name: 'Download a clip.mp4' })
      )
      expect(downloads).toEqual([
        '/remote-1//mnt/data/a clip.mp4?download=true',
      ])
    } finally {
      click.mockRestore()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }))
    }
  })

  it('only loads the requested web resource after a click and resets when its URL changes', () => {
    const url = 'https://example.com/film.MP4?sig=one#t=4'
    const { container, rerender } = render(
      <Markdown>{`[Play reel](${url})`}</Markdown>
    )
    expect(container.querySelector('video')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Play video' }))
    expect(container.querySelector('video')?.getAttribute('src')).toBe(url)
    rerender(<Markdown>{'https://example.com/film.MP4?sig=two'}</Markdown>)
    expect(container.querySelector('video')).toBeNull()
    expect(
      screen.getByRole('link', { name: 'Download film.MP4' })
    ).toHaveAttribute('href', 'https://example.com/film.MP4?sig=two')
  })

  it('plays and downloads a relative path from the message owner, even when another worktree is active', async () => {
    const initial = useChatStore.getState()
    const downloads: string[] = []
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        downloads.push(this.getAttribute('href') ?? '')
      })
    try {
      useChatStore.setState({
        activeWorktreePath: '/other',
        sessionWorktreeMap: { 'remote-1:s': 'remote-1:wt' },
        worktreePaths: { 'remote-1:wt': '/repo' },
      })
      const { container } = render(
        <Markdown sessionId="remote-1:s">
          {'[Listen](assets/my%20track.mp3)'}
        </Markdown>
      )
      expect(container.querySelector('audio')?.getAttribute('src')).toBe(
        '/remote-1//repo/assets/my track.mp3'
      )
      fireEvent.click(
        screen.getByRole('button', { name: 'Download my track.mp3' })
      )
      await waitFor(() =>
        expect(downloads).toEqual([
          '/remote-1//repo/assets/my track.mp3?download=true',
        ])
      )
    } finally {
      click.mockRestore()
      act(() => useChatStore.setState(initial))
    }
  })

  it('renders an inline file after streaming without turning fenced code into a player', () => {
    const content = 'Play `/tmp/voice.ogg`\n\n```\n/tmp/voice.ogg\n```'
    const { container, rerender } = render(
      <Markdown streaming>{content}</Markdown>
    )
    expect(container.querySelector('audio')).toBeNull()
    rerender(<Markdown>{content}</Markdown>)
    expect(container.querySelectorAll('audio')).toHaveLength(1)
    expect(container.querySelector('audio')?.getAttribute('src')).toBe(
      '/local//tmp/voice.ogg'
    )
  })
})
