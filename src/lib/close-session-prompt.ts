import { parseServerResourceKey } from '@/lib/server-resource'

/**
 * Adds a last step to a magic prompt that is sent into the session: the agent
 * closes its own session through Jean MCP when the task succeeds. Without a
 * session id, the prompt does not change.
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
  return `${prompt} When the task succeeds, as your last step, close this session with the Jean MCP \`delete_session\` tool (sessionId: "${sessionId}"). If the task fails, keep the session open.`
}
