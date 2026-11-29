import {
  Search,
  Loader2,
  RefreshCw,
  AlertCircle,
  X,
  Eye,
  RotateCw,
} from '@/components/icons/reicon'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Input } from '@/components/ui/input'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import {
  WORK_ITEM_PROVIDERS,
  type WorkItemProvider,
} from '@/components/worktree/work-item-providers'
import { LinearIssueItem } from '@/components/worktree/LinearIssueItem'
import type { LinearIssue, LoadedLinearIssueContext } from '@/types/linear'
import type { ContextLinkLookup } from '@/hooks/useContextLinkUsage'

interface LinearItemsTabProps {
  /** Issue tracker of the items (default: Linear) */
  provider?: WorkItemProvider
  searchQuery: string
  setSearchQuery: (q: string) => void
  searchInputRef: React.RefObject<HTMLInputElement | null>
  // Loaded contexts
  loadedContexts: LoadedLinearIssueContext[]
  isLoadingContexts: boolean
  hasLoadedContexts: boolean
  loadingLinearIds: Set<string>
  removingLinearIds: Set<string>
  onViewLoaded: (ctx: LoadedLinearIssueContext) => void
  onRemoveLoaded: (identifier: string) => void
  onRefreshLoaded: (issueId: string, identifier: string) => void
  // Available issues
  filteredIssues: LinearIssue[]
  isLoading: boolean
  isRefetching: boolean
  isSearching: boolean
  error: unknown
  onRefresh: () => void
  selectedIndex: number
  setSelectedIndex: (i: number) => void
  onSelectIssue: (issue: LinearIssue) => void
  /** Marks items that other worktrees/sessions already use */
  contextLinks?: ContextLinkLookup
}

