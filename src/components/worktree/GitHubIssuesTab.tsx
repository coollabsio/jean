import { Fragment, useCallback, useMemo, type ReactNode } from 'react'
import { Loader2, AlertCircle } from '@/components/icons/reicon'
import { githubItemKey, isGhAuthError } from '@/services/github'
import {
  isSameGitHubCreateTarget,
  reusesPrimaryGitHubSource,
} from '@/lib/remote-worktree-sources'
import { GhAuthError } from '@/components/shared/GhAuthError'
import { isGlabAuthError } from '@/services/glab-cli'
import { GlabAuthError } from '@/components/shared/GlabAuthError'
import { providerLabels } from '@/services/git-provider'
import { ScrollArea } from '@/components/ui/scroll-area'
import { IssueItem } from './NewWorktreeItems'
import { BulkInvestigateBar } from './BulkInvestigateBar'
import { SelectAllControl } from './ItemSelectCheckbox'
import { useMultiSelect } from './hooks/useMultiSelect'
import { ListGroupHeader, ListToolbar, OpenAllToggle } from './compact-list'
import type { ListGroup } from './group-by-order'
import type { GitHubIssue } from '@/types/github'
import type { GetContextLinkMatches } from './ContextLinkBadge'
import type { GitProvider } from '@/types/provider'

export interface GitHubIssuesTabProps {
  searchQuery: string
  setSearchQuery: (query: string) => void
  includeClosed: boolean
  setIncludeClosed: (include: boolean) => void
  issues: GitHubIssue[]
  isLoading: boolean
  isRefetching: boolean
  isSearching: boolean
  error: Error | null
  onRefresh: () => void
  selectedIndex: number
  setSelectedIndex: (index: number) => void
  onSelectIssue: (issue: GitHubIssue, background?: boolean) => void
  onInvestigateIssue: (issue: GitHubIssue, background?: boolean) => void
  onBulkInvestigateIssues?: (issues: GitHubIssue[]) => void | Promise<void>
  onPreviewIssue: (issue: GitHubIssue) => void
  creatingFromNumber: number | null
  creatingFromRepo?: string | null
  showSource?: boolean
  hasMultipleGitHubRemotes?: boolean
  primaryGitHubRemote?: string | null
  isBulkInvestigating?: boolean
  searchInputRef: React.RefObject<HTMLInputElement | null>
  onLogin: () => void
  isCliInstalled: boolean
  provider?: GitProvider
  /**
   * Whether the git-host provider has been resolved. While false the provider
   * still defaults to `github`, so we defer the auth-error branch to avoid a
   * transient "Sign in to GitHub" flash on GitLab projects.
   */
  providerResolved?: boolean
  getContextMatches?: GetContextLinkMatches
  /** State groups to head the list with; empty while searching */
  groups?: ListGroup[]
  /** Extra right-aligned toolbar controls (investigate model picker) */
  toolbarEnd?: ReactNode
}

const getIssueKey = (issue: GitHubIssue) => githubItemKey(issue)

const NO_GROUPS: ListGroup[] = []

