import { Loader2, AlertCircle } from '@/components/icons/reicon'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  worktreeBranchCheckoutRef,
  type RemoteBranch,
} from '@/lib/remote-worktree-sources'
import { BranchItem } from './NewWorktreeItems'
import { ListToolbar } from './compact-list'

export interface BranchesTabProps {
  searchQuery: string
  setSearchQuery: (query: string) => void
  branches: RemoteBranch[]
  remoteCount: number
  isLoading: boolean
  isRefetching: boolean
  error: Error | null
  onRefresh: () => void
  selectedIndex: number
  setSelectedIndex: (index: number) => void
  onSelectBranch: (branchName: string, background?: boolean) => void
  creatingFromBranch: string | null
  searchInputRef: React.RefObject<HTMLInputElement | null>
}

export function BranchesTab({
  searchQuery,
  setSearchQuery,
  branches,
  remoteCount,
  isLoading,
  isRefetching,
  error,
  onRefresh,
  selectedIndex,
  setSelectedIndex,
  onSelectBranch,
  creatingFromBranch,
  searchInputRef,
}: BranchesTabProps) {
  return (
    <div className="flex flex-col flex-1 min-h-0">
      <ListToolbar
        searchInputRef={searchInputRef}
        searchQuery={searchQuery}
        setSearchQuery={setSearchQuery}
        placeholder="Search branches..."
        onRefresh={onRefresh}
        isRefreshing={isRefetching}
        refreshLabel="Refresh branches"
      />

      {/* Branch list */}
      <ScrollArea className="flex-1">
        {isLoading && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Loading branches...
            </span>
          </div>
        )}

        {error && (
          <div className="flex flex-col items-center justify-center py-8 px-4 text-center">
            <AlertCircle className="h-5 w-5 text-destructive mb-2" />
            <span className="text-sm text-muted-foreground">
              {error.message || 'Failed to load branches'}
            </span>
          </div>
        )}

        {!isLoading && !error && branches.length === 0 && (
          <div className="flex items-center justify-center py-8">
            <span className="text-sm text-muted-foreground">
              {searchQuery
                ? 'No branches match your search'
                : 'No branches found'}
            </span>
          </div>
        )}

        {!isLoading && !error && branches.length > 0 && (
          <div className="px-2 py-1">
            {branches.map((branch, index) => {
              const checkoutRef = worktreeBranchCheckoutRef(branch, remoteCount)
              return (
                <BranchItem
                  key={branch.qualified || branch.name}
                  branch={branch.name}
                  remote={remoteCount > 1 ? branch.remote : undefined}
                  index={index}
                  isSelected={index === selectedIndex}
                  isCreating={creatingFromBranch === checkoutRef}
                  onMouseEnter={() => setSelectedIndex(index)}
                  onClick={bg => onSelectBranch(checkoutRef, bg)}
                />
              )
            })}
          </div>
        )}
      </ScrollArea>
    </div>
  )
}
