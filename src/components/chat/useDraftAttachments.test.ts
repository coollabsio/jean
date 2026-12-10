import { describe, expect, it } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { parseServerResourceKey } from '@/lib/server-resource'
import { useChatStore } from '@/store/chat-store'
import { useDraftAttachments } from './useDraftAttachments'

const image = { id: 'i1', path: '/tmp/a.png', filename: 'a.png' }

describe('useDraftAttachments', () => {
  it('keys local drafts by a raw id and remote drafts by server', () => {
    const { result, rerender } = renderHook(
      ({ serverId }) => useDraftAttachments(serverId),
      { initialProps: { serverId: 'local' } }
    )
    expect(parseServerResourceKey(result.current.key)).toBeNull()

    rerender({ serverId: 'hetzner' })
    expect(parseServerResourceKey(result.current.key)?.serverId).toBe(
      'hetzner'
    )
  })

  it('drops the attachments when the server changes or the draft closes', () => {
    const { result, rerender, unmount } = renderHook(
      ({ serverId }) => useDraftAttachments(serverId),
      { initialProps: { serverId: 'local' } }
    )
    const localKey = result.current.key
    act(() => useChatStore.getState().addPendingImage(localKey, image))
    expect(result.current.images).toEqual([image])

    // Files saved on one server cannot be read on another.
    rerender({ serverId: 'hetzner' })
    expect(useChatStore.getState().pendingImages[localKey] ?? []).toEqual([])
    expect(result.current.images).toEqual([])

    const remoteKey = result.current.key
    act(() => useChatStore.getState().addPendingImage(remoteKey, image))
    unmount()
    expect(useChatStore.getState().pendingImages[remoteKey] ?? []).toEqual([])
  })
})
