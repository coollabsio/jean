import { memo } from 'react'
import { DiscussionItem } from '@/components/worktree/GitHubDiscussionsTab'
import { LinearIssueItem } from '@/components/worktree/LinearIssueItem'
import {
  AdvisoryItem,
  IssueItem,
  PRItem,
  SecurityAlertItem,
} from '@/components/worktree/NewWorktreeItems'
import { SentryIssueItem } from '@/components/worktree/SentryIssueItem'
import { WORK_ITEM_PROVIDERS } from '@/components/worktree/work-item-providers'
import {
  canInvestigate,
  canPreview,
  type GitHubViewEntry,
} from './github-view-items'
import type { StartAction } from './useStartGitHubItems'

interface GitHubViewRowProps {
  entry: GitHubViewEntry
  index: number
  isSelected: boolean
  isChecked: boolean
  isStarting: boolean
  showSource: boolean
  /** Width of the Sentry ID column, in characters */
  idColumnChars: number | undefined
  onHover: (index: number) => void
  onCheck: (key: string, checked: boolean) => void
  onStart: (
    entry: GitHubViewEntry,
    action: StartAction,
    background: boolean
  ) => void
  onPreview: (entry: GitHubViewEntry) => void
  onLabelClick: (label: string) => void
}

/** Memoized: the view can list hundreds of rows, and hover selects a row. */
export const GitHubViewRow = memo(function GitHubViewRow({
  entry,
  index,
  isSelected,
  isChecked,
  isStarting,
  showSource,
  idColumnChars,
  onHover,
  onCheck,
  onStart,
  onPreview,
  onLabelClick,
}: GitHubViewRowProps) {
  const { item, matches } = entry
  const common = {
    index,
    isSelected,
    isCreating: isStarting,
    contextMatches: matches,
    onMouseEnter: () => onHover(index),
    onClick: (background: boolean) => onStart(entry, 'start', background),
  }
  const actions = {
    isChecked,
    onCheckedChange: (checked: boolean) => onCheck(entry.key, checked),
    onInvestigate: (background: boolean) =>
      onStart(entry, 'investigate', background),
    onPreview: () => onPreview(entry),
  }
  switch (item.kind) {
    case 'issue':
      return (
        <IssueItem
          {...common}
          {...actions}
          issue={item.data}
          showSource={showSource}
          githubAvatars={entry.provider === 'github'}
          onLabelClick={onLabelClick}
        />
      )
    case 'pr':
      return (
        <PRItem
          {...common}
          {...actions}
          pr={item.data}
          showSource={showSource}
          githubAvatars={entry.provider === 'github'}
          onLabelClick={onLabelClick}
          onStack={background => onStart(entry, 'stack', background)}
        />
      )
    case 'discussion':
      return <DiscussionItem {...common} discussion={item.data} />
    case 'security':
      return <SecurityAlertItem {...common} {...actions} alert={item.data} />
    case 'advisory':
      return <AdvisoryItem {...common} {...actions} advisory={item.data} />
    case 'linear':
    case 'plane':
    case 'orbit':
      return (
        <LinearIssueItem
          {...common}
          {...(canInvestigate(item.kind) && actions)}
          onPreview={canPreview(item.kind) ? actions.onPreview : undefined}
          issue={item.data}
          providerLabel={WORK_ITEM_PROVIDERS[item.kind].label}
        />
      )
    case 'sentry': {
      const { onPreview: _, ...sentryActions } = actions
      return (
        <SentryIssueItem
          {...common}
          {...sentryActions}
          issue={item.data}
          idColumnChars={idColumnChars}
        />
      )
    }
  }
})
