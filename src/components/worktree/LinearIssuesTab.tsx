import { useCallback, useMemo } from 'react'
import { Loader2, AlertCircle } from '@/components/icons/reicon'
import {
  WORK_ITEM_PROVIDERS,
  type WorkItemProvider,
} from './work-item-providers'
import { ScrollArea } from '@/components/ui/scroll-area'
import { LinearIssueItem } from './LinearIssueItem'
import type { GetContextLinkMatches } from './ContextLinkBadge'
import { BulkInvestigateBar } from './BulkInvestigateBar'
import { SelectAllControl } from './ItemSelectCheckbox'
import { useMultiSelect } from './hooks/useMultiSelect'
import { ListToolbar } from './compact-list'
import type { LinearIssue } from '@/types/linear'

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
}

const getLinearKey = (issue: LinearIssue) => issue.id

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
}: LinearIssuesTabProps) {
  const { label, noun, isAuthError, AuthError } = WORK_ITEM_PROVIDERS[provider]
  const multi = useMultiSelect(issues, getLinearKey, selectedIndex)
  const matchesById = useMemo(
    () =>
      new Map(
        getContextMatches && provider === 'linear'
          ? issues.map(
              issue =>
                [
                  issue.id,
                  getContextMatches({ type: 'linear', id: issue.identifier }),
                ] as const
            )
          : []
      ),
    [issues, getContextMatches, provider]
  )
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
