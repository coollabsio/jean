import { fireEvent, render, screen, waitFor } from '@/test/test-utils'
import type * as EnvironmentModule from '@/lib/environment'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { FileContentModal } from './FileContentModal'

const { invokeForOptionalServer } = vi.hoisted(() => ({
  invokeForOptionalServer: vi.fn(
    (serverId: string | undefined): Promise<unknown> =>
      Promise.resolve(serverId ? 'remote contents' : 'local contents')
  ),
}))

vi.mock('@/lib/transport', () => ({
  invokeForOptionalServer,
  convertProjectFileSrc: (server: string, path: string) =>
    `/${server}/${path.replace(/^\//, '')}`,
}))
vi.mock('@/hooks/use-theme', () => ({ useTheme: () => ({ theme: 'light' }) }))
vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({ data: undefined }),
}))
vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<typeof EnvironmentModule>()),
  canOpenInEditor: () => true,
}))
vi.mock('@/hooks/useSyntaxHighlighting', () => ({
  useSyntaxHighlighting: () => ({ html: '', isLoading: false, error: null }),
}))
vi.mock('@/components/ui/code-editor', () => ({
  default: () => <div data-testid="code-editor" />,
}))

describe('FileContentModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('streams media from its owner and resets the fallback when the owner changes', async () => {
    const filePath = '/project/track.MP3'
    const { rerender } = render(
      <FileContentModal filePath={filePath} serverId="one" onClose={vi.fn()} />
    )
    const audio = screen.getByLabelText('track.MP3', { selector: 'audio' })
    expect(audio).toHaveAttribute('src', '/one/project/track.MP3')
    expect(invokeForOptionalServer).not.toHaveBeenCalled()
    invokeForOptionalServer.mockResolvedValueOnce('preview-id')
    fireEvent.error(audio)
    await waitFor(() =>
      expect(audio).toHaveAttribute('src', '/one/media-preview/preview-id')
    )
    fireEvent.error(audio)
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Cannot play this audio'
    )
    rerender(
      <FileContentModal filePath={filePath} serverId="two" onClose={vi.fn()} />
    )
    expect(
      screen.getByLabelText('track.MP3', { selector: 'audio' })
    ).toHaveAttribute('src', '/two/project/track.MP3')
    rerender(
      <FileContentModal
        filePath="/project/clip.webm"
        serverId="two"
        onClose={vi.fn()}
      />
    )
    expect(audio.isConnected).toBe(false)
    expect(
      screen.getByLabelText('clip.webm', { selector: 'video' })
    ).toHaveAttribute('src', '/two/project/clip.webm')
  })

  it('keeps bounded playback on older servers', async () => {
    invokeForOptionalServer
      .mockRejectedValueOnce('Unknown command: open_media_preview')
      .mockResolvedValueOnce({ mimeType: 'audio/mpeg', data: 'YWJj' })
    render(
      <FileContentModal
        filePath="/outside/song.mp3"
        serverId="old"
        onClose={vi.fn()}
      />
    )
    const audio = screen.getByLabelText('song.mp3', { selector: 'audio' })
    fireEvent.error(audio)
    await waitFor(() =>
      expect(audio).toHaveAttribute('src', 'data:audio/mpeg;base64,YWJj')
    )
  })

  it('opens a loaded text file in view mode', async () => {
    render(
      <FileContentModal
        filePath="/project/README.txt"
        serverId={undefined}
        onClose={vi.fn()}
      />
    )

    expect(await screen.findByText('local contents')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeInTheDocument()
    expect(screen.queryByTestId('code-editor')).not.toBeInTheDocument()
  })

  it('loads file content from the specified Jean server', async () => {
    render(
      <FileContentModal
        filePath="/srv/project/sponsors.json"
        serverId="remote-one"
        onClose={vi.fn()}
      />
    )

    expect(await screen.findByText('remote contents')).toBeInTheDocument()
    expect(invokeForOptionalServer).toHaveBeenCalledWith(
      'remote-one',
      'read_file_content',
      { path: '/srv/project/sponsors.json' }
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Open in Editor' })
    )
    expect(invokeForOptionalServer).toHaveBeenCalledWith(
      'remote-one',
      'open_file_in_default_app',
      { path: '/srv/project/sponsors.json', editor: undefined }
    )
  })

  it('offers the external editor for a local file', async () => {
    render(
      <FileContentModal
        filePath="/project/README.txt"
        serverId={undefined}
        onClose={vi.fn()}
      />
    )

    expect(
      await screen.findByRole('button', { name: 'Open in Editor' })
    ).toBeInTheDocument()
  })

  it('zooms a file preview on double click and resets on the next one', async () => {
    render(
      <FileContentModal
        filePath="/tmp/shot.png"
        serverId={undefined}
        onClose={vi.fn()}
      />
    )

    const image = await screen.findByAltText('shot.png')
    fireEvent.load(image)
    const initial = image.parentElement?.style.transform
    await userEvent.dblClick(image)
    expect(image.parentElement?.style.transform).not.toBe(initial)
    await userEvent.dblClick(image)
    expect(image.parentElement?.style.transform).toBe(initial)
  })

  it('closes an image on the first Escape instead of a focused tooltip', async () => {
    const onClose = vi.fn()
    render(
      <FileContentModal
        filePath="/tmp/shot.png"
        serverId={undefined}
        onClose={onClose}
      />
    )

    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(dialog).toHaveFocus())
    await userEvent.keyboard('{Escape}')

    expect(onClose).toHaveBeenCalledTimes(1)
  })
})
