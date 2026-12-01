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
import { PRItem } from './NewWorktreeItems'
import { BulkInvestigateBar } from './BulkInvestigateBar'
import { SelectAllControl } from './ItemSelectCheckbox'
import { useMultiSelect } from './hooks/useMultiSelect'
import { ListGroupHeader, ListToolbar, OpenAllToggle } from './compact-list'
import type { ListGroup } from './group-by-order'
import type { GitHubPullRequest } from '@/types/github'
import type { GetContextLinkMatches } from './ContextLinkBadge'
import type { GitProvider } from '@/types/provider'

export interface GitHubPRsTabProps {
  searchQuery: string
  setSearchQuery: (query: string) => void
  includeClosed: boolean
  setIncludeClosed: (include: boolean) => void
  prs: GitHubPullRequest[]
  isLoading: boolean
  isRefetching: boolean
  isSearching: boolean
  error: Error | null
  onRefresh: () => void
  selectedIndex: number
  setSelectedIndex: (index: number) => void
  onSelectPR: (pr: GitHubPullRequest, background?: boolean) => void
  onInvestigatePR: (pr: GitHubPullRequest, background?: boolean) => void
  onBulkInvestigatePRs?: (prs: GitHubPullRequest[]) => void | Promise<void>
  onStackPR: (pr: GitHubPullRequest, background?: boolean) => void
  onPreviewPR: (pr: GitHubPullRequest) => void
  creatingFromNumber: number | null
  creatingFromRepo?: string | null
  stackingFromPR: number | null
  stackingFromRepo?: string | null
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

const getPRKey = (pr: GitHubPullRequest) => githubItemKey(pr)

const NO_GROUPS: ListGroup[] = []

export function GitHubPRsTab({
  searchQuery,
  setSearchQuery,
  includeClosed,
  setIncludeClosed,
  prs,
  isLoading,
  isRefetching,
  isSearching,
  error,
  onRefresh,
  selectedIndex,
  setSelectedIndex,
  onSelectPR,
  onInvestigatePR,
  onBulkInvestigatePRs,
  onStackPR,
  onPreviewPR,
  creatingFromNumber,
  creatingFromRepo = null,
  stackingFromPR,
  stackingFromRepo = null,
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
}: GitHubPRsTabProps) {
  const labels = providerLabels(provider)
  const prPluralLower = `${labels.pullRequest.toLowerCase()}s`
  const multi = useMultiSelect(prs, getPRKey, selectedIndex)
  const matchesByNumber = useMemo(
    () =>
      new Map(
        getContextMatches
          ? prs.map(
              pr =>
                [
                  pr.number,
                  getContextMatches({ type: 'pr', id: pr.number }),
                ] as const
            )
          : []
      ),
    [prs, getContextMatches]
  )

  const groupAt = useMemo(
    () => new Map(groups.map(group => [group.start, group])),
    [groups]
  )

  const handleBulkInvestigate = useCallback(async () => {
    if (!onBulkInvestigatePRs || multi.selectedItems.length < 1) return
    await onBulkInvestigatePRs(multi.selectedItems)
    multi.clear()
  }, [onBulkInvestigatePRs, multi])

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
        placeholder='Search by #number, title, branch, label… or label:"bug"'
        onRefresh={onRefresh}
        isRefreshing={isRefetching}
        refreshLabel={`Refresh ${prPluralLower}`}
      >
        <OpenAllToggle
          includeClosed={includeClosed}
          setIncludeClosed={setIncludeClosed}
          ariaLabel={`${labels.pullRequest} state`}
          allTitle={`Include closed/merged ${labels.pullRequestsShort}`}
        />
        {!isLoading && !error && prs.length > 0 && (
          <SelectAllControl
            id="select-all-prs"
            allChecked={multi.allVisibleChecked}
            someChecked={multi.someVisibleChecked}
            onToggleAll={multi.toggleAllVisible}
            ariaLabel="Select all visible pull requests"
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
              Loading {prPluralLower}...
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
                {error.message || `Failed to load ${prPluralLower}`}
              </span>
            </div>
          ))}

        {!isLoading && !error && prs.length === 0 && !isSearching && (
          <div className="flex items-center justify-center py-8">
            <span className="text-sm text-muted-foreground">
              {searchQuery
                ? `No ${labels.pullRequestsShort} match your search`
                : `No open ${prPluralLower} found`}
            </span>
          </div>
        )}

        {!isLoading && !error && prs.length === 0 && isSearching && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Searching {labels.name}...
            </span>
          </div>
        )}

        {!isLoading && !error && prs.length > 0 && (
          <div className="px-2 py-1">
            {prs.map((pr, index) => {
              const group = groupAt.get(index)
              const key = githubItemKey(pr)
              const showExisting = reusesPrimaryGitHubSource(
                pr,
                hasMultipleGitHubRemotes,
                primaryGitHubRemote
              )
              return (
                <Fragment key={key}>
                  {group && (
                    <ListGroupHeader label={group.label} count={group.count} />
                  )}
                  <PRItem
                    pr={pr}
                    index={index}
                    isSelected={index === selectedIndex}
                    isCreating={isSameGitHubCreateTarget(
                      pr,
                      creatingFromNumber,
                      creatingFromRepo
                    )}
                    contextMatches={
                      showExisting ? matchesByNumber.get(pr.number) : undefined
                    }
                    isStacking={isSameGitHubCreateTarget(
                      pr,
                      stackingFromPR,
                      stackingFromRepo
                    )}
                    isChecked={multi.isChecked(key)}
                    onCheckedChange={checked => multi.toggle(key, checked)}
                    onMouseEnter={() => setSelectedIndex(index)}
                    onClick={bg => onSelectPR(pr, bg)}
                    onInvestigate={bg => onInvestigatePR(pr, bg)}
                    onStack={bg => onStackPR(pr, bg)}
                    onPreview={() => onPreviewPR(pr)}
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

      {multi.showBulkBar && onBulkInvestigatePRs && (
        <BulkInvestigateBar
          count={multi.checkedCount}
          isLoading={isBulkInvestigating}
          noun={multi.checkedCount === 1 ? 'PR' : 'PRs'}
          onClear={multi.clear}
          onInvestigate={() => void handleBulkInvestigate()}
        />
      )}
    </div>
  )
}
