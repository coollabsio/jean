/**
 * Git diff types for displaying GitHub-style diffs
 */

/** A single file in a diff */
export interface DiffFile {
  /** File path relative to repo root */
  path: string
  /** Previous file path (for renames) */
  old_path: string | null
  /** File status: "added", "modified", "deleted", "renamed", "untracked" */
  status: 'added' | 'modified' | 'deleted' | 'renamed' | 'untracked'
  /** Lines added */
  additions: number
  /** Lines removed */
  deletions: number
  /** Whether this is a binary file */
  is_binary: boolean
  /** True when raw_patch has only this file's header: the diff is too large */
  too_large: boolean
  /** Identifies the file's change; set only by a files-only listing */
  hash?: string
}

/** Metadata for a single commit */
export interface CommitInfo {
  /** Full 40-char SHA */
  sha: string
  /** Abbreviated 7-char SHA */
  shortSha: string
  /** Subject line of the commit message */
  message: string
  /** Author name */
  authorName: string
  /** Author date in ISO 8601 format */
  authorDate: string
  /** Total lines added */
  additions: number
  /** Total lines removed */
  deletions: number
}

/** Paginated commit history result */
export interface CommitHistoryResult {
  commits: CommitInfo[]
  totalCount: number
  hasMore: boolean
}

/** Complete diff response */
export interface GitDiff {
  /** Type of diff: "uncommitted", "branch", or "commit" */
  diff_type: 'uncommitted' | 'branch' | 'commit'
  /** Base ref (e.g., "origin/main" or "HEAD") */
  base_ref: string
  /** Target ref (e.g., "HEAD" or "working directory") */
  target_ref: string
  /** Total lines added */
  total_additions: number
  /** Total lines removed */
  total_deletions: number
  /** Files changed */
  files: DiffFile[]
  /** Raw unified diff patch output (for rendering with external libraries) */
  raw_patch: string
}

/** Request to open the diff modal */
export interface DiffRequest {
  type: 'uncommitted' | 'branch' | 'checkpoints'
  worktreePath: string
  baseBranch: string
  /** Remote the base branch lives on, when it isn't origin */
  baseRemote?: string
  /** Worktree id — required for AI checkpoints tab */
  worktreeId?: string
  /** Optional checkpoint to pre-select when opening the checkpoints tab */
  checkpointId?: string
}
