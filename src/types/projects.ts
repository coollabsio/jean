import type { LabelData, Session } from '@/types/chat'
import type { AdvisoryContext, SecurityAlertContext } from '@/types/github'
import type { MagicCodeReviewConfig, MagicCommand } from '@/types/preferences'
import type { OrbitTaskDetail, OrbitTaskLink } from '@/types/orbit'

/**
 * Per-project magic overrides (projects.json `magic`, local machine only).
 * Map keys are the json keys of the matching global `magic_*` struct; an
 * absent key inherits the global value.
 */
export interface MagicOverrides {
  prompts?: Record<string, string>
  models?: Record<string, string>
  backends?: Record<string, string>
  providers?: Record<string, string>
  efforts?: Record<string, string>
  modes?: Record<string, string>
  options?: Record<string, string>
  review_configs?: MagicCodeReviewConfig[]
  commands?: MagicCommand[]
}

/** A custom command shared in a repo's jean.json (prompt text only). */
export interface JeanMagicCommand {
  id: string
  name: string
  prompt: string
  target: MagicCommand['target']
}

/** jean.json `magic` block. Untrusted: prompt text only. */
export interface JeanMagic {
  prompts?: Record<string, string>
  commands?: JeanMagicCommand[]
}

/**
 * Type of session (base branch or worktree)
 */
export type SessionType = 'worktree' | 'base'

export type WorktreeSortMode = 'created' | 'last_activity' | 'manual'

/**
 * How the project canvas groups its rows. 'state' groups by Needs input,
 * Running and Idle; 'server' groups by the Jean server a worktree lives on.
 */
export type WorktreeGroupMode = 'state' | 'server'

/** Group mode of a project canvas without a saved choice. */
export const DEFAULT_WORKTREE_GROUP_MODE: WorktreeGroupMode = 'server'

export type WorktreeOrigin = 'manual' | 'auto_fix'

export interface ProjectAutoFixSettings {
  enabled: boolean
  interval_minutes: number
  issue_limit: number
  max_parallel_worktrees: number
  /** Finished results that can wait for the user before new work stops. */
  max_unreviewed_worktrees?: number
  /** Automatic starts per day. 0 or undefined = no limit. */
  max_issues_per_day?: number
  included_labels?: string[]
  excluded_labels?: string[]
  /** Issues with these labels start first, in this order. */
  priority_labels?: string[]
  planning_backend: string
  planning_model?: string | null
  /** Claude custom CLI profile name for planning (null/undefined = Anthropic). */
  planning_provider?: string | null
  /** Reasoning effort (null/undefined = default). */
  planning_effort?: string | null
  auto_yolo_enabled?: boolean
  /** Review an automatic build, then open a draft pull request. */
  auto_pr_enabled?: boolean
  yolo_backend: string
  yolo_model?: string | null
  /** Claude custom CLI profile name for yolo (null/undefined = Anthropic). */
  yolo_provider?: string | null
  /** Reasoning effort (null/undefined = medium). */
  yolo_effort?: string | null
  active_hours_enabled?: boolean
  active_hours_start?: number
  active_hours_end?: number
}

export interface AutoFixRun {
  stage: 'building' | 'reviewing' | 'fixing' | 'opening_pr' | 'done' | 'stopped'
  /** Why the run stopped. */
  message?: string
}

/** A plan that waits for the user because of the agent's verdict. */
export interface AutoFixHeldPlan {
  issueNumber: number
  verdict: 'needs-info' | 'too-large'
}

/** A GitHub issue Mr. Robot failed to start. */
export interface AutoFixFailedIssue {
  issueNumber: number
  attempts: number
  error: string
  /** Unix seconds */
  failedAt: number
  gaveUp: boolean
}

/**
 * Runtime Mr. Robot status for a project (`get_auto_fix_status`).
 * All timestamps are unix seconds. Resets when the app restarts.
 */
export interface AutoFixStatus {
  lastScanAt: number | null
  nextScanAt: number | null
  /** GitHub rate limit backoff */
  rateLimitedUntil: number | null
  /** Set while a backend usage limit pauses the project. Older servers omit it. */
  quotaPausedUntil?: number | null
  quotaBackend?: string
  lastError: { message: string; at: number } | null
  failedIssues: AutoFixFailedIssue[]
  startingIssues: number[]
  /** Absent when empty, and from older servers. */
  heldPlans?: AutoFixHeldPlan[]
  pendingYoloSessions: number
  /** Issues started today. Older servers omit it. */
  startedToday?: number
  scanning?: boolean
  /** Active hours use the owning server's clock, not the browser clock. */
  activeNow?: boolean
  lastScanSummary?: string | null
  activity?: AutoFixActivity[]
}

