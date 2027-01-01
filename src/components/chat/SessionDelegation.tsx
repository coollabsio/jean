import { useCallback } from 'react'
import { FolderGit2 } from '@/components/icons/reicon'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Markdown } from '@/components/ui/markdown'
import { cn } from '@/lib/utils'
import { useWorktree } from '@/services/projects'
import type { SessionDelegator } from '@/types/chat'
import { openSessionInWorktree } from './open-session'
import { describeSessionUpdates, type SessionUpdate } from './session-update'
import { TOOL_CALL_ROW_STICKY_OPEN_CLASS } from './ToolCallInline'

/** Opens the session once its worktree is known, or null while loading. */
function useOpenSession(
  worktreeId: string,
  sessionId: string
): (() => void) | null {
  const { data: worktree } = useWorktree(worktreeId)
  const open = useCallback(() => {
    if (worktree) openSessionInWorktree(worktree, sessionId)
  }, [worktree, sessionId])
  return worktree ? open : null
}

/**
 * One muted line in place of the update a lead receives when sub-sessions
 * finish. A click shows the message each sub-session sent. The open line sticks
 * to the top of the chat, so a long message can be closed without scrolling back.
 */
export function SessionUpdateLine({ updates }: { updates: SessionUpdate[] }) {
  return (
    <Collapsible
      className="min-w-0 text-xs text-muted-foreground"
      data-testid="session-update-line"
    >
      <CollapsibleTrigger
        className={cn(
          'flex w-full min-w-0 cursor-pointer justify-center rounded-md px-2.5 py-1 text-center transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring',
          TOOL_CALL_ROW_STICKY_OPEN_CLASS
        )}
      >
        <span className="truncate">{describeSessionUpdates(updates)}</span>
      </CollapsibleTrigger>
      {/* Unmounts while closed, so the replies are parsed only when read */}
      <CollapsibleContent>
        <div className="mt-2 space-y-4 text-left">
          {updates.map((update, index) => (
            <div
              key={`${update.sessionId}-${index}`}
              className="min-w-0 border-l-2 border-border pl-3"
            >
              <div className="mb-1 font-medium text-foreground [overflow-wrap:anywhere]">
                {describeSessionUpdates([update])}
              </div>
              {update.body ? (
                <Markdown variant="tool-call">{update.body}</Markdown>
              ) : (
                <p>No message</p>
              )}
            </div>
          ))}
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** Muted text for next steps that the user started in sub-sessions. */
export function ParallelStartLine({ names }: { names: string[] }) {
  const one = names.length === 1
  // "F1 · claude-opus-5-6" → "F1"
  const titles = names.map(name => name.replace(/ · [^·]*$/, ''))
  return (
    <p className="px-2.5 py-1 text-center text-xs text-muted-foreground [overflow-wrap:anywhere]">
      Started {names.length} {one ? 'sub-session' : 'sub-sessions'}:{' '}
      {titles.join(', ')}.{' '}
      {one
        ? 'The result comes here when it finishes.'
        : 'The results come here when all of them finish.'}
    </p>
  )
}

/** "Started by <session>" at the top of a session another session started. */
export function DelegatedByRow({ delegator }: { delegator: SessionDelegator }) {
  const open = useOpenSession(
    delegator.origin_worktree_id,
    delegator.origin_session_id
  )
  const name = delegator.origin_name || 'another session'
  return (
    <div className="flex justify-center py-1">
      <button
        type="button"
        aria-label={`Started by ${name}`}
        disabled={!open}
        onClick={() => open?.()}
        className="flex max-w-full items-center gap-1.5 rounded-md px-2 py-0.5 text-xs text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:pointer-events-none"
      >
        <span className="shrink-0">Started by</span>
        <FolderGit2 className="size-3.5 shrink-0" aria-hidden />
        <span className="truncate">{name}</span>
      </button>
    </div>
  )
}
