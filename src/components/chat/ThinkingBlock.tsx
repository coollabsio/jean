import { memo, useState } from 'react'
import { Brain, ChevronRight } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Markdown } from '@/components/ui/markdown'
import type { ThinkingLevel } from '@/types/chat'
import { TOOL_CALL_ROW_CLASS } from './ToolCallInline'

interface ThinkingBlockProps {
  /** The thinking content to display */
  thinking: string
  /** Whether this is during streaming (affects animation) */
  isStreaming?: boolean
  /** The current thinking level (ultrathink doesn't animate) */
  thinkingLevel?: ThinkingLevel
}

/**
 * Collapsible thinking block that shows Claude's extended thinking.
 * Same row style as the tool call rows (TaskCallInline, StackedGroup).
 * Memoized to prevent re-renders when parent state changes
 */
export const ThinkingBlock = memo(function ThinkingBlock({
  thinking,
  isStreaming = false,
}: ThinkingBlockProps) {
  const [isOpen, setIsOpen] = useState(false)

  return (
    <Collapsible open={isOpen} onOpenChange={setIsOpen} className="min-w-0">
      <CollapsibleTrigger className={TOOL_CALL_ROW_CLASS}>
        <Brain className="h-3.5 w-3.5 shrink-0" />
        <span className="font-medium shrink-0 whitespace-nowrap">Thinking</span>
        <ChevronRight
          className={cn(
            'ml-auto h-3.5 w-3.5 shrink-0 transition-transform duration-200',
            isOpen && 'rotate-90'
          )}
        />
      </CollapsibleTrigger>
      {/* Unmounts while closed, so collapsed thinking is not re-parsed on
          every streaming flush. */}
      <CollapsibleContent>
        <div className="px-3 py-2">
          <div className="pl-2 border-l-2 border-border text-[length:calc(var(--chat-font-size)*0.625)] text-muted-foreground/70">
            <Markdown streaming={isStreaming} variant="tool-call">
              {thinking}
            </Markdown>
          </div>
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
})
