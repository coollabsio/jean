import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { blankTabUrl, useBrowserStore } from '@/store/browser-store'
import {
  browserBackend,
  openBrowserTabFromNewWindow,
  useAnyBlockingModalOpen,
  useBrowserEvents,
  useBrowserTabActions,
} from './useBrowserPane'

const invokeMock = vi.hoisted(() => vi.fn())
const listenMock = vi.hoisted(() => vi.fn())
const resolveMock = vi.hoisted(() =>
  vi.fn(async (url: string) => ({ url, note: null as string | null }))
)

vi.mock('@/lib/transport', () => ({
  invoke: invokeMock,
  listen: listenMock,
}))

vi.mock('@/lib/environment', () => ({
  isNativeApp: () => true,
}))

vi.mock('@/lib/remote-preview', () => ({
  resolveEmbeddedPreviewUrl: resolveMock,
  watchRemotePreviewForwards: () => () => undefined,
  isRemotePreviewError: (error: unknown) =>
    error instanceof Error &&
    (error as { remotePreview?: boolean }).remotePreview === true,
  remotePreviewLoadError: (url: string, note?: string | null) =>
    note ? `Could not load ${url}. ${note}` : null,
}))

describe('useBrowserTabActions grab integration', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    document.documentElement.className = ''
    invokeMock.mockResolvedValue(undefined)
    resolveMock.mockReset()
    resolveMock.mockImplementation(async (url: string) => ({
      url,
      note: null,
    }))
    useBrowserStore.setState({
      tabs: {
        wt: [
          {
            id: 'tab-1',
            worktreeId: 'wt',
            url: 'about:blank',
            title: '',
            isLoading: false,
            error: null,
          },
        ],
      },
      activeTabIds: { wt: 'tab-1' },
    })
  })

  it('invokes the native React Grab injection command for the active tab', async () => {
    document.documentElement.classList.add('dark')
    const { result } = renderHook(() => useBrowserTabActions('tab-1'))

    await result.current.enableGrab()

    expect(invokeMock).toHaveBeenCalledWith('browser_enable_grab', {
      tabId: 'tab-1',
      theme: 'dark',
    })
  })

  it('navigates the webview to the remote preview URL', async () => {
    resolveMock.mockResolvedValueOnce({
      url: 'http://127.0.0.1:5173/app',
      note: 'Remote preview via SSH forward: build.example port 5173 → 127.0.0.1:5173.',
    })
    const { result } = renderHook(() => useBrowserTabActions('tab-1'))

    await result.current.navigate('http://localhost:5173/app')

    expect(invokeMock).toHaveBeenCalledWith('browser_navigate', {
      tabId: 'tab-1',
      url: 'http://127.0.0.1:5173/app',
    })
    expect(useBrowserStore.getState().getTabs('wt')[0]?.previewNote).toContain(
      'SSH forward'
    )
  })

  it('shows the forward failure and does not open this computer', async () => {
    const error = new Error(
      'Port 3000 is already in use on this computer, so the remote preview forward could not start.'
    )
    Object.assign(error, { remotePreview: true })
    resolveMock.mockRejectedValueOnce(error)
    const { result } = renderHook(() => useBrowserTabActions('tab-1'))

    await result.current.navigate('http://localhost:3000')

    expect(invokeMock).not.toHaveBeenCalled()
    expect(useBrowserStore.getState().getTabs('wt')[0]?.error).toContain(
      'already in use'
    )
    expect(useBrowserStore.getState().getTabs('wt')[0]?.isLoading).toBe(false)
  })
})

function resetBrowserStore(): void {
  useBrowserStore.setState({
    tabs: {},
    activeTabIds: {},
    modalOpen: {},
  })
}

describe('openBrowserTabFromNewWindow', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    resetBrowserStore()
  })

  it('opens an http(s) url as a new tab in the source worktree pane', () => {
    const sourceId = useBrowserStore
      .getState()
      .addTab('worktree-1', 'https://example.com')
    useBrowserStore.getState().addTab('worktree-2', 'https://other.example')
    useBrowserStore.getState().setModalOpen('worktree-1', true)

    const createdId = openBrowserTabFromNewWindow(
      sourceId,
      'https://example.com/docs'
    )

    const tabs = useBrowserStore.getState().getTabs('worktree-1')
    expect(createdId).toBe(tabs[1]?.id)
    expect(tabs.map(tab => tab.url)).toEqual([
      'https://example.com',
      'https://example.com/docs',
    ])
    expect(useBrowserStore.getState().activeTabIds['worktree-1']).toBe(
      createdId
    )
    expect(useBrowserStore.getState().getTabs('worktree-2')).toHaveLength(1)
    expect(useBrowserStore.getState().modalOpen['worktree-1']).toBe(true)
  })

  it('keeps a localhost popup url for the webview to preview-resolve', () => {
    const sourceId = useBrowserStore
      .getState()
      .addTab('worktree-1', 'https://example.com')

    const createdId = openBrowserTabFromNewWindow(
      sourceId,
      'http://localhost:3000/app'
    )

    const tabs = useBrowserStore.getState().getTabs('worktree-1')
    expect(createdId).toBe(tabs[1]?.id)
    expect(tabs[1]?.url).toBe('http://localhost:3000/app')
    expect(resolveMock).not.toHaveBeenCalled()
    expect(invokeMock).not.toHaveBeenCalled()
  })

  it('opens a blank tab for an empty new-window url', () => {
    const sourceId = useBrowserStore
      .getState()
      .addTab('worktree-1', 'https://example.com')

    const createdId = openBrowserTabFromNewWindow(sourceId, '   ')

    const tabs = useBrowserStore.getState().getTabs('worktree-1')
    expect(tabs).toHaveLength(2)
    expect(tabs[1]?.id).toBe(createdId)
    expect(tabs[1]?.url).toBe(blankTabUrl())
  })

  it('ignores an unknown source tab and non-http urls', () => {
    const sourceId = useBrowserStore
      .getState()
      .addTab('worktree-1', 'https://example.com')

    expect(
      openBrowserTabFromNewWindow('missing-tab', 'https://example.com/next')
    ).toBeNull()
    expect(
      openBrowserTabFromNewWindow(sourceId, 'javascript:alert(1)')
    ).toBeNull()
    expect(openBrowserTabFromNewWindow(sourceId, 'file:///tmp/x')).toBeNull()
    expect(useBrowserStore.getState().getTabs('worktree-1')).toHaveLength(1)
  })
})

