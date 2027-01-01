import { useEffect, useMemo, useState, type ComponentProps } from 'react'
import { holdUnfinishedText } from '@/lib/streaming-paragraphs'
import { useChatStore } from '@/store/chat-store'
import { CompactStreamingTicker } from './CompactStreamingTicker'

/** Show unfinished text when no new text came for this time. */
export const STREAM_IDLE_RELEASE_MS = 1500

/**
 * Shows the streamed reply by finished paragraph, for every backend. The chat
 * store always has the full text.
 */
export function PacedStreamingTicker(
  props: ComponentProps<typeof CompactStreamingTicker>
) {
  const { contentBlocks, streamingContent, sessionId, toolCalls } = props
  // The reply is complete and only a Monitor keeps the run open.
  const isComplete = useChatStore(state => !!state.monitorWaits[sessionId])
  const last = contentBlocks.at(-1)
  const text = last ? (last.type === 'text' ? last.text : '') : streamingContent
  const [idleText, setIdleText] = useState<string | null>(null)

  useEffect(() => {
    if (!text) return
    const timer = setTimeout(() => setIdleText(text), STREAM_IDLE_RELEASE_MS)
    return () => clearTimeout(timer)
  }, [text])

  const shownText = isComplete ? text : idleText
  const released = useMemo(
    () => holdUnfinishedText(contentBlocks, streamingContent, shownText),
    [contentBlocks, streamingContent, shownText]
  )
  if (
    released.blocks.length === 0 &&
    toolCalls.length === 0 &&
    !released.streamingContent.trim()
  ) {
    return null
  }
  return (
    <CompactStreamingTicker
      {...props}
      contentBlocks={released.blocks}
      streamingContent={released.streamingContent}
    />
  )
}