export function LinearItemsTab({
  provider = 'linear',
  searchQuery,
  setSearchQuery,
  searchInputRef,
  loadedContexts,
  isLoadingContexts,
  hasLoadedContexts,
  loadingLinearIds,
  removingLinearIds,
  onViewLoaded,
  onRemoveLoaded,
  onRefreshLoaded,
  filteredIssues,
  isLoading,
  isRefetching,
  isSearching,
  error,
  onRefresh,
  selectedIndex,
  setSelectedIndex,
  onSelectIssue,
  contextLinks,
}: LinearItemsTabProps) {
  const { label, noun, title, isAuthError, AuthError } =
    WORK_ITEM_PROVIDERS[provider]
  const errorMessage =
    error instanceof Error ? error.message : String(error ?? '')

  return (
    <div className="flex flex-col flex-1 min-h-0">
      {/* Loaded items section */}
      {isLoadingContexts ? (
        <div className="px-4 py-3 border-b border-border">
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading...
          </div>
        </div>
      ) : hasLoadedContexts ? (
        <div className="border-b border-border">
          <div className="px-4 py-2 text-xs font-medium text-muted-foreground bg-muted/30">
            Loaded {title}
          </div>
          <div className="max-h-[150px] overflow-y-auto">
            {loadedContexts.map(ctx => (
              <div
                key={ctx.identifier}
                className="flex items-center gap-2 px-4 py-1.5 hover:bg-accent group"
              >
                <div className="flex-1 min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="text-xs text-muted-foreground font-mono">
                      {ctx.identifier}
                    </span>
                    <span className="text-sm truncate">{ctx.title}</span>
                    {ctx.commentCount > 0 && (
                      <span className="text-xs text-muted-foreground">
                        ({ctx.commentCount} comments)
                      </span>
                    )}
                  </div>
                </div>
                <div className="flex items-center gap-1 opacity-0 group-hover:opacity-100 transition-opacity">
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <button
                        type="button"
                        onClick={() => onViewLoaded(ctx)}
                        aria-label={`View context for ${ctx.identifier}`}
                        className="p-1 rounded hover:bg-accent-foreground/10"
                      >
                        <Eye className="h-3.5 w-3.5 text-muted-foreground" />
                      </button>
                    </TooltipTrigger>
                    <TooltipContent>View context</TooltipContent>
                  </Tooltip>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <button
                        type="button"
                        onClick={() =>
                          onRefreshLoaded(ctx.identifier, ctx.identifier)
                        }
                        disabled={loadingLinearIds.has(ctx.identifier)}
                        aria-label={`Refresh ${ctx.identifier}`}
                        className="p-1 rounded hover:bg-accent-foreground/10 disabled:opacity-50"
                      >
                        {loadingLinearIds.has(ctx.identifier) ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />
                        ) : (
                          <RotateCw className="h-3.5 w-3.5 text-muted-foreground" />
                        )}
                      </button>
                    </TooltipTrigger>
                    <TooltipContent>Refresh</TooltipContent>
                  </Tooltip>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <button
                        type="button"
                        onClick={() => onRemoveLoaded(ctx.identifier)}
                        disabled={removingLinearIds.has(ctx.identifier)}
                        aria-label={`Remove ${ctx.identifier}`}
                        className="p-1 rounded hover:bg-destructive/10 disabled:opacity-50"
                      >
                        {removingLinearIds.has(ctx.identifier) ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />
                        ) : (
                          <X className="h-3.5 w-3.5 text-muted-foreground" />
                        )}
                      </button>
                    </TooltipTrigger>
                    <TooltipContent>Remove</TooltipContent>
                  </Tooltip>
                </div>
              </div>
            ))}
          </div>
        </div>
      ) : null}

      {/* Search section */}
      <div className="p-3 space-y-2 border-b border-border">
        <div className="flex gap-2">
          <div className="relative flex-1">
            <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
            <Input
              ref={searchInputRef}
              type="text"
              placeholder={`Search ${noun} by identifier, title, or description...`}
              aria-label={`Search ${label} ${noun}`}
              value={searchQuery}
              onChange={e => setSearchQuery(e.target.value)}
              className="pl-9 h-8 text-base md:text-sm"
            />
          </div>
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                onClick={onRefresh}
                disabled={isRefetching}
                aria-label={`Refresh ${noun}`}
                className={cn(
                  'flex items-center justify-center h-8 w-8 rounded-md border border-border',
                  'hover:bg-accent focus:outline-none focus:ring-2 focus:ring-ring',
                  'transition-colors',
                  isRefetching && 'opacity-50 cursor-not-allowed'
                )}
              >
                <RefreshCw
                  className={cn(
                    'h-4 w-4 text-muted-foreground',
                    isRefetching && 'animate-spin'
                  )}
                />
              </button>
            </TooltipTrigger>
            <TooltipContent>Refresh {noun}</TooltipContent>
          </Tooltip>
        </div>
      </div>

      {/* Issues list */}
      <ScrollArea className="flex-1 min-h-0">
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

        {!isLoading &&
          error == null &&
          filteredIssues.length === 0 &&
          !isSearching && (
            <div className="flex items-center justify-center py-8">
              <span className="text-sm text-muted-foreground">
                {searchQuery
                  ? `No ${noun} match your search`
                  : hasLoadedContexts
                    ? `All active ${noun} already loaded`
                    : `No active ${noun} found`}
              </span>
            </div>
          )}

        {!isLoading &&
          error == null &&
          filteredIssues.length === 0 &&
          isSearching && (
            <div className="flex items-center justify-center py-8">
              <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
              <span className="ml-2 text-sm text-muted-foreground">
                Searching {label}...
              </span>
            </div>
          )}

        {!isLoading && error == null && filteredIssues.length > 0 && (
          <div className="px-2 py-1">
            {filteredIssues.map((issue, index) => (
              <LinearIssueItem
                key={issue.id}
                issue={issue}
                index={index}
                isSelected={index === selectedIndex}
                isCreating={loadingLinearIds.has(issue.identifier)}
                providerLabel={label}
                contextMatches={
                  provider === 'linear'
                    ? contextLinks?.getMatches({
                        type: 'linear',
                        id: issue.identifier,
                      })
                    : undefined
                }
                currentWorktreeId={contextLinks?.currentWorktreeId}
                onMouseEnter={() => setSelectedIndex(index)}
                onClick={() => onSelectIssue(issue)}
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
    </div>
  )
}
