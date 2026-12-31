import type { ChatMessage, ContentBlock, ToolCall } from '@/types/chat'
import { useChatStore } from '@/store/chat-store'
import { coalesceContentBlocks } from '@/components/chat/tool-call-utils'

type PendingStreamFlusher = (sessionId: string) => void

let pendingStreamFlusher: PendingStreamFlusher | null = null

/**
 * `useStreamingEvents` holds streamed text for about a frame before it goes to
 * the store. It registers here so a snapshot can merge with that text too.
 * Returns the cleanup.
 */
export function registerPendingStreamFlusher(
  flusher: PendingStreamFlusher
): () => void {
  pendingStreamFlusher = flusher
  return () => {
    if (pendingStreamFlusher === flusher) pendingStreamFlusher = null
  }
}

/** Commit the session's buffered text and thinking to the store now. */
export function flushPendingStream(sessionId: string): void {
  pendingStreamFlusher?.(sessionId)
}

/** The snapshot block already holds the live block (live can lag behind). */
function snapshotHas(snapshot: ContentBlock, live: ContentBlock): boolean {
  switch (live.type) {
    case 'text':
      return snapshot.type === 'text' && snapshot.text.includes(live.text)
    case 'thinking':
      return (
        snapshot.type === 'thinking' &&
        snapshot.thinking.includes(live.thinking)
      )
    case 'tool_use':
      return (
        snapshot.type === 'tool_use' &&
        snapshot.tool_call_id === live.tool_call_id
      )
    case 'user_input':
      return snapshot.type === 'user_input' && snapshot.text === live.text
  }
}

/** The live block is a longer copy of the snapshot block. */
function liveExtends(snapshot: ContentBlock, live: ContentBlock): boolean {
  if (snapshot.type === 'text' && live.type === 'text') {
    return live.text.startsWith(snapshot.text)
  }
  if (snapshot.type === 'thinking' && live.type === 'thinking') {
    return live.thinking.startsWith(snapshot.thinking)
  }
  return false
}

function mergeSnapshotBlocks(
  snapshot: ContentBlock[],
  liveWithSteers: ContentBlock[]
): ContentBlock[] {
  // Steered prompts can sit at a different place live than in the snapshot
  // (an older snapshot from the query cache, or a steer the run log records
  // later). Compare both sides without steers so the order difference does
  // not break the merge. The snapshot keeps its steers. A live steer the
  // snapshot does not have stays in place among the new live blocks, so the
  // tools that ran after it still show after it.
  const snapshotSteers = snapshot.flatMap(block =>
    block.type === 'user_input' ? [block.text] : []
  )
  const live = liveWithSteers.filter(block => {
    if (block.type !== 'user_input') return true
    const index = snapshotSteers.indexOf(block.text)
    if (index < 0) return true
    snapshotSteers.splice(index, 1)
    return false
  })
  const snapshotCore = snapshot.filter(block => block.type !== 'user_input')

  // The snapshot is the complete record up to its end. Match the live blocks
  // to it in order and drop each one it has. Live can start in the middle of
  // the turn (late connect) or miss blocks (events lost while the phone
  // slept), so a match can skip snapshot blocks. Only the live blocks after
  // the last match are new: an unmatched block before it is one the snapshot
  // does not keep (Codex reasoning deltas). A live-only steer before the last
  // match goes right after the snapshot blocks.
  const merged = [...snapshot]
  const last = snapshotCore.at(-1)
  let cursor = 0
  let newStart = 0
  live.forEach((block, index) => {
    if (block.type === 'user_input') return
    let match = cursor
    while (
      match < snapshotCore.length &&
      !snapshotHas(snapshotCore[match] as ContentBlock, block)
    ) {
      match++
    }
    if (match < snapshotCore.length) {
      cursor = match + 1
      newStart = index + 1
    } else if (
      // Live streamed past the end of the last snapshot block.
      cursor === snapshotCore.length - 1 &&
      last &&
      liveExtends(last, block)
    ) {
      merged[merged.lastIndexOf(last)] = block
      cursor = snapshotCore.length
      newStart = index + 1
    }
  })
  const earlySteers = live
    .slice(0, newStart)
    .filter(block => block.type === 'user_input')

  return coalesceContentBlocks([
    ...merged,
    ...earlySteers,
    ...live.slice(newStart),
  ])
}

