import {
  ArrowDownToLine,
  ArrowDownUp,
  ArrowUpToLine,
  Bug,
  CircleDot,
  Eye,
  FileText,
  GitBranchPlus,
  GitCommitHorizontal,
  GitMerge,
  GitPullRequest,
  GitPullRequestArrow,
  ListChecks,
  Link2,
  MessageSquare,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Undo2,
} from '@/components/icons/reicon'
import type { MagicCommand } from '@/types/preferences'

/*
 * Shared magic menu definition. Used by MagicModal (desktop + mobile grid) and
 * the chat toolbar MobileToolbarMenu, so the item lists cannot drift apart.
 */

export type MagicOption =
  | 'load-context'
  | 'inject-session'
  | 'linked-projects'
  | 'fork-session'
  | 'check-github-issues'
  | 'commit'
  | 'commit-and-push'
  | 'commit-in-session'
  | 'comment-and-close-issue'
  | 'pull'
  | 'push'
  | 'sync'
  | 'open-pr'
  | 'link-pr'
  | 'update-pr'
  | 'review'
  | 'merge'
  | 'resolve-conflicts'
  | 'release-notes'
  | 'pre-release-review'
  | 'investigate-issue'
  | 'investigate-pr'
  | 'investigate-advisory'
  | 'merge-pr'
  | 'review-comments'
  | 'revert-last-commit'

/** Menu id of a custom magic command: `custom:<command id>`. */
export type CustomMagicOptionId = `custom:${string}`

export function customMagicOptionId(commandId: string): CustomMagicOptionId {
  return `custom:${commandId}`
}

export function isCustomMagicOption(id: string): id is CustomMagicOptionId {
  return id.startsWith('custom:')
}

/** Command id of a `custom:<id>` menu id. */
export function customMagicCommandId(id: CustomMagicOptionId): string {
  return id.slice('custom:'.length)
}

export interface MagicActionOptions {
  /** Close the session after the action succeeds (Shift, or the mobile dropdown). */
  closeSession?: boolean
  /** open-pr only: after the PR is created, merge it and delete the worktree. */
  mergeAndRemove?: boolean
}

/** Dropdown label of the Create PR row's "create, merge, remove" action. */
export const CREATE_MERGE_REMOVE_LABEL = 'Create, merge & remove worktree'

/** `magic-option` event detail: an option, or an option with run options. */
export type MagicOptionEventDetail =
  | MagicOption
  | CustomMagicOptionId
  | ({ option: MagicOption | CustomMagicOptionId } & MagicActionOptions)

/** Options shown as menu items (load-context is only reachable via events). */
export type MagicMenuOption = Exclude<MagicOption, 'load-context'>

/** Any menu item id: a built-in option or a custom command. */
export type MagicMenuItemId = MagicMenuOption | CustomMagicOptionId

export interface MagicOptionItem {
  id: MagicMenuItemId
  label: string
  icon: typeof GitCommitHorizontal
  /** Shortcut key. Empty for custom commands past the ninth. */
  key: string
  /** Custom commands: where the command comes from, e.g. `jean_json`. */
  source?: string
}

/** Custom commands only get digit keys, and only in the native app. */
export const CUSTOM_MAGIC_KEY_COUNT = 9

export interface MagicSection {
  header: string
  options: MagicOptionItem[]
}

export interface MagicColumns {
  left: MagicSection[]
  right: MagicSection[]
  all: MagicSection[]
}

export interface MagicOptionAvailability {
  hasOpenPr: boolean
  hasIssueContexts: boolean
  hasSentryContexts: boolean
  hasOrbitContexts?: boolean
  hasPrContexts: boolean
  hasAdvisoryContexts: boolean
}

/**
 * Which investigation "Investigate Issue" runs: GitHub issues first, then
 * Sentry issues, then Orbit tasks.
 */
export function resolveIssueInvestigateType({
  hasIssueContexts,
  hasSentryContexts,
  hasOrbitContexts,
}: Pick<
  MagicOptionAvailability,
  'hasIssueContexts' | 'hasSentryContexts' | 'hasOrbitContexts'
>): 'issue' | 'sentry-issue' | 'orbit-task' {
  if (hasIssueContexts) return 'issue'
  if (hasSentryContexts) return 'sentry-issue'
  if (hasOrbitContexts) return 'orbit-task'
  return 'issue'
}

/** Whether an option is unavailable because required context is missing. */
export function isMagicOptionUnavailable(
  option: MagicOption | CustomMagicOptionId,
  {
    hasOpenPr,
    hasIssueContexts,
    hasSentryContexts,
    hasOrbitContexts = false,
    hasPrContexts,
    hasAdvisoryContexts,
  }: MagicOptionAvailability
): boolean {
  switch (option) {
    case 'comment-and-close-issue':
      return !hasIssueContexts
    case 'investigate-issue':
      return !hasIssueContexts && !hasSentryContexts && !hasOrbitContexts
    case 'investigate-pr':
      return !hasPrContexts
    case 'investigate-advisory':
      return !hasAdvisoryContexts
    case 'review-comments':
    case 'merge-pr':
      return !hasOpenPr
    default:
      return false
  }
}

