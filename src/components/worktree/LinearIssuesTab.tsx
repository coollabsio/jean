import { useCallback, useMemo } from 'react'
import { Loader2, AlertCircle } from '@/components/icons/reicon'
import {
  WORK_ITEM_PROVIDERS,
  type WorkItemProvider,
} from './work-item-providers'
import { ScrollArea } from '@/components/ui/scroll-area'
import { LinearIssueItem } from './LinearIssueItem'
import type { GetContextLinkMatches } from './ContextLinkBadge'
import type { ContextLinkRef } from '@/hooks/useContextLinkUsage'
import { BulkInvestigateBar } from './BulkInvestigateBar'
import { SelectAllControl } from './ItemSelectCheckbox'
import { useMultiSelect } from './hooks/useMultiSelect'
import { ListToolbar } from './compact-list'
import type { LinearIssue } from '@/types/linear'
import { orbitTaskLinkKey } from '@/types/orbit'

export interface LinearIssuesTabProps {
  /** Issue tracker of the items (default: Linear) */
  provider?: WorkItemProvider
  searchQuery: string
  setSearchQuery: (query: string) => void
  issues: LinearIssue[]
  isLoading: boolean
  isRefetching: boolean
  isSearching: boolean
  error: unknown
  onRefresh: () => void
  selectedIndex: number
  setSelectedIndex: (index: number) => void
  onSelectIssue: (issue: LinearIssue, background?: boolean) => void
  onInvestigateIssue?: (issue: LinearIssue, background?: boolean) => void
  onBulkInvestigateIssues?: (issues: LinearIssue[]) => void | Promise<void>
  onPreviewIssue?: (issue: LinearIssue) => void
  creatingFromId: string | null
  isBulkInvestigating?: boolean
  searchInputRef: React.RefObject<HTMLInputElement | null>
  getContextMatches?: GetContextLinkMatches
  /** More items can be loaded (pagination) */
  hasMore?: boolean
  isLoadingMore?: boolean
  onLoadMore?: () => void
}

const getLinearKey = (issue: LinearIssue) => issue.id

/** Duplicate-guard ref of an item; Plane items have none */
function contextLinkRef(
  provider: WorkItemProvider,
  issue: LinearIssue
): ContextLinkRef | null {
  if (provider === 'linear') return { type: 'linear', id: issue.identifier }
  if (
    provider === 'orbit' &&
    'instanceUrl' in issue &&
    'workspaceId' in issue
  ) {
    return {
      type: 'orbit',
      id: orbitTaskLinkKey({
        instanceUrl: String(issue.instanceUrl),
        workspaceId: String(issue.workspaceId),
        taskId: issue.id,
      }),
    }
  }
  return null
}

