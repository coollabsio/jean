import { memo, useState, useCallback } from 'react'
import { ChevronRight } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import { ToolOutputText } from './ToolOutputText'
import type { ToolCall, Question, QuestionAnswer } from '@/types/chat'
import {
  getAskUserQuestions,
  hasQuestionAnswerOutput,
  isAskUserQuestion,
  normalizeCodexQuestions,
  normalizeQuestionMultipleField,
  isPlanToolCall,
} from '@/types/chat'
import { AskUserQuestion } from './AskUserQuestion'
import { isToolCallError } from './ToolCallInline'

/** Placeholder outputs that add no value next to already-rendered tool details. */
function isPlaceholderToolOutput(output: string): boolean {
  const trimmed = output.trim().toLowerCase()
  return (
    trimmed === '' ||
    trimmed === 'completed' ||
    trimmed === 'ok' ||
    trimmed === 'success' ||
    trimmed === 'context compacted'
  )
}

/**
 * Merge multiple AskUserQuestion tool calls into a single question set.
 * Claude sometimes emits multiple AskUserQuestion calls during streaming.
 * We deduplicate by question header, preferring the first occurrence.
 */
function mergeAskUserQuestions(tools: ToolCall[]): Question[] {
  const seenHeaders = new Set<string>()
  const merged: Question[] = []

  for (const tool of tools) {
    const questions = getAskUserQuestions(tool.input) ?? []
    const normalizedQuestions =
      tool.name === 'request_user_input'
        ? normalizeCodexQuestions(questions)
        : normalizeQuestionMultipleField(
            questions as (Question & { multiple?: boolean })[]
          )
    for (const q of normalizedQuestions) {
      // Use header if present, otherwise use question text as fallback key
      const key = q.header ?? q.question
      if (!seenHeaders.has(key)) {
        seenHeaders.add(key)
        // Normalize OpenCode's "multiple" field to "multiSelect"
        const normalized: Question = {
          ...q,
          multiSelect:
            q.multiSelect ??
            (q as unknown as Record<string, unknown>).multiple === true,
        }
        merged.push(normalized)
      }
    }
  }
  return merged
}

interface ToolCallsDisplayProps {
  toolCalls: ToolCall[]
  sessionId: string
  defaultExpanded?: boolean
  isStreaming?: boolean
  /** True if a user message follows this assistant message (means questions were answered) */
  hasFollowUpMessage?: boolean
  onQuestionAnswer?: (
    toolCallId: string,
    answers: QuestionAnswer[],
    questions: Question[]
  ) => void
  /** Callback when user skips a question */
  onQuestionSkip?: (toolCallId: string) => void
  /** Check if a question has been answered (passed from parent to ensure reactivity) */
  isQuestionAnswered: (sessionId: string, toolCallId: string) => boolean
  /** Get submitted answers for a question (passed from parent to ensure reactivity) */
  getSubmittedAnswers: (
    sessionId: string,
    toolCallId: string
  ) => QuestionAnswer[] | undefined
  /** Check if questions are being skipped for this session */
  areQuestionsSkipped?: (sessionId: string) => boolean
}

/**
 * Display for tool calls - shows Edit tools prominently, collapses others
 * Note: plan approval tools are handled by ExitPlanModeButton component (rendered after content)
 * Memoized to prevent re-renders when parent state changes
 */
