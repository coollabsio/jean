import { fireEvent, render, screen, waitFor, within } from '@/test/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { PreviewDialogHost } from '@/components/ui/preview-dialog-host'
import { usePreviewStore } from '@/store/preview-store'
import { formatImageNotePrompt } from '@/lib/image-note-prompt'
import { TextFileLightbox } from './TextFileLightbox'

const invokeForOptionalServer = vi.hoisted(() => vi.fn())

vi.mock('@/lib/transport', () => ({
  invokeForOptionalServer,
  convertServerFileSrc: (_: string | undefined, path: string) => path,
}))

describe('TextFileLightbox', () => {
  beforeEach(() => {
    usePreviewStore.setState({ preview: null, open: false })
    invokeForOptionalServer.mockReset()
    invokeForOptionalServer.mockResolvedValue({
      content: 'remote text',
      size: 11,
    })
  })

  it('reads a persisted attachment from its owning server', async () => {
    render(
      <>
        <TextFileLightbox
          path="/remote/app-data/pasted-texts/paste.txt"
          sessionId="s1"
          serverId="remote-1"
        />
        <PreviewDialogHost />
      </>
    )

    fireEvent.click(screen.getByRole('button', { name: /paste\.txt/i }))

    await waitFor(() => {
      expect(invokeForOptionalServer).toHaveBeenCalledWith(
        'remote-1',
        'read_pasted_text',
        { path: '/remote/app-data/pasted-texts/paste.txt' }
      )
    })
    expect(await screen.findByText('remote text')).toBeVisible()
  })

  it('shows a sent image note like the composer does', async () => {
    invokeForOptionalServer.mockResolvedValue({
      content: formatImageNotePrompt('/tmp/a.png', '18:24 · agent', 'cool'),
      size: 90,
    })
    render(<TextFileLightbox path="/tmp/image-note-1-ab.txt" sessionId="s1" />)

    expect(await screen.findByText('Image · 18:24 · agent')).toBeVisible()
    expect(screen.getByText('cool')).toBeVisible()
    expect(screen.queryByText(/image-note-1/)).not.toBeInTheDocument()
  })

  it('shows the text of a sent image note in the gallery', async () => {
    invokeForOptionalServer.mockResolvedValue({
      content: formatImageNotePrompt('/tmp/a.png', '18:24 · agent', 'cool'),
      size: 90,
    })
    render(
      <>
        <TextFileLightbox path="/tmp/image-note-1-ab.txt" sessionId="s1" />
        <PreviewDialogHost />
      </>
    )

    fireEvent.click(await screen.findByRole('button', { name: /cool/ }))
    expect(
      within(await screen.findByRole('dialog')).getByText('cool')
    ).toBeVisible()
  })

  it('stays open when the message that opened it remounts', async () => {
    const { rerender } = render(
      <>
        <TextFileLightbox key="row-a" sessionId="s1" path="/tmp/paste.txt" />
        <PreviewDialogHost />
      </>
    )

    fireEvent.click(screen.getByRole('button', { name: /paste\.txt/i }))
    expect(await screen.findByText('remote text')).toBeVisible()

    // New chat messages can change the row key, which remounts the trigger
    rerender(
      <>
        <TextFileLightbox key="row-b" sessionId="s1" path="/tmp/paste.txt" />
        <PreviewDialogHost />
      </>
    )

    expect(screen.getByRole('dialog')).toBeVisible()
    expect(screen.getByText('remote text')).toBeVisible()
  })
})
