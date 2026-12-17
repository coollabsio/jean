import { isLivePermissionRequest } from '@/components/chat/permission-approval-utils'
import { useChatStore } from '@/store/chat-store'
import type { PermissionDenial, Session } from '@/types/chat'

/**
 * Live requests are the approval, permission and user-input requests a
 * running backend waits on. The server saves them in the session while they
 * wait (`model.DropOrphanedRequests`), so it is the source of truth: a client
 * that missed an event takes them from the session.
 *
 * Codex MCP elicitations are not listed: the server answers them itself.
 */
const LIVE_REQUEST_LISTS = [
  [
    'pendingCodexCommandApprovalRequests',
    'pending_codex_command_approval_requests',
  ],
  ['pendingCodexPermissionRequests', 'pending_codex_permission_requests'],
  ['pendingCodexUserInputRequests', 'pending_codex_user_input_requests'],
  [
    'pendingCodexDynamicToolCallRequests',
    'pending_codex_dynamic_tool_call_requests',
  ],
  ['pendingOpencodePermissionRequests', 'pending_opencode_permission_requests'],
] as const

type ChatState = ReturnType<typeof useChatStore.getState>
type StoreKey =
  | (typeof LIVE_REQUEST_LISTS)[number][0]
  | 'pendingPermissionDenials'

/** The Claude after-turn denials stay: they wait for the user, not a run. */
function withLiveDenials(
  current: PermissionDenial[],
  live: PermissionDenial[]
): PermissionDenial[] {
  return [...current.filter(d => !isLivePermissionRequest(d)), ...live]
}

function setLists(
  sessionId: string,
  next: Partial<Record<StoreKey, unknown[]>>
): void {
  const state = useChatStore.getState()
  const update: Partial<ChatState> = {}
  for (const [key, list] of Object.entries(next) as [StoreKey, unknown[]][]) {
    const current = (state[key] as Record<string, unknown[]>)[sessionId] ?? []
    if (JSON.stringify(current) === JSON.stringify(list)) continue
    Object.assign(update, { [key]: { ...state[key], [sessionId]: list } })
  }
  if (Object.keys(update).length > 0) useChatStore.setState(update)
}

/** Show the live requests the server holds for the session, and only those. */
export function applyLiveRequests(sessionId: string, session: Session): void {
  const next: Partial<Record<StoreKey, unknown[]>> = {}
  for (const [key, field] of LIVE_REQUEST_LISTS)
    next[key] = session[field] ?? []
  const denials =
    useChatStore.getState().pendingPermissionDenials[sessionId] ?? []
  next.pendingPermissionDenials = withLiveDenials(
    denials,
    (session.pending_permission_denials ?? []).filter(isLivePermissionRequest)
  )
  setLists(sessionId, next)
}

/** The run ended: no backend waits for the session's live requests now. */
export function clearLiveRequests(sessionId: string): void {
  const next: Partial<Record<StoreKey, unknown[]>> = {}
  for (const [key] of LIVE_REQUEST_LISTS) next[key] = []
  const denials =
    useChatStore.getState().pendingPermissionDenials[sessionId] ?? []
  next.pendingPermissionDenials = withLiveDenials(denials, [])
  setLists(sessionId, next)
}
