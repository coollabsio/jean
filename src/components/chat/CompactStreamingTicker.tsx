import { memo, useMemo, useState } from 'react'
import { Activity, Brain, ChevronRight } from '@/components/icons/reicon'
import { Markdown } from '@/components/ui/markdown'
import { WorkingWaveform } from '@/components/ui/status-indicator'
import type { ContentBlock, ToolCall } from '@/types/chat'
import { isAskUserQuestion, isPlanToolCall } from '@/types/chat'
import { useChatStore } from '@/store/chat-store'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  TOOL_CALL_ROW_CLASS,
  TOOL_CALL_DETAIL_PILL_CLASS,
  TOOL_CALL_LABEL_CLASS,
  summarizeToolCall,
} from './ToolCallInline'
import { MessageThreadContextMenu } from './message-thread-context-menu'
import { StreamingMessage } from './StreamingMessage'
import { SteeredPromptGroup } from './SteeredPromptGroup'
import { RECAP_HEADING_RE } from './recap-utils'
import { parseServerResourceKey } from '@/lib/server-resource'
import {
  coalesceContentBlocks,
  countToolCalls,
  isDuplicatePlanTextBlock,
  resolvePlanContent,
  restoreOmittedStreamingPrefix,
} from './tool-call-utils'
import type { ComponentProps } from 'react'

type StreamingMessageProps = ComponentProps<typeof StreamingMessage>
type CompactStreamingTickerProps = StreamingMessageProps & {
  showLoadingIndicator?: boolean
}

/**
 * Pulls a one-line label/detail out of the latest content block or tool call
 * for the compact streaming ticker.
 */
function summarizeLatest(
  contentBlocks: ContentBlock[],
  toolCalls: ToolCall[],
  streamingContent: string
): { label: string; detail?: string } {
  // Prefer the most recent content block (preserves order of text + tools).
  const normalizedBlocks = coalesceContentBlocks(contentBlocks)
  const toolCallById = new Map(toolCalls.map(t => [t.id, t]))
  for (let i = normalizedBlocks.length - 1; i >= 0; i--) {
    const block = normalizedBlocks[i]
    if (!block) continue
    if (block.type === 'tool_use') {
      const tc = toolCallById.get(block.tool_call_id)
      if (tc) return summarizeToolCall(tc)
      continue
    }
    if (block.type === 'thinking') {
      return { label: 'Thinking…' }
    }
    if (block.type === 'text' && block.text.trim()) {
      return { label: truncate(block.text.trim(), 120) }
    }
  }

  // No blocks yet — fall back to last tool call or raw streaming text.
  const lastTool = toolCalls[toolCalls.length - 1]
  if (lastTool) return summarizeToolCall(lastTool)
  if (streamingContent.trim()) {
    return { label: truncate(streamingContent.trim(), 120) }
  }
  return { label: 'Working…' }
}

/**
 * Splits off the prose after the last activity: the reply. Null when the
 * newest content is a tool call or thinking.
 */
function splitTrailingReply(
  contentBlocks: ContentBlock[]
): { activity: ContentBlock[]; reply: string } | null {
  const blocks = coalesceContentBlocks(contentBlocks)
  const last = blocks.at(-1)
  if (last?.type !== 'text' || !last.text.trim()) return null
  return { activity: blocks.slice(0, -1), reply: last.text }
}

function truncate(text: string, max: number): string {
  const oneLine = text.replace(/\s+/g, ' ').trim()
  return oneLine.length > max ? `${oneLine.slice(0, max - 1)}…` : oneLine
}

function isPlanToolBlock(block: ContentBlock, toolCalls: ToolCall[]): boolean {
  if (block.type !== 'tool_use') return false
  const tool = toolCalls.find(t => t.id === block.tool_call_id)
  return tool ? isPlanToolCall(tool) : false
}

function filterPlanToolBlocks(
  contentBlocks: ContentBlock[],
  toolCalls: ToolCall[]
): ContentBlock[] {
  return contentBlocks.filter(block => isPlanToolBlock(block, toolCalls))
}