export interface MagicColumnOptions {
  /** GitHub-only actions are hidden for other git providers. */
  isGitHub?: boolean
}

export function buildMagicColumns(
  hasOpenPr: boolean,
  customCommands: readonly (Pick<MagicCommand, 'id' | 'name'> & {
    source?: string
  })[] = [],
  { isGitHub = true }: MagicColumnOptions = {}
): MagicColumns {
  const left: MagicSection[] = [
    {
      header: 'Context',
      options: [
        {
          id: 'inject-session',
          label: 'Reference Session',
          icon: MessageSquare,
          key: 'J',
        },
        {
          id: 'linked-projects',
          label: 'Linked Projects',
          icon: Link2,
          key: 'K',
        },
        {
          id: 'fork-session',
          label: 'Fork Session',
          icon: GitBranchPlus,
          key: 'W',
        },
        {
          id: 'check-github-issues',
          label: 'Check Issues',
          icon: Bug,
          key: 'Q',
        },
      ],
    },
    {
      header: 'Commit',
      options: [
        { id: 'commit', label: 'Commit', icon: GitCommitHorizontal, key: 'C' },
        {
          id: 'commit-and-push',
          label: 'Commit & Push',
          icon: GitCommitHorizontal,
          key: 'P',
        },
        {
          id: 'commit-in-session',
          label: 'Commit This Session',
          icon: GitCommitHorizontal,
          key: 'L',
        },
        {
          id: 'comment-and-close-issue',
          label: 'Comment & Close Issue',
          icon: GitCommitHorizontal,
          key: 'H',
        },
        {
          id: 'revert-last-commit',
          label: 'Revert Commit',
          icon: Undo2,
          key: 'Z',
        },
      ],
    },
    {
      header: 'Sync',
      options: [
        { id: 'sync', label: 'Sync', icon: ArrowDownUp, key: 'T' },
        { id: 'pull', label: 'Pull', icon: ArrowDownToLine, key: 'D' },
        { id: 'push', label: 'Push', icon: ArrowUpToLine, key: 'U' },
      ],
    },
  ]

  const right: MagicSection[] = [
    {
      header: 'Pull Request',
      options: [
        {
          id: 'open-pr',
          label: hasOpenPr ? 'Open' : 'Create',
          icon: GitPullRequest,
          key: 'O',
        },
        {
          id: 'link-pr',
          label: 'Link PR',
          icon: Link2,
          key: 'B',
        },
        { id: 'review', label: 'Review', icon: Eye, key: 'R' },
        {
          id: 'review-comments',
          label: 'PR Comments',
          icon: MessageSquare,
          key: 'V',
        },
        { id: 'merge-pr', label: 'Merge', icon: GitMerge, key: 'N' },
      ],
    },
    {
      header: 'Release',
      options: [
        ...(isGitHub
          ? [
              {
                id: 'release-notes' as const,
                label: 'Generate Release Notes',
                icon: FileText,
                key: 'G',
              },
            ]
          : []),
        {
          id: 'pre-release-review',
          label: 'Pre-release Review',
          icon: ListChecks,
          key: 'X',
        },
        {
          id: 'update-pr',
          label: 'Generate PR Description',
          icon: RefreshCw,
          key: 'E',
        },
      ],
    },
    {
      header: 'Investigate',
      options: [
        { id: 'investigate-issue', label: 'Issue', icon: CircleDot, key: 'I' },
        {
          id: 'investigate-pr',
          label: 'PR',
          icon: GitPullRequestArrow,
          key: 'A',
        },
        {
          id: 'investigate-advisory',
          label: 'Advisory',
          icon: ShieldAlert,
          key: 'Y',
        },
      ],
    },
    {
      header: 'Branch',
      options: [
        { id: 'merge', label: 'Merge to Base', icon: GitMerge, key: 'M' },
        {
          id: 'resolve-conflicts',
          label: 'Resolve Conflicts',
          icon: GitMerge,
          key: 'F',
        },
      ],
    },
  ]

  if (customCommands.length > 0) {
    right.push({
      header: 'Custom',
      options: customCommands.map((command, index) => ({
        id: customMagicOptionId(command.id),
        label: command.name,
        icon: Sparkles,
        key: index < CUSTOM_MAGIC_KEY_COUNT ? String(index + 1) : '',
        source: command.source,
      })),
    })
  }

  return { left, right, all: [...left, ...right] }
}
