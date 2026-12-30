import { useMemo } from 'react'
import { queryOptions, useQuery } from '@tanstack/react-query'
import { parseServerResourceKey, scopeLikeOwner } from '@/lib/server-resource'
import { invoke } from '@/lib/transport'
import { useAllSessions } from '@/services/chat'
import { useWorktrees } from '@/services/projects'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import { orbitTaskLinkKey } from '@/types/orbit'
import type { AllSessionsResponse } from '@/types/chat'
import type { Worktree } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

export type ContextLinkType =
  | 'issue'
  | 'pr'
  | 'discussion'
  | 'security'
  | 'advisory'
  | 'linear'
  | 'sentry'
  | 'plane'
  | 'orbit'

export interface ContextLinkRef {
  type: ContextLinkType
  /**
   * Issue/PR/discussion/alert number, GHSA ID, Linear or Plane
   * identifier, Sentry short ID, or `orbitTaskLinkKey` of an Orbit task
   */
  id: number | string
}

/** An existing worktree (and optionally a session in it) that uses an item */
export interface ContextLinkMatch {
  worktreeId: string
  worktreeName: string
  worktreePath: string
  sessionId?: string
  sessionName?: string
  /** Set when the worktree is in another copy of the project */
  projectId?: string
  /** Set when that copy is on another Jean server */
  serverName?: string
}

interface ContextLinkUsageResponse {
  issues: Record<string, string[]>
  prs: Record<string, string[]>
  discussions: Record<string, string[]>
  security: Record<string, string[]>
  advisories: Record<string, string[]>
  linear: Record<string, string[]>
}

/** Context references per type; null = only worktree links */
const usageField: Record<
  ContextLinkType,
  keyof ContextLinkUsageResponse | null
> = {
  issue: 'issues',
  pr: 'prs',
  discussion: 'discussions',
  security: 'security',
  advisory: 'advisories',
  linear: 'linear',
  sentry: null,
  plane: null,
  orbit: null,
}

function worktreeLinkId(
  worktree: Worktree,
  type: ContextLinkType
): number | string | undefined {
  switch (type) {
    case 'issue':
      return worktree.issue_number
    case 'pr':
      return worktree.pr_number
    case 'discussion':
      return undefined
    case 'security':
      return worktree.security_alert_number
    case 'advisory':
      return worktree.advisory_ghsa_id
    case 'linear':
      return worktree.linear_issue_identifier
    case 'sentry':
      return worktree.sentry_issue_short_id
    case 'plane':
      return worktree.plane_work_item_identifier
    case 'orbit': {
      const task = worktree.orbit_task
      if (!task?.task_id) return undefined
      return orbitTaskLinkKey({
        instanceUrl: task.instance_url,
        workspaceId: task.workspace_id,
        taskId: task.task_id,
      })
    }
  }
}

function normalizeId(id: number | string): string {
  return String(id).toLowerCase()
}

/** Lookup of the existing worktrees/sessions that use an item */
export interface ContextLinkLookup {
  getMatches: (ref: ContextLinkRef) => ContextLinkMatch[]
  /** Worktree of `currentSessionId`; its matches show only the session name */
  currentWorktreeId?: string
}

export const contextLinkUsageQueryKey = ['context-link-usage'] as const

