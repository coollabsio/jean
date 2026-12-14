import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { toast } from 'sonner'
import {
  ArrowUpDown,
  ChevronUp,
  Eye,
  EyeOff,
  Folder,
  FolderGit2,
  Home,
  Loader2,
  Search,
} from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { invokeForOptionalServer } from '@/lib/transport'
import { cn } from '@/lib/utils'
import type { BrowseDirectoryResult } from '@/types/projects'
import {
  FOLDER_SORT_LABELS,
  visibleFolderEntries,
  type FolderSort,
} from './folder-entries'

interface FolderPickerProps {
  /** Server whose filesystem is browsed; `undefined` means the active transport. */
  serverId: string | undefined
  /** Folder to open first; the server home folder when empty. */
  initialPath?: string
  /** Called with the open folder after each load. Must be stable (a state setter). */
  onPathChange: (path: string) => void
  className?: string
}

/**
 * Inline server folder browser: path bar, name filter, sort menu and folder
 * list. A click on a folder opens it; the open folder is the selection.
 */
export function FolderPicker({
  serverId,
  initialPath,
  onPathChange,
  className,
}: FolderPickerProps) {
  const [result, setResult] = useState<BrowseDirectoryResult | null>(null)
  const [pathInput, setPathInput] = useState('')
  const [query, setQuery] = useState('')
  const [sort, setSort] = useState<FolderSort>('repos')
  const [showHidden, setShowHidden] = useState(false)
  const [isLoading, setIsLoading] = useState(false)
  const requestIdRef = useRef(0)

  const loadDirectory = useCallback(
    async (path?: string) => {
      const requestId = ++requestIdRef.current
      setIsLoading(true)
      try {
        const next = await invokeForOptionalServer<BrowseDirectoryResult>(
          serverId,
          'browse_directory',
          { path }
        )
        if (requestId !== requestIdRef.current) return
        setResult(next)
        setPathInput(next.current_path)
        setQuery('')
        onPathChange(next.current_path)
      } catch (error) {
        if (requestId !== requestIdRef.current) return
        const message =
          typeof error === 'string'
            ? error
            : error instanceof Error
              ? error.message
              : 'Unknown error occurred'
        toast.error('Failed to browse directory', { description: message })
      } finally {
        if (requestId === requestIdRef.current) setIsLoading(false)
      }
    },
    [onPathChange, serverId]
  )

  useEffect(() => {
    void loadDirectory(initialPath || undefined)
  }, [initialPath, loadDirectory])

  const rows = useMemo(
    () =>
      visibleFolderEntries(result?.entries ?? [], { query, sort, showHidden }),
    [query, result?.entries, showHidden, sort]
  )

  return (
    <div className={cn('flex min-h-64 flex-1 flex-col gap-2', className)}>
      <div className="flex items-center gap-2">
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="h-9 w-9 shrink-0"
          title="Parent folder"
          aria-label="Parent folder"
          disabled={!result?.parent_path || isLoading}
          onClick={() => void loadDirectory(result?.parent_path)}
        >
          <ChevronUp className="h-4 w-4" />
        </Button>
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="h-9 w-9 shrink-0"
          title="Home folder"
          aria-label="Home folder"
          disabled={isLoading}
          onClick={() => void loadDirectory()}
        >
          <Home className="h-4 w-4" />
        </Button>
        <Input
          aria-label="Current path"
          className="min-w-0 font-mono text-sm"
          value={pathInput}
          onChange={e => setPathInput(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Enter') {
              e.preventDefault()
              void loadDirectory(pathInput.trim() || undefined)
            }
          }}
        />
      </div>

      <div className="flex items-center gap-2">
        <div className="relative min-w-0 flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            aria-label="Filter folders"
            placeholder="Filter folders…"
            className="pl-8"
            value={query}
            onChange={e => setQuery(e.target.value)}
            onKeyDown={e => {
              const first = rows[0]
              if (e.key === 'Enter' && first) {
                e.preventDefault()
                void loadDirectory(first.path)
              }
            }}
          />
        </div>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="outline"
              className="h-9 shrink-0 gap-1.5"
              aria-label="Sort folders"
            >
              <ArrowUpDown className="h-4 w-4" />
              <span className="hidden sm:inline">
                {sort === 'repos' ? 'Repos first' : FOLDER_SORT_LABELS[sort]}
              </span>
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuLabel>Sort</DropdownMenuLabel>
            <DropdownMenuRadioGroup
              value={sort}
              onValueChange={value => setSort(value as FolderSort)}
            >
              {(Object.keys(FOLDER_SORT_LABELS) as FolderSort[]).map(key => (
                <DropdownMenuRadioItem key={key} value={key}>
                  {FOLDER_SORT_LABELS[key]}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
            <DropdownMenuSeparator />
            <DropdownMenuCheckboxItem
              checked={showHidden}
              onCheckedChange={checked => setShowHidden(checked === true)}
              onSelect={e => e.preventDefault()}
            >
              <Eye className="h-4 w-4" />
              Show hidden folders
            </DropdownMenuCheckboxItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      <div
        className="min-h-40 flex-1 overflow-y-auto rounded-lg border p-1"
        aria-label="Folders"
      >
        {isLoading && !result ? (
          <div className="flex items-center justify-center py-12 text-sm text-muted-foreground">
            <Loader2 className="mr-2 h-4 w-4 animate-spin" />
            Loading folders...
          </div>
        ) : rows.length > 0 ? (
          rows.map(entry => (
            <button
              key={entry.path}
              type="button"
              onClick={() => void loadDirectory(entry.path)}
              className="flex w-full items-center gap-3 rounded-md px-3 py-1.5 text-left text-sm transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
            >
              <span className="text-muted-foreground">
                {entry.is_git_repo ? (
                  <FolderGit2 className="h-4 w-4" />
                ) : (
                  <Folder className="h-4 w-4" />
                )}
              </span>
              <span className="min-w-0 flex-1 truncate">{entry.name}</span>
              {entry.is_git_repo && (
                <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">
                  git
                </span>
              )}
            </button>
          ))
        ) : (
          <div className="flex flex-col items-center justify-center gap-2 py-12 text-sm text-muted-foreground">
            <EyeOff className="h-4 w-4" />
            <span>
              {query.trim()
                ? `No folders match “${query.trim()}”.`
                : 'No folders to show.'}
            </span>
          </div>
        )}
      </div>
    </div>
  )
}
