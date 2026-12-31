import { memo } from 'react'
import { useChatStore } from '@/store/chat-store'
import { useElapsedTime } from './hooks/useElapsedTime'

interface StreamingStatusBarProps {
  sessionId: string
  isSending: boolean
  sendStartedAt: number | null
  completedDurationMs?: number | null
}

/**
 * Inline streaming timer shown after the last response message, with the
 * Monitor that keeps the run open after the reply is complete.
 * Returns null when not visible.
 */
export const StreamingStatusBar = memo(function StreamingStatusBar({
  sessionId,
  isSending,
  sendStartedAt,
}: StreamingStatusBarProps) {
  const elapsed = useElapsedTime(isSending ? sendStartedAt : null)

  const monitorWait = useChatStore(state => state.monitorWaits[sessionId])

  if (!isSending) return null

  return (
    <div className="mt-1 flex min-h-4 items-center gap-2 text-xs text-muted-foreground tabular-nums font-mono select-none">
      <span className="leading-none">{elapsed ?? '0s'}</span>
      {monitorWait && (
        <span className="min-w-0 truncate font-sans" title={monitorWait}>
          Reply complete. Waiting for monitor: {monitorWait}
        </span>
      )}
    </div>
  )
})