export function LinearIssuesTab({
  provider = 'linear',
  searchQuery,
  setSearchQuery,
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
  creatingFromId,
  isBulkInvestigating = false,
  searchInputRef,
  getContextMatches,
  hasMore = false,
  isLoadingMore = false,
  onLoadMore,
}: LinearIssuesTabProps) {
  const { label, noun, isAuthError, AuthError } = WORK_ITEM_PROVIDERS[provider]
  const multi = useMultiSelect(issues, getLinearKey, selectedIndex)
  const matchesById = useMemo(() => {
    const matches = new Map<string, ReturnType<GetContextLinkMatches>>()
    if (!getContextMatches) return matches
    for (const issue of issues) {
      const ref = contextLinkRef(provider, issue)
      if (ref) matches.set(issue.id, getContextMatches(ref))
    }
    return matches
  }, [issues, getContextMatches, provider])
  const errorMessage =
    error instanceof Error ? error.message : String(error ?? '')

  const handleBulkInvestigate = useCallback(async () => {
    if (!onBulkInvestigateIssues || multi.selectedItems.length < 1) return
    await onBulkInvestigateIssues(multi.selectedItems)
    multi.clear()
  }, [onBulkInvestigateIssues, multi])

  return (
    <div className="flex flex-col flex-1 min-h-0" onKeyDown={multi.onKeyDown}>
      <ListToolbar
        searchInputRef={searchInputRef}
        searchQuery={searchQuery}
        setSearchQuery={setSearchQuery}
        placeholder={`Search ${noun} by identifier, title, or description...`}
        onRefresh={onRefresh}
        isRefreshing={isRefetching}
        refreshLabel={`Refresh ${noun}`}
      >
        {!isLoading && error == null && issues.length > 0 && (
          <SelectAllControl
            id={`select-all-${provider}`}
            allChecked={multi.allVisibleChecked}
            someChecked={multi.someVisibleChecked}
            onToggleAll={multi.toggleAllVisible}
            ariaLabel={`Select all visible ${label} ${noun}`}
            showSeparator={false}
          />
        )}
      </ListToolbar>

      <ScrollArea className="flex-1">
        {isLoading && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Loading {noun}...
            </span>
          </div>
        )}

        {error != null &&
          (isAuthError(error) ? (
            <AuthError />
          ) : (
            <div className="flex flex-col items-center justify-center py-8 px-4 text-center">
              <AlertCircle className="h-5 w-5 text-destructive mb-2" />
              <span className="text-sm text-muted-foreground">
                {errorMessage || `Failed to load ${noun}`}
              </span>
            </div>
          ))}

        {!isLoading && error == null && issues.length === 0 && !isSearching && (
          <div className="flex items-center justify-center py-8">
            <span className="text-sm text-muted-foreground">
              {searchQuery
                ? `No ${noun} match your search`
                : `No active ${noun} found`}
            </span>
          </div>
        )}

        {!isLoading && error == null && issues.length === 0 && isSearching && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Searching {label}...
            </span>
          </div>
        )}

        {!isLoading && error == null && issues.length > 0 && (
          <div className="px-2 py-1">
            {issues.map((issue, index) => (
              <LinearIssueItem
                key={issue.id}
                issue={issue}
                index={index}
                isSelected={index === selectedIndex}
                isCreating={creatingFromId === issue.id}
                contextMatches={matchesById.get(issue.id)}
                isChecked={multi.isChecked(issue.id)}
                onCheckedChange={checked => multi.toggle(issue.id, checked)}
                onMouseEnter={() => setSelectedIndex(index)}
                onClick={bg => onSelectIssue(issue, bg)}
                providerLabel={label}
                onInvestigate={
                  onInvestigateIssue
                    ? bg => onInvestigateIssue(issue, bg)
                    : undefined
                }
                onPreview={
                  onPreviewIssue ? () => onPreviewIssue(issue) : undefined
                }
              />
            ))}
            {isSearching && (
              <div className="flex items-center justify-center py-2">
                <Loader2 className="h-3 w-3 animate-spin text-muted-foreground" />
                <span className="ml-1.5 text-xs text-muted-foreground">
                  Searching {label} for more results...
                </span>
              </div>
            )}
          </div>
        )}

        {!isLoading && error == null && onLoadMore && hasMore && (
          <div className="px-2 pb-1">
            <button
              type="button"
              onClick={onLoadMore}
              disabled={isLoadingMore}
              className="flex h-8 w-full items-center justify-center gap-2 rounded-md px-3 text-xs text-muted-foreground hover:bg-accent hover:text-accent-foreground disabled:opacity-50"
            >
              {isLoadingMore && (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              )}
              Load more {noun}
            </button>
          </div>
        )}
      </ScrollArea>

      {multi.showBulkBar && onBulkInvestigateIssues && (
        <BulkInvestigateBar
          count={multi.checkedCount}
          isLoading={isBulkInvestigating}
          noun={multi.checkedCount === 1 ? noun.replace(/s$/, '') : noun}
          onClear={multi.clear}
          onInvestigate={() => void handleBulkInvestigate()}
        />
      )}
    </div>
  )
}
