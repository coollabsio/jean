import type { ChatMessage, Session } from '@/types/chat'

/**
 * Put a session tail (the newest runs, from `get_session` with a `limit`) in
 * place of the cached copy of those runs. The tail starts with the prompt of
 * its first run; every cached message before that prompt is kept.
 *
 * Returns null when the cache does not hold that prompt: more runs started
 * since the cache than the tail holds, so the caller loads a longer tail.
 */
export function mergeSessionTail(
  cached: Session,
  tail: Session
): Session | null {
  const prompt = tail.messages[0]
  if (!prompt) return tail
  if (prompt.role !== 'user') return null
  const start = findPrompt(cached.messages, prompt)
  if (start < 0) return null

  // A plan in an older run can be approved after it was cached.
  const approved = new Set(tail.approved_plan_message_ids ?? [])
  const kept = cached.messages
    .slice(0, start)
    .map(message =>
      !message.plan_approved && approved.has(message.id)
        ? { ...message, plan_approved: true }
        : message
    )
  return {
    ...tail,
    messages: [...kept, ...tail.messages],
    loaded_run_start_index: cached.loaded_run_start_index,
  }
}

/** Index of the cached copy of `prompt`. An optimistic prompt (sent from
 *  this client, not yet reloaded) has a client id, so the newest cached
 *  prompt also matches by its text. */
function findPrompt(messages: ChatMessage[], prompt: ChatMessage): number {
  let newestPrompt = -1
  for (let i = messages.length - 1; i >= 0; i--) {
    const message = messages[i]
    if (message?.role !== 'user') continue
    if (message.id === prompt.id) return i
    if (newestPrompt < 0) newestPrompt = i
  }
  return newestPrompt >= 0 && messages[newestPrompt]?.content === prompt.content
    ? newestPrompt
    : -1
}