export interface AutoFixActivity {
  at: number
  message: string
  issueNumber: number | null
}

export interface AutoFixIssuePreview {
  issueNumber: number
  /** Older servers omit it. */
  title?: string
  labels: string[]
  reason: string
  selected: boolean
  /** `start_auto_fix_issue` accepts the issue. Older servers omit it. */
  canStart?: boolean
}

/**
 * Status of a worktree (for tracking background operations)
 */
export type WorktreeStatus = 'pending' | 'ready' | 'error' | 'deleting'

/**
 * Check if a worktree is a base session
 */
export function isBaseSession(worktree: Worktree): boolean {
  return worktree.session_type === 'base'
}

/**
 * A git project that has been added to Jean, or a folder for organizing projects
 */
/** SSH target of a server project (a project with `server` set is a server). */
export interface ProjectServer {
  host: string
  user?: string | null
  port?: number | null
  /** Private key for `ssh -i` (null = ssh config / agent defaults) */
  identity_file?: string | null
  /** Forward the local SSH agent (`ssh -A`) to the host */
  forward_agent?: boolean
  /** Legacy: old copy of a Jean remote connection (deleted by the app) */
  jean_connection_id?: string | null
  /** The machine Jean runs on: commands run directly, without SSH */
  local?: boolean
}

export interface SentryProjectLink {
  organization_slug: string
  project_slug: string
}

export interface Project {
  /** Client-only owning server for native multi-server views. */
  serverId?: string
  /** Original server-side ID when `id` is a composite client identity. */
  resourceId?: string
  /** Client-only display name for the owning server. */
  serverName?: string
  /** Client-only marker for a read-only cached server snapshot. */
  offline?: boolean
  /** Unique identifier (UUID v4) */
  id: string
  /** Display name (derived from repo directory name, or folder name) */
  name: string
  /** Absolute path to the original git repository (empty for folders) */
  path: string
  /** Branch to create worktrees from (empty for folders) */
  default_branch: string
  /** Unix timestamp when project was added */
  added_at: number
  /** Display order in sidebar (lower = higher in list) */
  order: number
  /** Parent folder ID (undefined = root level) */
  parent_id?: string
  /** True if this is a folder (not a real project) */
  is_folder?: boolean
  /** Path to custom avatar image (relative to app data dir, e.g., "avatars/abc123.png") */
  avatar_path?: string
  /** Auto-detected project icon path (absolute path in project dir) */
  default_avatar_path?: string | null
  /** MCP server names enabled by default for this project (null/undefined = inherit from global) */
  enabled_mcp_servers?: string[] | null
  /** All MCP server names ever seen for this project (prevents re-enabling user-disabled servers) */
  known_mcp_servers?: string[]
  /** Custom system prompt appended to every session execution */
  custom_system_prompt?: string
  /** Default provider profile name for sessions in this project (undefined = use global default) */
  default_provider?: string | null
  /** Default CLI backend for sessions in this project (undefined = use global default) */
  default_backend?: string | null
  /** Custom base directory for worktrees (undefined = use default ~/jean) */
  worktrees_dir?: string | null
  /** Linear personal API key for fetching issues (per-project) */
  linear_api_key?: string | null
  /** Linear team ID to filter issues (undefined/null = show all teams) */
  linear_team_id?: string | null
  /** Plane settings for this project; empty values fall back to global settings */
  plane?: PlaneProjectSettings | null
  /** Orbit settings for this project; empty values fall back to global settings */
  orbit?: OrbitProjectSettings | null
  /** Sentry auth token override for this project */
  sentry_auth_token?: string | null
  /** Sentry organization slug */
  sentry_organization_slug?: string | null
  /** Sentry project slug. Mirrors the first assigned project. */
  sentry_project_slug?: string | null
  /** Sentry projects whose issues are shown together for this Jean project */
  sentry_projects?: SentryProjectLink[]
  /** Sentry region API base URL (auto-resolved from the org) */
  sentry_base_url?: string | null
  /** IDs of linked projects for cross-project context sharing */
  linked_project_ids?: string[]
  /** Per-project automated issue fixing settings */
  auto_fix_settings?: ProjectAutoFixSettings | null
  /** Issues Mr. Robot leaves alone. Change with `set_auto_fix_issue_skipped`. */
  auto_fix_skipped_issues?: number[]
  /** Number of active worktrees, included in the lightweight project list response */
  worktree_count?: number
  /** Whether an active base-branch session exists */
  has_base_session?: boolean
  /** SSH target when this project is a managed server */
  server?: ProjectServer | null
  /** Per-project magic prompt/setting overrides (absent = inherit global) */
  magic?: MagicOverrides
  /** Unix ms when added to the Issues & PRs view; absent = not in the view */
  github_view_added_at?: number
}