describe('useBrowserEvents new window', () => {
  const handlers = new Map<string, (event: { payload: unknown }) => void>()

  beforeEach(() => {
    vi.clearAllMocks()
    resetBrowserStore()
    handlers.clear()
    listenMock.mockImplementation(
      async (event: string, handler: (event: { payload: unknown }) => void) => {
        handlers.set(event, handler)
        return () => undefined
      }
    )
  })

  it('creates a Jean tab when browser:new-window fires', () => {
    const sourceId = useBrowserStore
      .getState()
      .addTab('worktree-1', 'https://example.com')
    renderHook(() => useBrowserEvents())

    const handler = handlers.get('browser:new-window')
    expect(handler).toBeTypeOf('function')
    handler?.({
      payload: { tabId: sourceId, url: 'https://example.com/from-blank' },
    })

    expect(
      useBrowserStore
        .getState()
        .getTabs('worktree-1')
        .map(tab => tab.url)
    ).toEqual(['https://example.com', 'https://example.com/from-blank'])
  })

  it('does not show an error when a new blank tab loads', () => {
    const blank = blankTabUrl()
    const tabId = useBrowserStore.getState().addTab('worktree-1')
    useBrowserStore.getState().setRequestedUrl(tabId, blank)
    renderHook(() => useBrowserEvents())

    handlers.get('browser:loaded')?.({
      payload: { tabId, url: 'data:text/html,%3C!DOCTYPE%20html%3E' },
    })

    const tab = useBrowserStore.getState().getTabs('worktree-1')[0]
    expect(tab?.error).toBeNull()
    expect(tab?.requestedUrl).toBeNull()
  })

  it('shows an error when a real page falls back to a blank page', () => {
    const tabId = useBrowserStore
      .getState()
      .addTab('worktree-1', 'https://example.invalid')
    useBrowserStore.getState().setRequestedUrl(tabId, 'https://example.invalid')
    renderHook(() => useBrowserEvents())

    handlers.get('browser:loaded')?.({
      payload: { tabId, url: 'about:blank' },
    })

    expect(
      useBrowserStore.getState().getTabs('worktree-1')[0]?.error
    ).toContain("Couldn't load https://example.invalid")
  })
})

describe('useAnyBlockingModalOpen port menu', () => {
  it('hides the webview while the port picker menu is open', async () => {
    const { result } = renderHook(() => useAnyBlockingModalOpen())
    expect(result.current).toBe(false)

    const menu = document.createElement('div')
    menu.setAttribute('role', 'menu')
    menu.setAttribute('data-state', 'open')
    menu.setAttribute('data-browser-port-menu', '')
    document.body.appendChild(menu)

    await waitFor(() => {
      expect(result.current).toBe(true)
    })

    menu.remove()
    await waitFor(() => {
      expect(result.current).toBe(false)
    })
  })

  it('leaves unrelated menus alone', async () => {
    const { result } = renderHook(() => useAnyBlockingModalOpen())
    const menu = document.createElement('div')
    menu.setAttribute('role', 'menu')
    menu.setAttribute('data-state', 'open')
    document.body.appendChild(menu)

    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 20))
    })
    expect(result.current).toBe(false)
    menu.remove()
  })
})

describe('browserBackend window commands', () => {
  it('sends a tab the next command only after the last one ended', async () => {
    const sent: string[] = []
    const finish: (() => void)[] = []
    invokeMock.mockReset()
    invokeMock.mockImplementation(
      (command: string, args: { visible?: boolean }) => {
        sent.push(
          command === 'browser_set_bounds'
            ? 'bounds'
            : `visible=${args.visible}`
        )
        return new Promise<void>(resolve => finish.push(resolve))
      }
    )
    const bounds = { x: 10, y: 0, width: 1, height: 1 }

    const hidden = browserBackend.setVisible('tab-q', false)
    const placed = browserBackend.setBounds('tab-q', bounds)
    const shown = browserBackend.setVisible('tab-q', true)

    await waitFor(() => expect(sent).toEqual(['visible=false']))
    finish[0]?.()
    await hidden
    await waitFor(() => expect(sent).toEqual(['visible=false', 'bounds']))
    finish[1]?.()
    await placed
    await waitFor(() =>
      expect(sent).toEqual(['visible=false', 'bounds', 'visible=true'])
    )
    finish[2]?.()
    await shown
  })

  it('still sends the next command after one fails', async () => {
    invokeMock.mockReset()
    invokeMock.mockRejectedValueOnce(new Error('tab not found'))
    invokeMock.mockResolvedValue(undefined)

    const failed = browserBackend.setVisible('tab-f', false)
    const shown = browserBackend.setVisible('tab-f', true)

    await expect(failed).rejects.toThrow('tab not found')
    await expect(shown).resolves.toBeUndefined()
    expect(invokeMock).toHaveBeenCalledTimes(2)
  })
})
