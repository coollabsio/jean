import type { ChatMessage } from '@/types/chat'

/**
 * Format milliseconds as seconds when under a minute, mm:ss under an hour,
 * otherwise h:mm:ss.
 * Examples: "0s", "23s", "02:25", "1:10:25"
 */
export function formatDuration(ms: number): string {
  const totalSeconds = Math.floor(ms / 1000)
  const hours = Math.floor(totalSeconds / 3600)
  const minutes = Math.floor(totalSeconds / 60) % 60
  const seconds = totalSeconds % 60
  const pad = (n: number) => String(n).padStart(2, '0')

  if (hours > 0) return `${hours}:${pad(minutes)}:${pad(seconds)}`
  if (minutes === 0) return `${seconds}s`

  return `${pad(minutes)}:${pad(seconds)}`
}

/**
 * Returns the assistant runtime to display for a message.
 *
 * Prefer the in-memory completed duration for the just-finished final assistant
 * response. After reload, fall back to the persisted user→assistant timestamp
 * delta (a user message directly followed by an assistant message is one run).
 */
export function getAssistantDurationMs(
  messages: ChatMessage[],
  index: number,
  completedDurationMs?: number | null
): number | null {
  const message = messages[index]
  if (message?.role !== 'assistant') return null

  if (index === messages.length - 1 && completedDurationMs != null) {
    return completedDurationMs
  }

  if (index <= 0) return null

  const prevMessage = messages[index - 1]
  if (prevMessage?.role !== 'user') return null

  const deltaSecs = message.timestamp - prevMessage.timestamp
  if (deltaSecs <= 0) return null

  return deltaSecs * 1000
}

/**
 * Format a chat-message timestamp as a local hour:minute string.
 *
 * Message timestamps are Unix seconds (`now()` uses `as_secs()`), same as
 * other callers that pass `timestamp * 1000` into `Date`.
 */
export function formatLocalTime(unixSeconds: number): string {
  return new Date(unixSeconds * 1000).toLocaleTimeString([], {
    hour: '2-digit',
    minute: '2-digit',
  })
}