export function isServerProject(project: Project): boolean {
  return !!project.server
}

/** `user@host` (or `host`), with `:port` when not 22 — for display. */
export function formatServerTarget(server: ProjectServer): string {
  const destination = server.user
    ? `${server.user}@${server.host}`
    : server.host
  return server.port && server.port !== 22
    ? `${destination}:${server.port}`
    : destination
}

export interface DirEntry {
  name: string
  path: string
  is_dir: boolean
  is_git_repo: boolean
  is_hidden: boolean
}

export interface BrowseDirectoryResult {
  current_path: string
  parent_path?: string
  entries: DirEntry[]
}

/**
 * Check if a project entry is a folder
 */
export function isFolder(project: Project): boolean {
  return project.is_folder === true
}

/**
 * A git worktree that exists for a project but is not tracked by Jean.
 * Command payload (`list_unmanaged_worktrees`), so fields are camelCase.
 */
export interface UnmanagedWorktree {
  path: string
  /** Branch name. Null for detached and bare checkouts. */
  branch: string | null
  /** Full HEAD oid, or empty when git did not print one. */
  head: string
  /** First 7 characters of `head`. */
  headShort: string
  prunable: boolean
  locked: boolean
  detached: boolean
  bare: boolean
}

/** Why a path must not be imported. */
export type BlockedImportKind = 'project' | 'main'

/**
 * A checkout `import_worktree` rejects.
 * `project` is the Jean project path. `main` is the repository's primary
 * working tree when that directory is not the project path.
 */
export interface BlockedImportPath {
  path: string
  kind: BlockedImportKind
}

/** `list_unmanaged_worktrees` payload. Older callers may still return an array. */
export interface UnmanagedWorktreeListing {
  worktrees: UnmanagedWorktree[]
  blockedPaths: BlockedImportPath[]
}

/**
 * A git worktree created for a project
 */
