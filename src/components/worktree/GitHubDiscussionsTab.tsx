import {
  AlertCircle,
  CheckCircle2,
  Loader2,
  MessagesSquare,
} from '@/components/icons/reicon'
import { isGhAuthError } from '@/services/github'
import { ForgeCliAuthError } from '@/components/shared/ForgeCliAuthError'
import { ScrollArea } from '@/components/ui/scroll-area'
import { cn } from '@/lib/utils'
import {
  ContextLinkBadge,
  type GetContextLinkMatches,
} from './ContextLinkBadge'
import {
  AuthorAvatar,
  ListToolbar,
  OpenAllToggle,
  RowAge,
  RowNumber,
  compactRowClass,
  ROW_TYPE_ICON,
  githubAvatarUrl,
} from './compact-list'
import { useIsBackgroundClick } from './background-click'
import type { GitHubDiscussion } from '@/types/github'

interface GitHubDiscussionsTabProps {
  searchQuery: string
  setSearchQuery: (query: string) => void
  includeClosed: boolean
  setIncludeClosed: (include: boolean) => void
  discussions: GitHubDiscussion[]
  isLoading: boolean
  isRefetching: boolean
  isSearching: boolean
  error: Error | null
  onRefresh: () => void
  hasMore: boolean
  isLoadingMore: boolean
  onLoadMore: () => void
  selectedIndex: number
  setSelectedIndex: (index: number) => void
  onSelectDiscussion: (
    discussion: GitHubDiscussion,
    background?: boolean
  ) => void
  creatingFromNumber: number | null
  searchInputRef: React.RefObject<HTMLInputElement | null>
  onLogin: () => void
  isGhInstalled: boolean
  getContextMatches?: GetContextLinkMatches
}

export function GitHubDiscussionsTab({
  searchQuery,
  setSearchQuery,
  includeClosed,
  setIncludeClosed,
  discussions,
  isLoading,
  isRefetching,
  isSearching,
  error,
  onRefresh,
  hasMore,
  isLoadingMore,
  onLoadMore,
  selectedIndex,
  setSelectedIndex,
  onSelectDiscussion,
  creatingFromNumber,
  searchInputRef,
  onLogin,
  isGhInstalled,
  getContextMatches,
}: GitHubDiscussionsTabProps) {
  return (
    <div className="flex flex-col flex-1 min-h-0">
      <ListToolbar
        searchInputRef={searchInputRef}
        searchQuery={searchQuery}
        setSearchQuery={setSearchQuery}
        placeholder="Search by #number, title, category..."
        onRefresh={onRefresh}
        isRefreshing={isRefetching}
        refreshLabel="Refresh discussions"
      >
        <OpenAllToggle
          includeClosed={includeClosed}
          setIncludeClosed={setIncludeClosed}
          ariaLabel="Discussion state"
          allTitle="Include closed discussions"
        />
      </ListToolbar>

      <ScrollArea className="flex-1">
        {isLoading && (
          <div className="flex items-center justify-center py-8 text-sm text-muted-foreground">
            <Loader2 className="h-5 w-5 mr-2 animate-spin" /> Loading
            discussions...
          </div>
        )}

        {error &&
          (isGhAuthError(error) ? (
            <ForgeCliAuthError
              provider="github"
              onLogin={onLogin}
              isCliInstalled={isGhInstalled}
            />
          ) : (
            <div className="flex flex-col items-center justify-center py-8 px-4 text-center">
              <AlertCircle className="h-5 w-5 text-destructive mb-2" />
              <span className="text-sm text-muted-foreground">
                {error.message || 'Failed to load discussions'}
              </span>
            </div>
          ))}

        {!isLoading && !error && discussions.length === 0 && (
          <div className="flex items-center justify-center py-8 text-sm text-muted-foreground">
            {isSearching ? (
              <>
                <Loader2 className="h-4 w-4 mr-2 animate-spin" /> Searching
                GitHub...
              </>
            ) : searchQuery ? (
              'No discussions match your search'
            ) : (
              'No open discussions found'
            )}
          </div>
        )}

        {!isLoading && !error && discussions.length > 0 && (
          <div className="px-2 py-1">
            {discussions.map((discussion, index) => {
              const isCreating = creatingFromNumber === discussion.number
              return (
                <DiscussionItem
                  key={discussion.number}
                  discussion={discussion}
                  index={index}
                  isSelected={index === selectedIndex}
                  isCreating={isCreating}
                  contextMatches={getContextMatches?.({
                    type: 'discussion',
                    id: discussion.number,
                  })}
                  onMouseEnter={() => setSelectedIndex(index)}
                  onClick={background =>
                    onSelectDiscussion(discussion, background)
                  }
                />
              )
            })}
            {hasMore && (
              <button
                type="button"
                onClick={onLoadMore}
                disabled={isLoadingMore}
                className="flex h-8 w-full items-center justify-center gap-2 rounded-md px-3 text-xs text-muted-foreground hover:bg-accent hover:text-accent-foreground disabled:opacity-50"
              >
                {isLoadingMore && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                )}
                Load more discussions
              </button>
            )}
          </div>
        )}
      </ScrollArea>
    </div>
  )
}

export function DiscussionItem({
  discussion,
  index,
  isSelected,
  isCreating,
  contextMatches,
  onMouseEnter,
  onClick,
}: {
  discussion: GitHubDiscussion
  index: number
  isSelected: boolean
  isCreating: boolean
  contextMatches?: ReturnType<GetContextLinkMatches>
  onMouseEnter: () => void
  onClick: (background: boolean) => void
}) {
  const isBackgroundClick = useIsBackgroundClick()
  const login = discussion.author?.login
  return (
    // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- pointer mirror of useNewWorktreeKeyboard arrow/Enter list navigation
    <div
      data-item-index={index}
      onMouseEnter={onMouseEnter}
      onClick={e => !isCreating && onClick(isBackgroundClick(e))}
      className={compactRowClass(isSelected, false, isCreating)}
    >
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <MessagesSquare
          className={cn(
            ROW_TYPE_ICON,
            discussion.closed ? 'text-merged' : 'text-success'
          )}
        />
      )}
      <RowNumber>#{discussion.number}</RowNumber>
      {login && <AuthorAvatar login={login} src={githubAvatarUrl(login)} />}
      <span className="min-w-0 truncate font-medium" title={discussion.title}>
        {discussion.title}
      </span>
      {discussion.category && (
        <span className="hidden shrink-0 rounded-full border border-border px-1.5 text-2xs leading-4 text-muted-foreground sm:inline">
          {discussion.category.name}
        </span>
      )}
      {discussion.isAnswered && (
        <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-success/20 bg-success/10 px-1.5 text-2xs font-medium leading-4 text-success">
          <CheckCircle2 className="size-3" />
          Answered
        </span>
      )}
      <span className="flex-1" />
      <ContextLinkBadge matches={contextMatches} />
      <span
        className="hidden w-10 shrink-0 items-center justify-end gap-0.5 text-xs tabular-nums text-muted-foreground sm:flex"
        title={`${discussion.commentCount} ${discussion.commentCount === 1 ? 'comment' : 'comments'}`}
      >
        <MessagesSquare className="size-3" />
        {discussion.commentCount}
      </span>
      <RowAge date={discussion.createdAt} />
    </div>
  )
}