/** Lookup for one project from its loaded usage, worktrees, and sessions. */
export function buildContextLinkLookup({
  projectId,
  usage,
  worktrees,
  allSessions,
  currentSessionId,
}: {
  projectId: string | null
  usage: ContextLinkUsageResponse | undefined
  worktrees: Worktree[] | undefined
  allSessions: AllSessionsResponse | undefined
  currentSessionId?: string
}): ContextLinkLookup {
  const worktreeById = new Map<string, ContextLinkMatch>()
  const sessionById = new Map<string, ContextLinkMatch>()
  const projectWorktrees = (worktrees ?? []).filter(
    wt => !wt.archived_at && wt.status !== 'pending' && wt.status !== 'deleting'
  )
  for (const wt of projectWorktrees) {
    worktreeById.set(wt.id, {
      worktreeId: wt.id,
      worktreeName: wt.name,
      worktreePath: wt.path,
    })
  }
  // Remote-server projects and worktrees have scoped ids, but session
  // lists and usage refs come back raw: scope them like the project.
  const scope = (id: string) => (projectId ? scopeLikeOwner(projectId, id) : id)
  const projectServerId =
    (projectId && parseServerResourceKey(projectId)?.serverId) ||
    LOCAL_SERVER_ID
  for (const entry of allSessions?.entries ?? []) {
    if ((entry.serverId ?? LOCAL_SERVER_ID) !== projectServerId) continue
    const worktree = worktreeById.get(scope(entry.worktree_id))
    if (!worktree || scope(entry.project_id) !== projectId) continue
    for (const session of entry.sessions) {
      if (session.archived_at) continue
      sessionById.set(scope(session.id), {
        ...worktree,
        sessionId: scope(session.id),
        sessionName: session.name,
      })
    }
  }
  const currentWorktreeId = currentSessionId
    ? sessionById.get(currentSessionId)?.worktreeId
    : undefined

  const getMatches = (ref: ContextLinkRef): ContextLinkMatch[] => {
    const id = normalizeId(ref.id)
    // One match per worktree; prefer a match that names a session
    const byWorktree = new Map<string, ContextLinkMatch>()
    const add = (match: ContextLinkMatch | undefined) => {
      if (!match) return
      const existing = byWorktree.get(match.worktreeId)
      if (!existing || (!existing.sessionId && match.sessionId)) {
        byWorktree.set(match.worktreeId, match)
      }
    }
    for (const wt of projectWorktrees) {
      const linkId = worktreeLinkId(wt, ref.type)
      if (linkId != null && normalizeId(linkId) === id) {
        add(worktreeById.get(wt.id))
      }
    }
    const field = usageField[ref.type]
    const refs = (field && usage?.[field]) || {}
    for (const [key, ids] of Object.entries(refs)) {
      if (normalizeId(key) !== id) continue
      for (const rawId of ids) {
        const refId = scope(rawId)
        add(sessionById.get(refId) ?? worktreeById.get(refId))
      }
    }
    return Array.from(byWorktree.values()).filter(match =>
      match.sessionId
        ? match.sessionId !== currentSessionId
        : match.worktreeId !== currentWorktreeId
    )
  }

  return { getMatches, currentWorktreeId }
}

export function contextLinkUsageQueryOptions(
  projectId: string | null,
  projectPath: string | null
) {
  return queryOptions({
    queryKey: [...contextLinkUsageQueryKey, projectPath, projectId],
    queryFn: () =>
      invoke<ContextLinkUsageResponse>('get_context_link_usage', {
        projectPath,
        projectId,
      }),
    staleTime: 0,
  })
}

/**
 * Find existing worktrees/sessions of a project that already use an issue,
 * PR, security alert, advisory, or Linear issue. Sources: the worktree link
 * fields (worktrees created from an item) and the shared context references
 * (contexts loaded into a session or worktree). Stale IDs are ignored.
 */
export function useContextLinkUsage({
  enabled,
  projectId,
  projectPath,
  currentSessionId,
}: {
  enabled: boolean
  projectId: string | null
  projectPath: string | null
  /** Ignore this session and its worktree-level link (the caller's own) */
  currentSessionId?: string
}): ContextLinkLookup {
  const active = enabled && Boolean(projectId || projectPath)
  const { data: usage } = useQuery({
    ...contextLinkUsageQueryOptions(projectId, projectPath),
    enabled: active,
  })
  const { data: worktrees } = useWorktrees(projectId, {
    enabled: active && Boolean(projectId),
  })
  const { data: allSessions } = useAllSessions(active)

  return useMemo(
    () =>
      buildContextLinkLookup({
        projectId,
        usage,
        worktrees,
        allSessions,
        currentSessionId,
      }),
    [allSessions, currentSessionId, projectId, usage, worktrees]
  )
}

/**
 * "worktree › session", with the server first when it is another one. Only
 * the session name inside the current worktree.
 */
export function contextLinkMatchLabel(
  match: ContextLinkMatch,
  currentWorktreeId?: string
): string {
  if (match.sessionName && match.worktreeId === currentWorktreeId)
    return match.sessionName
  // The server is first: narrow rows cut the end of the label.
  return [match.serverName, match.worktreeName, match.sessionName]
    .filter(Boolean)
    .join(' › ')
}

/** Open the worktree/session of a match, keeping the current presentation */
export function openContextLinkMatch(
  match: Pick<ContextLinkMatch, 'worktreeId' | 'worktreePath' | 'sessionId'>
): void {
  const projects = useProjectsStore.getState()
  const chat = useChatStore.getState()
  projects.selectWorktree(match.worktreeId)
  chat.registerWorktreePath(match.worktreeId, match.worktreePath)
  if (match.sessionId) {
    chat.setActiveSession(match.worktreeId, match.sessionId)
  }

  if (useUIStore.getState().sessionChatModalOpen || !chat.activeWorktreePath) {
    window.dispatchEvent(
      new CustomEvent('open-worktree-modal', {
        detail: {
          worktreeId: match.worktreeId,
          worktreePath: match.worktreePath,
        },
      })
    )
    return
  }
  chat.setActiveWorktree(match.worktreeId, match.worktreePath)
}