export const ToolCallsDisplay = memo(function ToolCallsDisplay({
  toolCalls,
  sessionId,
  defaultExpanded,
  isStreaming = false,
  hasFollowUpMessage = false,
  onQuestionAnswer,
  isQuestionAnswered,
  getSubmittedAnswers,
  onQuestionSkip,
  areQuestionsSkipped,
}: ToolCallsDisplayProps) {
  const [expanded, setExpanded] = useState(defaultExpanded ?? false)

  // Memoized toggle handler
  const handleToggle = useCallback(() => {
    setExpanded(prev => !prev)
  }, [])

  // Separate special tools from regular tools
  // Note: plan approval tools are handled separately outside this component (after content)
  const questionTools = toolCalls.filter(isAskUserQuestion)
  const otherTools = toolCalls.filter(
    t => !isAskUserQuestion(t) && !isPlanToolCall(t)
  )

  // Merge multiple AskUserQuestion calls into one (Claude sometimes emits duplicates)
  const mergedQuestions =
    questionTools.length > 0 ? mergeAskUserQuestions(questionTools) : null
  // Use first tool's id for the merged questions (for answer tracking)
  const mergedToolId = questionTools[0]?.id

  if (toolCalls.length === 0) return null

  return (
    <div className="mb-2 space-y-1">
      {/* Tool calls (collapsible) - Edit tools are shown separately at the bottom */}
      {otherTools.length > 0 && (
        <>
          <button
            type="button"
            onClick={handleToggle}
            aria-expanded={expanded}
            className="flex items-center gap-1 text-xs text-muted-foreground/70 hover:text-muted-foreground"
          >
            <ChevronRight
              aria-hidden="true"
              className={cn(
                'h-3.5 w-3.5 shrink-0 transition-transform duration-200',
                expanded && 'rotate-90'
              )}
            />
            {otherTools.length} tool
            {otherTools.length === 1 ? '' : 's'} used
          </button>
          {expanded && (
            <div className="ml-4 mt-1 max-w-xl space-y-1 text-xs text-muted-foreground">
              {otherTools.map(tool => (
                <div key={tool.id}>
                  <span className="font-medium">{tool.name}</span>
                  {isToolCallError(tool) && (
                    <span className="ml-1.5 text-destructive/80">failed</span>
                  )}
                  {tool.input != null && (
                    <div className="overflow-x-auto">
                      <pre className="mt-0.5 max-w-full text-[length:calc(var(--chat-font-size)*0.625)] leading-tight whitespace-pre-wrap break-words">
                        {typeof tool.input === 'string'
                          ? tool.input
                          : JSON.stringify(tool.input, null, 2)}
                      </pre>
                    </div>
                  )}
                  {/* Show tool stdout/result (bash and others) — was missing before #572 */}
                  {/* Read contents are dropped live; keep history consistent */}
                  {typeof tool.output === 'string' &&
                    tool.name !== 'Read' &&
                    !isPlaceholderToolOutput(tool.output) && (
                      <div className="mt-1 overflow-x-auto">
                        <div className="text-[length:calc(var(--chat-font-size)*0.625)] text-muted-foreground mb-0.5">
                          Output:
                        </div>
                        <ToolOutputText
                          toolCall={tool}
                          output={tool.output}
                          className="max-h-40 max-w-full overflow-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-1.5 text-[length:calc(var(--chat-font-size)*0.625)] font-mono leading-tight text-foreground/80"
                        />
                      </div>
                    )}
                </div>
              ))}
            </div>
          )}
        </>
      )}

      {/* AskUserQuestion tools - merged into one, only render when not streaming */}
      {!isStreaming && mergedQuestions && mergedToolId && (
        <AskUserQuestion
          key={mergedToolId}
          toolCallId={mergedToolId}
          questions={mergedQuestions}
          hasFollowUpMessage={
            hasFollowUpMessage ||
            questionTools.some(t => hasQuestionAnswerOutput(t.output))
          }
          isSkipped={areQuestionsSkipped?.(sessionId) ?? false}
          onSubmit={(toolCallId, answers) =>
            onQuestionAnswer?.(toolCallId, answers, mergedQuestions)
          }
          onSkip={onQuestionSkip}
          readOnly={
            hasFollowUpMessage ||
            isQuestionAnswered(sessionId, mergedToolId) ||
            areQuestionsSkipped?.(sessionId) ||
            questionTools.some(t => hasQuestionAnswerOutput(t.output))
          }
          submittedAnswers={
            hasFollowUpMessage ||
            isQuestionAnswered(sessionId, mergedToolId) ||
            areQuestionsSkipped?.(sessionId) ||
            questionTools.some(t => hasQuestionAnswerOutput(t.output))
              ? getSubmittedAnswers(sessionId, mergedToolId)
              : undefined
          }
          toolOutput={questionTools.find(t => t.id === mergedToolId)?.output}
        />
      )}
    </div>
  )
})