function filterActivityBlocks(
  contentBlocks: ContentBlock[],
  toolCalls: ToolCall[],
  planContent: string | null
): ContentBlock[] {
  return contentBlocks.filter(block => {
    if (isPlanToolBlock(block, toolCalls)) return false
    // Steered user prompts render separately above the ticker
    if (block.type === 'user_input') return false
    if (
      block.type === 'text' &&
      planContent &&
      isDuplicatePlanTextBlock(block.text, planContent)
    ) {
      return false
    }
    return true
  })
}

type CompactStreamSegment =
  | { type: 'activity'; blocks: ContentBlock[]; toolCalls: ToolCall[] }
  | { type: 'steered'; texts: string[] }

/** Stable key for a stream segment that stays fixed as segment content grows. */
function compactStreamSegmentKey(segment: CompactStreamSegment): string {
  if (segment.type === 'steered') {
    // First steered text is fixed once the segment is created; later texts append.
    return `steered:${segment.texts[0] ?? ''}`
  }
  const toolId = segment.toolCalls[0]?.id
  if (toolId) return `activity:tool:${toolId}`
  const first = segment.blocks[0]
  if (first) {
    if (first.type === 'tool_use')
      return `activity:tooluse:${first.tool_call_id}`
    if (first.type === 'text') return `activity:text:${first.text.slice(0, 64)}`
    if (first.type === 'thinking')
      return `activity:thinking:${first.thinking.slice(0, 64)}`
    if (first.type === 'user_input')
      return `activity:user:${first.text.slice(0, 64)}`
  }
  // Empty working-section placeholder after a steered batch
  return 'activity:working'
}

function splitAtSteeredInputs(
  contentBlocks: ContentBlock[],
  toolCalls: ToolCall[],
  appendWorkingSection: boolean
): CompactStreamSegment[] {
  const segments: CompactStreamSegment[] = []
  let activityBlocks: ContentBlock[] = []

  const flushActivity = () => {
    if (activityBlocks.length === 0) return
    const toolIds = new Set(
      activityBlocks.flatMap(block =>
        block.type === 'tool_use' ? [block.tool_call_id] : []
      )
    )
    segments.push({
      type: 'activity',
      blocks: activityBlocks,
      toolCalls: toolCalls.filter(tool => toolIds.has(tool.id)),
    })
    activityBlocks = []
  }

  for (const block of contentBlocks) {
    if (block.type !== 'user_input') {
      activityBlocks.push(block)
      continue
    }

    flushActivity()
    if (!block.text.trim()) continue

    const last = segments[segments.length - 1]
    if (last?.type === 'steered') {
      last.texts.push(block.text)
    } else {
      segments.push({ type: 'steered', texts: [block.text] })
    }
  }

  flushActivity()
  if (appendWorkingSection && segments.at(-1)?.type === 'steered') {
    segments.push({ type: 'activity', blocks: [], toolCalls: [] })
  }

  return segments
}

function hasVisibleActivity(
  contentBlocks: ContentBlock[],
  toolCalls: ToolCall[],
  streamingContent: string
): boolean {
  return (
    contentBlocks.some(block => {
      if (block.type === 'text') return block.text.trim().length > 0
      if (block.type === 'thinking') return block.thinking.trim().length > 0
      return true
    }) ||
    toolCalls.length > 0 ||
    streamingContent.trim().length > 0
  )
}

/**
 * Compact replacement for {@link StreamingMessage} when the
 * `compact_chat_view_enabled` preference is on.
 *
 * Renders a single ticker line showing the latest content block or tool call,
 * with a click-to-expand affordance that swaps in the full
 * {@link StreamingMessage} so the user can watch the in-flight response in real
 * time. When the response includes a plan, keeps non-plan activity compact and
 * renders the plan separately so plan-mode tool batches do not expand into
 * multiple visible tool groups while streaming.
 */
