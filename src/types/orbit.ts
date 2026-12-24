import type { LinearComment, LinearIssue } from './linear'

/**
 * Orbit task. The backend sends the shape of a Linear issue (`state.type`
 * holds the Orbit status category: unstarted, started, completed, cancelled,
 * duplicate), so the issue list UI is shared. The extra fields identify the
 * task across Orbit instances and workspaces.
 */
export interface OrbitTask extends LinearIssue {
  /** Orbit project UUID */
  projectId: string
  /** Orbit workspace UUID */
  workspaceId: string
  /** Normalized Orbit instance URL, e.g. "https://app.orbit.so" */
  instanceUrl: string
  updatedAt: string
}

export interface OrbitTaskDetail extends OrbitTask {
  comments: LinearComment[]
}

/** One page of tasks. Send `nextCursor` back as `cursor`; null on the last page. */
export interface OrbitTaskPage {
  items: OrbitTask[]
  nextCursor: string | null
}

export interface OrbitWorkspace {
  id: string
  name: string
}

/** Orbit project that the API token can use */
export interface OrbitProject {
  id: string
  name: string
  /** Prefix of task identifiers, e.g. "ENG" */
  key: string
  color: string
}

/** Orbit task context loaded into a session or worktree (from backend) */
export interface LoadedOrbitTaskContext {
  taskId: string
  /** e.g. "ENG-12" */
  identifier: string
  title: string
  commentCount: number
  projectName: string
  url?: string
  workspaceId: string
  instanceUrl: string
}

export interface OrbitTaskContextContent {
  taskId: string
  identifier: string
  title: string
  content: string
  workspaceId: string
  instanceUrl: string
}

/** Task link persisted on a worktree (snake_case, Worktree.orbit_task) */
export interface OrbitTaskLink {
  instance_url: string
  workspace_id: string
  task_id: string
  identifier: string
  url: string
}

/**
 * Key that identifies one task across Orbit instances and workspaces. Used
 * for duplicate detection. The backend always sends a normalized instance URL
 * (lowercase scheme and host). The path keeps its case, because a
 * self-hosted base path can be case-sensitive. Only the UUIDs are lowercased.
 */
export function orbitTaskLinkKey(task: {
  instanceUrl: string
  workspaceId: string
  taskId: string
}): string {
  return [
    task.instanceUrl.replace(/\/+$/, ''),
    task.workspaceId.toLowerCase(),
    task.taskId.toLowerCase(),
  ].join('|')
}