export function GitHubIssuesTab({
  searchQuery,
  setSearchQuery,
  includeClosed,
  setIncludeClosed,
  issues,
  isLoading,
  isRefetching,
  isSearching,
  error,
  onRefresh,
  selectedIndex,
  setSelectedIndex,
  onSelectIssue,
  onInvestigateIssue,
  onBulkInvestigateIssues,
  onPreviewIssue,
  creatingFromNumber,
  creatingFromRepo = null,
  showSource = false,
  hasMultipleGitHubRemotes = false,
  primaryGitHubRemote = null,
  isBulkInvestigating = false,
  searchInputRef,
  onLogin,
  isCliInstalled,
  provider = 'github',
  providerResolved = true,
  getContextMatches,
  groups = NO_GROUPS,
  toolbarEnd,
}: GitHubIssuesTabProps) {
  const labels = providerLabels(provider)
  const multi = useMultiSelect(issues, getIssueKey, selectedIndex)
  const matchesByNumber = useMemo(
    () =>
      new Map(
        getContextMatches
          ? issues.map(
              issue =>
                [
                  issue.number,
                  getContextMatches({ type: 'issue', id: issue.number }),
                ] as const
            )
          : []
      ),
    [issues, getContextMatches]
  )

  const groupAt = useMemo(
    () => new Map(groups.map(group => [group.start, group])),
    [groups]
  )

  const handleBulkInvestigate = useCallback(async () => {
    if (!onBulkInvestigateIssues || multi.selectedItems.length < 1) return
    await onBulkInvestigateIssues(multi.selectedItems)
    multi.clear()
  }, [onBulkInvestigateIssues, multi])

  const handleLabelClick = (labelName: string) => {
    const token = `label:"${labelName}"`
    if (!searchQuery.includes(token)) {
      setSearchQuery(searchQuery ? `${searchQuery} ${token}` : token)
    }
  }

  return (
    <div className="flex flex-col flex-1 min-h-0" onKeyDown={multi.onKeyDown}>
      <ListToolbar
        searchInputRef={searchInputRef}
        searchQuery={searchQuery}
        setSearchQuery={setSearchQuery}
        placeholder='Search by #number, title, label… or label:"bug"'
        onRefresh={onRefresh}
        isRefreshing={isRefetching}
        refreshLabel="Refresh issues"
      >
        <OpenAllToggle
          includeClosed={includeClosed}
          setIncludeClosed={setIncludeClosed}
          ariaLabel="Issue state"
          allTitle="Include closed issues"
        />
        {!isLoading && !error && issues.length > 0 && (
          <SelectAllControl
            id="select-all-issues"
            allChecked={multi.allVisibleChecked}
            someChecked={multi.someVisibleChecked}
            onToggleAll={multi.toggleAllVisible}
            ariaLabel="Select all visible issues"
            showSeparator={false}
          />
        )}
        {toolbarEnd}
      </ListToolbar>

      <ScrollArea className="flex-1">
        {isLoading && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Loading issues...
            </span>
          </div>
        )}

        {error && !providerResolved && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
          </div>
        )}

        {error &&
          providerResolved &&
          ((
            provider === 'gitlab'
              ? isGlabAuthError(error)
              : isGhAuthError(error)
          ) ? (
            provider === 'gitlab' ? (
              <GlabAuthError
                onLogin={onLogin}
                isGlabInstalled={isCliInstalled}
              />
            ) : (
              <GhAuthError onLogin={onLogin} isGhInstalled={isCliInstalled} />
            )
          ) : (
            <div className="flex flex-col items-center justify-center py-8 px-4 text-center">
              <AlertCircle className="h-5 w-5 text-destructive mb-2" />
              <span className="text-sm text-muted-foreground">
                {error.message || 'Failed to load issues'}
              </span>
            </div>
          ))}

        {!isLoading && !error && issues.length === 0 && !isSearching && (
          <div className="flex items-center justify-center py-8">
            <span className="text-sm text-muted-foreground">
              {searchQuery
                ? 'No issues match your search'
                : 'No open issues found'}
            </span>
          </div>
        )}

        {!isLoading && !error && issues.length === 0 && isSearching && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Searching {labels.name}...
            </span>
          </div>
        )}

        {!isLoading && !error && issues.length > 0 && (
          <div className="px-2 py-1">
            {issues.map((issue, index) => {
              const group = groupAt.get(index)
              const key = githubItemKey(issue)
              const showExisting = reusesPrimaryGitHubSource(
                issue,
                hasMultipleGitHubRemotes,
                primaryGitHubRemote
              )
              return (
                <Fragment key={key}>
                  {group && (
                    <ListGroupHeader label={group.label} count={group.count} />
                  )}
                  <IssueItem
                    issue={issue}
                    index={index}
                    isSelected={index === selectedIndex}
                    isCreating={isSameGitHubCreateTarget(
                      issue,
                      creatingFromNumber,
                      creatingFromRepo
                    )}
                    contextMatches={
                      showExisting
                        ? matchesByNumber.get(issue.number)
                        : undefined
                    }
                    isChecked={multi.isChecked(key)}
                    onCheckedChange={checked => multi.toggle(key, checked)}
                    onMouseEnter={() => setSelectedIndex(index)}
                    onClick={bg => onSelectIssue(issue, bg)}
                    onInvestigate={bg => onInvestigateIssue(issue, bg)}
                    onPreview={() => onPreviewIssue(issue)}
                    onLabelClick={handleLabelClick}
                    showSource={showSource}
                    githubAvatars={provider === 'github'}
                  />
                </Fragment>
              )
            })}
            {isSearching && (
              <div className="flex items-center justify-center py-2">
                <Loader2 className="h-3 w-3 animate-spin text-muted-foreground" />
                <span className="ml-1.5 text-xs text-muted-foreground">
                  Searching {labels.name} for more results...
                </span>
              </div>
            )}
          </div>
        )}
      </ScrollArea>

      {multi.showBulkBar && onBulkInvestigateIssues && (
        <BulkInvestigateBar
          count={multi.checkedCount}
          isLoading={isBulkInvestigating}
          noun={multi.checkedCount === 1 ? 'issue' : 'issues'}
          onClear={multi.clear}
          onInvestigate={() => void handleBulkInvestigate()}
        />
      )}
    </div>
  )
}