export interface Worktree {
  /** Client-only owning server for native multi-server views. */
  serverId?: string
  /** Original server-side ID when `id` is a composite client identity. */
  resourceId?: string
  /** Unique identifier (UUID v4) */
  id: string
  /** Foreign key to Project */
  project_id: string
  /** Random workspace name (e.g., "fuzzy-tiger") */
  name: string
  /** Absolute path to worktree (configurable base dir, defaults to ~/jean/<project>/<name>) */
  path: string
  /** Git branch name (same as workspace name) */
  branch: string
  /** Base branch this worktree was created from (undefined for legacy worktrees or base sessions) */
  base_branch?: string
  /** Remote the base branch was taken from when explicitly picked (e.g. "fork" for fork/main) */
  base_remote?: string
  /** Unix timestamp when worktree was created */
  created_at: number
  /** Output from setup script (if any) */
  setup_output?: string
  /** The setup script that was executed (if any) */
  setup_script?: string
  /** Whether the setup script succeeded (undefined = no script, true = success, false = failed) */
  setup_success?: boolean
  /** Type of session (defaults to 'worktree' for backward compatibility) */
  session_type?: SessionType
  /** Status of worktree creation (pending while being created in background) */
  status?: WorktreeStatus
  /** GitHub PR number (if a PR has been created) */
  pr_number?: number
  /** GitHub PR URL (if a PR has been created) */
  pr_url?: string
  /** GitHub issue number (if created from an issue) */
  issue_number?: number
  /** Linear issue identifier (e.g. "ENG-123", if created from a Linear issue) */
  linear_issue_identifier?: string
  /** Sentry issue short ID (e.g. "JEAN-42", if created from a Sentry issue) */
  sentry_issue_short_id?: string
  /** Plane work item identifier (e.g. "PROJ-123", if created from a Plane work item) */
  plane_work_item_identifier?: string
  /** Orbit task this worktree was created from */
  orbit_task?: OrbitTaskLink | null
  /** Dependabot security alert number (if created from a security alert) */
  security_alert_number?: number
  /** Dependabot security alert URL on GitHub */
  security_alert_url?: string
  /** Repository security advisory GHSA ID (if created from an advisory) */
  advisory_ghsa_id?: string
  /** Repository security advisory URL on GitHub */
  advisory_url?: string
  /** Cached PR display status (draft, open, review, merged, closed) */
  cached_pr_status?: string
  /** Cached CI check status (success, failure, pending, error) */
  cached_check_status?: string
  /** Cached git behind count (commits behind base branch) */
  cached_behind_count?: number
  /** Cached git ahead count (commits ahead of base branch) */
  cached_ahead_count?: number
  /** Unix timestamp when status was last checked */
  cached_status_at?: number
  /** Cached uncommitted additions (lines added in working directory) */
  cached_uncommitted_added?: number
  /** Cached uncommitted deletions (lines removed in working directory) */
  cached_uncommitted_removed?: number
  /** Cached branch diff additions (lines added vs base branch) */
  cached_branch_diff_added?: number
  /** Cached branch diff deletions (lines removed vs base branch) */
  cached_branch_diff_removed?: number
  /** Cached base branch ahead count (unpushed commits on base branch) */
  cached_base_branch_ahead_count?: number
  /** Cached base branch behind count (commits behind on base branch) */
  cached_base_branch_behind_count?: number
  /** Cached worktree ahead count (commits unique to worktree, ahead of local base) */
  cached_worktree_ahead_count?: number
  /** Cached unpushed count (commits not yet pushed to origin/current_branch) */
  cached_unpushed_count?: number
  /** Remote most recently pushed to for the PR (e.g. "origin" or a fork owner) */
  pr_push_remote?: string
  /** Branch on pr_push_remote most recently pushed to */
  pr_push_branch?: string
  /** User-assigned labels with colors (e.g. "In Progress") */
  labels?: LabelData[]
  /** Deprecated legacy single worktree label; use labels instead. */
  label?: LabelData
  /** Display order within project (lower = higher in list, base sessions ignore this) */
  order: number
  /** Origin/category for this worktree */
  origin?: WorktreeOrigin
  /** Mr. Robot's way from an automatic build to a draft pull request */
  auto_fix_run?: AutoFixRun
  /** Unix timestamp when the worktree was deleted (undefined = live) */
  archived_at?: number
  /** Unix timestamp when worktree was last opened/viewed by the user */
  last_opened_at?: number
}

export interface RecentWorktreeItem {
  projectId: string
  projectName: string
  worktree: Worktree
  session: Session
  lastActivityAt: number
  added: number
  removed: number
}

export interface RecentWorktreesResponse {
  items: RecentWorktreeItem[]
  total: number
  failedWorktreeIds: string[]
}

// =============================================================================
// Worktree Creation Events (from Rust backend)
// =============================================================================

/** Event payload when worktree creation starts */
export interface WorktreeCreatingEvent {
  id: string
  projectId: string
  name: string
  path: string
  branch: string
  prNumber?: number
  issueNumber?: number
  securityAlertNumber?: number
  advisoryGhsaId?: string
  origin?: WorktreeOrigin
  autoOpenInJean: boolean
}

/** Event payload when worktree creation completes */
export interface WorktreeCreatedEvent {
  worktree: Worktree
  autoOpenInJean: boolean
}

/** Event payload when worktree setup script completes (after worktree:created) */
export interface WorktreeSetupCompleteEvent {
  id: string
  project_id: string
  setup_output: string
  setup_script: string
  setup_success: boolean
}

/** Event payload when worktree creation fails */
export interface WorktreeCreateErrorEvent {
  id: string
  project_id: string
  error: string
}

// =============================================================================
// Worktree Deletion Events (from Rust backend)
// =============================================================================

/** Event payload when worktree deletion starts */
export interface WorktreeDeletingEvent {
  id: string
  project_id: string
}

/** Event payload when worktree deletion completes */
export interface WorktreeDeletedEvent {
  id: string
  project_id: string
  teardown_output?: string
}

/** Event payload when worktree deletion fails */
export interface WorktreeDeleteErrorEvent {
  id: string
  project_id: string
  error: string
}