export const CompactStreamingTicker = memo(function CompactStreamingTicker(
  props: CompactStreamingTickerProps
) {
  const {
    contentBlocks,
    toolCalls,
    streamingContent,
    worktreePath,
    sessionId,
    showLoadingIndicator = true,
  } = props
  const serverId = parseServerResourceKey(sessionId)?.serverId
  const [isOpen, setIsOpen] = useState(false)
  // The reply is complete and only a Monitor keeps the run open.
  const isWaitingForMonitor = useChatStore(
    state => !!state.monitorWaits[sessionId]
  )

  // Keyed on toolCalls only so these keep a stable identity across
  // streaming-content flushes (they feed memoized children/memos below).
  const { activityToolCalls, planToolCalls } = useMemo(
    () => ({
      activityToolCalls: toolCalls.filter(tc => !isPlanToolCall(tc)),
      planToolCalls: toolCalls.filter(isPlanToolCall),
    }),
    [toolCalls]
  )

  const {
    activityBlocks,
    planBlocks,
    planStreamingContent,
    steeredTexts,
    orderedActivityBlocks,
  } = useMemo(() => {
    const plan = resolvePlanContent({
      toolCalls,
      messageContent: streamingContent,
      contentBlocks,
    }).content
    const ordered = contentBlocks.filter(block => {
      if (isPlanToolBlock(block, toolCalls)) return false
      if (
        block.type === 'text' &&
        plan &&
        isDuplicatePlanTextBlock(block.text, plan)
      ) {
        return false
      }
      return true
    })
    return {
      activityBlocks: filterActivityBlocks(ordered, toolCalls, plan),
      planBlocks: filterPlanToolBlocks(contentBlocks, toolCalls),
      planStreamingContent: plan ?? '',
      orderedActivityBlocks: ordered,
      // User prompts injected mid-turn (Codex turn/steer) — surfaced as
      // separate visible bubbles instead of buried in the collapsed ticker.
      steeredTexts: contentBlocks.flatMap(block =>
        block.type === 'user_input' && block.text.trim() ? [block.text] : []
      ),
    }
  }, [contentBlocks, toolCalls, streamingContent])

  const hasActivity = hasVisibleActivity(
    activityBlocks,
    activityToolCalls,
    planToolCalls.length > 0 ? '' : streamingContent
  )
  const hasPlan = planToolCalls.length > 0

  const steeredSegments = useMemo(
    () =>
      splitAtSteeredInputs(orderedActivityBlocks, activityToolCalls, !hasPlan),
    [orderedActivityBlocks, activityToolCalls, hasPlan]
  )

  const {
    questionToolCalls,
    questionBlocks,
    remainingBlocks,
    remainingToolCalls,
  } = useMemo(() => {
    const questions = toolCalls.filter(isAskUserQuestion)
    if (questions.length === 0) {
      return {
        questionToolCalls: questions,
        questionBlocks: [] as ContentBlock[],
        remainingBlocks: contentBlocks,
        remainingToolCalls: toolCalls,
      }
    }
    const questionIds = new Set(questions.map(tool => tool.id))
    return {
      questionToolCalls: questions,
      questionBlocks: contentBlocks.filter(
        block =>
          block.type === 'tool_use' && questionIds.has(block.tool_call_id)
      ),
      remainingBlocks: contentBlocks.filter(
        block =>
          block.type !== 'tool_use' || !questionIds.has(block.tool_call_id)
      ),
      remainingToolCalls: toolCalls.filter(tool => !questionIds.has(tool.id)),
    }
  }, [contentBlocks, toolCalls])

  if (questionToolCalls.length > 0) {
    const hasOtherActivity = hasVisibleActivity(
      remainingBlocks,
      remainingToolCalls,
      streamingContent
    )

    return (
      <div className="space-y-3">
        {hasOtherActivity && (
          <CompactStreamingTicker
            {...props}
            contentBlocks={remainingBlocks}
            toolCalls={remainingToolCalls}
          />
        )}
        <StreamingMessage
          {...props}
          contentBlocks={questionBlocks}
          toolCalls={questionToolCalls}
          streamingContent=""
        />
      </div>
    )
  }

  if (steeredTexts.length > 0) {
    let lastActivityIndex = -1
    let lastSteeredIndex = -1
    steeredSegments.forEach((segment, index) => {
      if (segment.type === 'activity') lastActivityIndex = index
      else lastSteeredIndex = index
    })
    return (
      <div className="space-y-3">
        {(() => {
          const seenKeys = new Map<string, number>()
          return steeredSegments.map((segment, index) => {
            const baseKey = compactStreamSegmentKey(segment)
            const n = seenKeys.get(baseKey) ?? 0
            seenKeys.set(baseKey, n + 1)
            const key = n === 0 ? baseKey : `${baseKey}#${n}`

            return segment.type === 'steered' ? (
              <SteeredPromptGroup
                key={key}
                texts={segment.texts}
                sessionId={sessionId}
                settings={props.turnPrompt}
                worktreePath={worktreePath}
                serverId={serverId}
              />
            ) : (
              <CompactStreamingTicker
                key={key}
                {...props}
                contentBlocks={segment.blocks}
                toolCalls={segment.toolCalls}
                showLoadingIndicator={
                  showLoadingIndicator &&
                  index === lastActivityIndex &&
                  index > lastSteeredIndex
                }
                streamingContent=""
              />
            )
          })
        })()}
        {hasPlan && (
          <StreamingMessage
            {...props}
            contentBlocks={planBlocks}
            toolCalls={planToolCalls}
            streamingContent={planStreamingContent}
          />
        )}
      </div>
    )
  }

  if (hasPlan && !hasActivity) {
    return (
      <div className="space-y-3">
        <SteeredPromptGroup
          texts={steeredTexts}
          sessionId={sessionId}
          settings={props.turnPrompt}
          worktreePath={worktreePath}
          serverId={serverId}
        />
        <StreamingMessage
          {...props}
          contentBlocks={planBlocks}
          toolCalls={planToolCalls}
          streamingContent={planStreamingContent}
        />
      </div>
    )
  }

  // Only the newest segment holds the reply; earlier ones stay compact.
  const completed =
    isWaitingForMonitor && showLoadingIndicator && !hasPlan
      ? splitTrailingReply(
          restoreOmittedStreamingPrefix(streamingContent, activityBlocks)
        )
      : null
  const rowBlocks = completed?.activity ?? activityBlocks
  const rowContent = hasPlan || completed ? '' : streamingContent
  const showRow =
    !completed || hasVisibleActivity(rowBlocks, activityToolCalls, '')

  const { label, detail } = summarizeLatest(
    rowBlocks,
    activityToolCalls,
    rowContent
  )
  const stepCount = countToolCalls(activityToolCalls)

  return (
    <div className="space-y-3">
      <SteeredPromptGroup
        texts={steeredTexts}
        sessionId={sessionId}
        settings={props.turnPrompt}
        worktreePath={worktreePath}
        serverId={serverId}
      />
      {showRow && (
        <Collapsible open={isOpen} onOpenChange={setIsOpen} className="min-w-0">
          <div className="min-w-0">
            <CollapsibleTrigger className={TOOL_CALL_ROW_CLASS}>
              {label === 'Thinking…' ? (
                <Brain className="h-3.5 w-3.5 shrink-0 opacity-70" />
              ) : (
                <Activity className="h-3.5 w-3.5 shrink-0 opacity-70" />
              )}
              <span className={TOOL_CALL_LABEL_CLASS} title={label}>
                {label}
              </span>
              {detail && (
                <code className={TOOL_CALL_DETAIL_PILL_CLASS}>{detail}</code>
              )}
              <span className="ml-auto flex items-center gap-2 shrink-0">
                {stepCount > 0 && (
                  <span className="text-muted-foreground/70 tabular-nums">
                    {stepCount} step{stepCount === 1 ? '' : 's'}
                  </span>
                )}
                {showLoadingIndicator && <WorkingWaveform label="Working" />}
                <ChevronRight
                  className={
                    'h-3.5 w-3.5 transition-transform duration-200' +
                    (isOpen ? ' rotate-90' : '')
                  }
                />
              </span>
            </CollapsibleTrigger>
            <CollapsibleContent>
              <div className="p-3">
                <StreamingMessage
                  {...props}
                  contentBlocks={rowBlocks}
                  toolCalls={activityToolCalls}
                  streamingContent={rowContent}
                />
              </div>
            </CollapsibleContent>
          </div>
        </Collapsible>
      )}
      {completed && (
        <MessageThreadContextMenu
          messageText={completed.reply}
          copyMessageLabel="Copy response"
        >
          <div>
            <Markdown
              recapBody={RECAP_HEADING_RE.test(completed.reply)}
              sessionId={sessionId}
            >
              {completed.reply.replace(RECAP_HEADING_RE, '').trim()}
            </Markdown>
          </div>
        </MessageThreadContextMenu>
      )}
      {hasPlan && (
        <StreamingMessage
          {...props}
          contentBlocks={planBlocks}
          toolCalls={planToolCalls}
          streamingContent={planStreamingContent}
        />
      )}
    </div>
  )
})
