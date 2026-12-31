import { parseServerResourceKey } from '@/lib/server-resource'

/**
 * Adds a last step to a magic prompt that is sent into the session: the agent
 * closes its own session through Jean MCP when the task succeeds, after the
 * sub-sessions it leads in the same worktree. Those in other worktrees stay
 * open, because they can hold unmerged work. Without a session id, the prompt
 * does not change.
 *
 * The agent runs on the server that owns the session, and that server's Jean
 * MCP knows only raw ids, so a client-side `serverId:sessionId` key is
 * unscoped first.
 */
export function withCloseSessionStep(
  prompt: string,
  closeSessionId?: string | null
): string {
  if (!closeSessionId) return prompt
  const sessionId =
    parseServerResourceKey(closeSessionId)?.resourceId ?? closeSessionId
  return [
    prompt,
    `When the task succeeds, as your last steps, close the sub-sessions of this session, then this session, with the Jean MCP \`delete_session\` tool.`,
    `To find the sub-sessions, call \`list_sessions\` for this worktree (\`get_current_context\` gives the worktreeId): a sub-session has \`delegatedBy.origin_session_id\` "${sessionId}", or the id of another of these sub-sessions.`,
    `Keep a sub-session open when it still runs or waits for input.`,
    `Close this session last (sessionId: "${sessionId}"), because this can end your run.`,
    `If the task fails, keep all sessions open.`,
  ].join(' ')
}
