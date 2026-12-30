import { memo } from 'react'
import { DiscussionItem } from '@/components/worktree/GitHubDiscussionsTab'
import {
  AdvisoryItem,
  IssueItem,
  PRItem,
  SecurityAlertItem,
} from '@/components/worktree/NewWorktreeItems'
import type { GitHubViewEntry } from './github-view-items'
import type { StartAction } from './useStartGitHubItems'

interface GitHubViewRowProps {
  entry: GitHubViewEntry
  index: number
  isSelected: boolean
  isChecked: boolean
  isStarting: boolean
  showSource: boolean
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
  }
})