/** Event payload when worktree path already exists */
export interface WorktreePathExistsEvent {
  /** The pending worktree ID that failed */
  id: string
  /** The project ID */
  project_id: string
  /** The conflicting path */
  path: string
  /** Suggested alternative name (with incremented suffix) */
  suggested_name: string
  /** Issue context to use when creating a new worktree with the suggested name */
  issue_context?: {
    number: number
    title: string
    body?: string
    comments: {
      author: { login: string }
      body: string
      createdAt: string
    }[]
  }
  /** PR context to use when creating a new worktree with the suggested name */
  pr_context?: {
    number: number
    title: string
    body?: string
    headRefName: string
    baseRefName: string
    comments: {
      author: { login: string }
      body: string
      createdAt: string
    }[]
    reviews: {
      author: { login: string }
      body: string
      state: string
      submittedAt: string
    }[]
    diff?: string
  }
  /** Security alert context to use when creating a new worktree with the suggested name */
  security_context?: SecurityAlertContext
  /** Advisory context to use when creating a new worktree with the suggested name */
  advisory_context?: AdvisoryContext
  /** Origin of the worktree request */
  origin?: WorktreeOrigin | null
}

/** Event emitted when worktree creation fails because branch already exists */
export interface WorktreeBranchExistsEvent {
  /** The pending worktree ID that failed */
  id: string
  /** The project ID */
  project_id: string
  /** The conflicting branch name */
  branch: string
  /** Suggested alternative name (with incremented suffix) */
  suggested_name: string
  /** Issue context to use when creating a new worktree with the suggested name */
  issue_context?: {
    number: number
    title: string
    body?: string
    comments: {
      author: { login: string }
      body: string
      createdAt: string
    }[]
  }
  /** PR context to use when creating a new worktree with the suggested name */
  pr_context?: {
    number: number
    title: string
    body?: string
    headRefName: string
    baseRefName: string
    comments: {
      author: { login: string }
      body: string
      createdAt: string
    }[]
    reviews: {
      author: { login: string }
      body: string
      state: string
      submittedAt: string
    }[]
    diff?: string
  }
  /** Security alert context to use when creating a new worktree with the suggested name */
  security_context?: SecurityAlertContext
  /** Advisory context to use when creating a new worktree with the suggested name */
  advisory_context?: AdvisoryContext
  /** Orbit task to use when creating a new worktree with the suggested name */
  orbit_context?: OrbitTaskDetail | null
  /** Origin of the worktree request */
  origin?: WorktreeOrigin | null
}

// =============================================================================
// AI-Powered PR Creation
// =============================================================================

/** Response from creating a PR with AI-generated content */
export interface CreatePrResponse {
  /** PR number on GitHub */
  pr_number: number
  /** Full URL to the PR */
  pr_url: string
  /** AI-generated PR title */
  title: string
  /** Whether this PR already existed (was linked, not newly created) */
  existing: boolean
}

/** Response from detecting an existing PR for the current branch */
export interface DetectPrResponse {
  pr_number: number
  pr_url: string
  title: string
}

/** Response from manually linking a PR to a worktree */
export interface LinkWorktreePrResponse {
  pr_number: number
  pr_url: string
  title: string
}

// =============================================================================
// GitHub PR Merge
// =============================================================================

/** Response from merging a GitHub PR */
export interface MergePrResponse {
  merged: boolean
  message: string
}

// =============================================================================
// AI-Powered Commit Creation
// =============================================================================

/** Response from creating a commit with AI-generated message */
export interface CreateCommitResponse {
  /** Git commit hash */
  commit_hash: string
  /** AI-generated commit message */
  message: string
  /** Whether the commit was pushed to remote */
  pushed: boolean
  /** Whether the push fell back to creating a new branch (couldn't push to PR branch) */
  push_fell_back: boolean
  /** Whether the push failed due to permission/authentication errors */
  push_permission_denied: boolean
}

export type CommitJobStatus = 'running' | 'completed' | 'failed'

export interface CommitJob {
  id: string
  worktreePath: string
  status: CommitJobStatus
  response?: CreateCommitResponse
  error?: string
  createdAt: number
  updatedAt: number
}

export interface StartCommitJobResponse {
  job: CommitJob
}

/** Response from reverting the last local commit */
export interface RevertCommitResponse {
  /** Hash of the reverted commit */
  commit_hash: string
  /** Subject line of the reverted commit */
  commit_message: string
}

/** Response from git push */
export interface GitPushResponse {
  output: string
  /** Whether the push fell back to creating a new branch (couldn't push to PR branch) */
  fellBack: boolean
  /** Whether the push failed due to permission/authentication errors */
  permissionDenied: boolean
}

// =============================================================================
// AI-Powered Code Review
// =============================================================================