function mergeSnapshotToolCalls(
  snapshot: ToolCall[],
  live: ToolCall[]
): ToolCall[] {
  const liveById = new Map(live.map(tool => [tool.id, tool]))
  const merged = snapshot.map(tool => {
    const liveTool = liveById.get(tool.id)
    if (!liveTool) return tool
    liveById.delete(tool.id)
    return {
      ...tool,
      ...liveTool,
      input: liveTool.input ?? tool.input,
      output: liveTool.output ?? tool.output,
      events: liveTool.events ?? tool.events,
      sub_tool_count: tool.sub_tool_count ?? liveTool.sub_tool_count,
    }
  })

  return [...merged, ...live.filter(tool => liveById.has(tool.id))]
}

/**
 * Rebuild `streamingContentBlocks` for a running assistant snapshot so the
 * reopened view matches what live streaming would produce.
 *
 * Backend `parse_run_to_message` emits one `ContentBlock::Text` per Claude CLI
 * stream-json delta. Live streaming merges those via `addTextBlock`, but a
 * snapshot loaded from disk or delivered to a web-access client arrives with
 * the deltas still split. Route them through the same invariant here.
 *
 * Safe to call from any session-open path — reloads, web access click-to-open,
 * sidebar navigation. Snapshot state is merged ahead of live events that may
 * have arrived while the reload bootstrap was still fetching session data.
 */
export function hydrateRunningSnapshot(
  sessionId: string,
  lastMsg: ChatMessage,
  options: { allowWhileSending?: boolean; dedupeReplayedOutput?: boolean } = {}
): void {
  // Text still in the buffer would land after the snapshot, which can already
  // hold it, and show twice.
  flushPendingStream(sessionId)
  const store = useChatStore.getState()
  // Live streaming never adds empty text/thinking blocks. Drop them here so
  // the snapshot and live blocks line up and merge without duplicates.
  const normalized = coalesceContentBlocks(
    (lastMsg.content_blocks ?? []).filter(
      block =>
        !(block.type === 'thinking' && !block.thinking) &&
        !(block.type === 'text' && !block.text)
    )
  )
  if (options.dedupeReplayedOutput) {
    store.setStreamingReplayContentBlocks(sessionId, normalized)
  }
  // Defense in depth: never hydrate while this client is mid-send unless the
  // bootstrap path explicitly opts in.
  // Note: streamingContents is NOT checked here because App.tsx auto-resume
  // intentionally seeds it before calling hydrate.
  if (!options.allowWhileSending && store.sendingSessionIds[sessionId]) return

  useChatStore.setState(state => {
    // Live tool calls that are missing from the running snapshot and already
    // answered belong to an earlier paused turn (question/plan kept by
    // pauseSession). Drop them so they do not resurface in this turn (#779).
    const snapshotToolIds = new Set((lastMsg.tool_calls ?? []).map(t => t.id))
    const answered = state.answeredQuestions[sessionId]
    const isStale = (toolId: string) =>
      !snapshotToolIds.has(toolId) && (answered?.has(toolId) ?? false)
    const liveToolCalls = (state.activeToolCalls[sessionId] ?? []).filter(
      tool => !isStale(tool.id)
    )
    const liveBlocks = (state.streamingContentBlocks[sessionId] ?? []).filter(
      block => block.type !== 'tool_use' || !isStale(block.tool_call_id)
    )

    return {
      streamingContentBlocks: {
        ...state.streamingContentBlocks,
        [sessionId]: mergeSnapshotBlocks(normalized, liveBlocks),
      },
      activeToolCalls: {
        ...state.activeToolCalls,
        [sessionId]: mergeSnapshotToolCalls(
          lastMsg.tool_calls ?? [],
          liveToolCalls
        ),
      },
    }
  })
}