/** A single finding from an AI code review */
export interface ReviewFinding {
  /** Stable finding number (H1, M2, L3). Missing in older results and CodeRabbit. */
  id?: string
  /** Severity level of the finding */
  severity: 'critical' | 'warning' | 'suggestion'
  /** Primary category for the issue */
  category?:
    | 'security'
    | 'correctness'
    | 'data_loss'
    | 'race_condition'
    | 'api_contract'
    | 'serialization'
    | 'migration'
    | 'testing'
    | 'performance'
    | 'maintainability'
    | 'repo_standard'
  /** Model confidence in the finding */
  confidence?: 'high' | 'medium'
  /** Whether the reviewer confirmed the issue itself */
  verified?: boolean
  /** Whether this finding should block approval */
  blocking?: boolean
  /** Regression (true) or old bug that also exists in the base branch (false) */
  introduced_by_diff?: boolean
  /** How the behavior worked on the base branch (regressions only) */
  base_behavior?: string
  /** File path where the finding applies */
  file: string
  /** Line number if applicable */
  line?: number
  /** Short title for the finding */
  title: string
  /** Detailed explanation of the finding */
  description: string
  /** Concrete scenario where the issue manifests */
  failure_scenario?: string
  /** Optional code suggestion or fix */
  suggestion?: string
}

/** Response from running an AI code review */
export interface ReviewResponse {
  /** Brief summary of the overall changes */
  summary: string
  /** List of review findings */
  findings: ReviewFinding[]
  /** Overall review verdict */
  approval_status: 'approved' | 'changes_requested' | 'needs_discussion'
  /** Intended changes that need a release note */
  release_notes?: string[]
  /** Reviewed areas that looked correct */
  looked_correct?: string[]
  /** Suggested order of work, each step starting with finding id(s) */
  suggested_order?: string[]
}

export interface ReviewResultEntry {
  backend: string
  model: string
  status?: ReviewJobStatus
  result?: ReviewResponse
  error?: string
}

export interface GroupedReviewResults {
  reviews: ReviewResultEntry[]
}

export type StoredReviewResults = ReviewResponse | GroupedReviewResults

export type ReviewJobStatus = 'running' | 'completed' | 'failed' | 'cancelled'

export interface ReviewJob {
  id: string
  reviewRunId: string
  worktreeId: string
  worktreePath: string
  sessionId?: string
  source: 'ai' | 'coderabbit-cli' | string
  backend?: string
  model?: string
  status: ReviewJobStatus
  findingCount?: number
  error?: string
  createdAt: number
  updatedAt: number
}

export interface StartReviewJobResponse {
  job: ReviewJob
}

// =============================================================================
// Release Notes
// =============================================================================

/** A GitHub release from gh release list */
export interface GitHubRelease {
  tagName: string
  name: string
  publishedAt: string
  isLatest: boolean
  isDraft: boolean
  isPrerelease: boolean
}

/** Response from generate_release_notes command */
export interface ReleaseNotesResponse {
  title: string
  body: string
}

// =============================================================================
// Local Merge
// =============================================================================

/** Type of merge operation */
export type MergeType = 'merge' | 'squash' | 'rebase'

/** Response from merge_worktree_to_base command */
export interface MergeWorktreeResponse {
  /** Whether the merge completed successfully */
  success: boolean
  /** Commit hash if successful */
  commit_hash?: string
  /** List of conflicting files if merge had conflicts */
  conflicts?: string[]
  /** Diff showing the conflict details */
  conflict_diff?: string
  /** Whether worktree was cleaned up */
  cleaned_up: boolean
}

/** Response from get_merge_conflicts command */
export interface MergeConflictsResponse {
  /** Whether there are unresolved merge conflicts */
  has_conflicts: boolean
  /** List of files with conflicts */
  conflicts: string[]
  /** Diff showing conflict markers */
  conflict_diff: string
}

/** Per-project Plane settings (snake_case, persisted) */
export interface PlaneProjectSettings {
  api_key?: string | null
  workspace_slug?: string | null
  /** API base URL; empty = Plane Cloud (https://api.plane.so) */
  base_url?: string | null
  /** Plane project UUID to filter work items; empty = all projects */
  project_id?: string | null
}

/** Per-project Orbit settings (snake_case, persisted) */
export interface OrbitProjectSettings {
  /** Empty = global orbit_api_token */
  api_token?: string | null
  /** Instance URL; empty = global orbit_base_url, then https://app.orbit.so */
  base_url?: string | null
  /** Empty = the token's workspace */
  workspace_id?: string | null
  /** Orbit project UUIDs to list tasks from; empty = all projects the token can use */
  project_ids?: string[] | null
}
