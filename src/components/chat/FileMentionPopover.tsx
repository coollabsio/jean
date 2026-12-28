import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { FileIcon, FolderIcon } from '@/components/icons/reicon'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { Kbd, KbdGroup } from '@/components/ui/kbd'
import { Popover, PopoverContent, PopoverAnchor } from '@/components/ui/popover'
import {
  useWorktreeFiles,
  fileQueryKeys,
  type FileListOwner,
} from '@/services/files'
import type { WorktreeFile, PendingFile } from '@/types/chat'
import { useProjects } from '@/services/projects'
import { isFolder } from '@/types/projects'
import { cn } from '@/lib/utils'
import { generateId } from '@/lib/uuid'
import { getExtensionColor } from '@/lib/file-colors'
import { fuzzySearchFiles } from '@/lib/fuzzy-search'
import { getBackendIcon, getBackendLabel } from '@/components/ui/backend-label'
import { usePreferences } from '@/services/preferences'
import type { CliBackend, CustomCliProfile } from '@/types/preferences'
import { BOTTOM_UP_LIST_CLASS } from './mention-list'
import {
  matchModelMentions,
  modelsRankFirst,
  type ModelMention,
} from './model-mention'
import { useBackendModelSections } from './toolbar/useBackendModelSections'

export interface FileMentionPopoverHandle {
  moveUp: () => void
  moveDown: () => void
  selectCurrent: () => void
  selectPreviousScope: () => void
  selectNextScope: () => void
}

interface FileMentionPopoverProps {
  /** Worktree path for file listing */
  worktreePath: string | null
  /** Id of the worktree that owns `worktreePath` */
  worktreeId: string | null
  /** Current project ID, used to show linked projects as selectable scopes */
  currentProjectId?: string | null
  /** Whether the popover is open */
  open: boolean
  /** Callback when popover should close */
  onOpenChange: (open: boolean) => void
  /** Callback when a file is selected */
  onSelectFile: (file: PendingFile) => void
  /** Callback when a model to delegate to is selected */
  onSelectModel: (model: string) => void
  /** Backends whose models can be mentioned */
  installedBackends?: CliBackend[]
  /** Current search query (text after @) */
  searchQuery: string
  /** Position for the anchor (relative to textarea container) */
  anchorPosition: { top: number; left: number } | null
  /** Width of the container (textarea) for popover sizing */
  containerWidth?: number
  /** Ref to expose navigation methods to parent */
  handleRef?: React.RefObject<FileMentionPopoverHandle | null>
}

interface FileMentionScope {
  id: string
  name: string
  rootPath: string
  owner: FileListOwner
  isCurrent: boolean
}

const NO_BACKENDS: CliBackend[] = []
const NO_PROFILES: CustomCliProfile[] = []

export function FileMentionPopover({
  worktreePath,
  worktreeId,
  currentProjectId,
  open,
  onOpenChange,
  onSelectFile,
  onSelectModel,
  installedBackends = NO_BACKENDS,
  searchQuery,
  anchorPosition,
  containerWidth,
  handleRef,
}: FileMentionPopoverProps) {
  const queryClient = useQueryClient()
  const { data: projects = [] } = useProjects()
  const [selectedRootPath, setSelectedRootPath] = useState<string | null>(
    worktreePath
  )
  const listRef = useRef<HTMLDivElement>(null)
  const scopeListRef = useRef<HTMLDivElement>(null)
  // File row index only. Project scopes live outside the command list so
  // 3+ linked projects never push file results out of view.
  const [selectedIndex, setSelectedIndex] = useState(0)

  const currentProject = useMemo(
    () => projects.find(p => p.id === currentProjectId) ?? null,
    [projects, currentProjectId]
  )

  const scopes = useMemo<FileMentionScope[]>(() => {
    const currentScopes: FileMentionScope[] = worktreePath
      ? [
          {
            id: currentProject?.id ?? 'current',
            name: currentProject?.name ?? 'Current worktree',
            rootPath: worktreePath,
            owner: { worktreeId: worktreeId ?? undefined },
            isCurrent: true,
          },
        ]
      : []

    const linkedIds = new Set(currentProject?.linked_project_ids ?? [])
    const linkedScopes = projects.flatMap(p =>
      linkedIds.has(p.id) && !isFolder(p) && p.path
        ? [
            {
              id: p.id,
              name: p.name,
              rootPath: p.path,
              owner: { projectId: p.id },
              isCurrent: false,
            },
          ]
        : []
    )

    return [...currentScopes, ...linkedScopes]
  }, [currentProject, projects, worktreePath, worktreeId])

  const selectedScope = useMemo(
    () => scopes.find(scope => scope.rootPath === selectedRootPath) ?? null,
    [scopes, selectedRootPath]
  )
  // Loads only while open. The list is always stale, so each open reloads it
  // and newly added files appear.
  const { data: files = [] } = useWorktreeFiles(
    selectedRootPath,
    selectedScope?.owner ?? {},
    { enabled: open }
  )

  const selectedScopeIndex = useMemo(
    () => scopes.findIndex(scope => scope.rootPath === selectedRootPath),
    [scopes, selectedRootPath]
  )

  // On open, reset scope (adjusted during render so the stale scope never
  // paints).
  const [resetDeps, setResetDeps] = useState({ open, worktreePath })
  if (resetDeps.open !== open || resetDeps.worktreePath !== worktreePath) {
    setResetDeps({ open, worktreePath })
    if (open) {
      setSelectedRootPath(worktreePath)
      setSelectedIndex(0)
    }
  }
  // Filter files based on search query (fuzzy match)
  const filteredFiles = useMemo(
    () => fuzzySearchFiles(files, searchQuery, 15),
    [files, searchQuery]
  )

  const { data: preferences } = usePreferences()
  // A mention reaches the lead as a Jean MCP delegation, so no MCP, no models.
  const mentionBackends =
    open && preferences?.jean_mcp_enabled ? installedBackends : NO_BACKENDS
  const modelSections = useBackendModelSections({
    selectedBackend: mentionBackends[0] ?? 'claude',
    selectedProvider: null,
    selectedModel: '',
    installedBackends: mentionBackends,
    customCliProfiles: preferences?.custom_cli_profiles ?? NO_PROFILES,
  })
  const filteredModels = useMemo(
    () =>
      mentionBackends.length > 0
        ? matchModelMentions(modelSections, searchQuery)
        : [],
    [mentionBackends, modelSections, searchQuery]
  )
  const modelsFirst = modelsRankFirst(filteredFiles, searchQuery)
  // Row index of the first item of each group
  const fileOffset = modelsFirst ? filteredModels.length : 0
  const modelOffset = modelsFirst ? 0 : filteredFiles.length
  const itemCount = filteredFiles.length + filteredModels.length

  // Clamp selectedIndex to valid range (handles case when filter reduces results)
  const clampedSelectedIndex = Math.min(
    selectedIndex,
    Math.max(0, itemCount - 1)
  )

  const handleScopeSelect = useCallback(
    (scope: FileMentionScope) => {
      setSelectedRootPath(scope.rootPath)
      setSelectedIndex(0)
      queryClient.invalidateQueries({
        queryKey: fileQueryKeys.worktreeFiles(scope.rootPath, scope.owner),
      })
    },
    [queryClient]
  )

  const handleScopeCycle = useCallback(
    (direction: -1 | 1) => {
      if (scopes.length === 0) return

      const currentIndex = selectedScopeIndex >= 0 ? selectedScopeIndex : 0
      const nextIndex =
        (currentIndex + direction + scopes.length) % scopes.length
      const nextScope = scopes[nextIndex]
      if (nextScope) handleScopeSelect(nextScope)
    },
    [handleScopeSelect, scopes, selectedScopeIndex]
  )

  const handleSelect = useCallback(
    (file: WorktreeFile) => {
      const pendingFile: PendingFile = {
        id: generateId(),
        relativePath: file.relative_path,
        extension: file.extension,
        isDirectory: file.is_dir,
        ...(selectedScope && !selectedScope.isCurrent
          ? {
              sourceRootPath: selectedScope.rootPath,
              sourceProjectId: selectedScope.id,
              sourceProjectName: selectedScope.name,
            }
          : {}),
      }
      onSelectFile(pendingFile)
      onOpenChange(false)
    },
    [onSelectFile, onOpenChange, selectedScope]
  )

  const handleModelSelect = useCallback(
    (model: ModelMention) => {
      onSelectModel(model.value)
      onOpenChange(false)
    },
    [onSelectModel, onOpenChange]
  )

  // Expose navigation methods via ref for parent to call
  useImperativeHandle(handleRef, () => {
    return {
      // List renders bottom-up: ArrowUp moves to the next (worse) match.
      moveUp: () => {
        setSelectedIndex(i => Math.min(i + 1, Math.max(0, itemCount - 1)))
      },
      moveDown: () => {
        setSelectedIndex(i => Math.max(i - 1, 0))
      },
      selectCurrent: () => {
        const model = filteredModels[clampedSelectedIndex - modelOffset]
        const file = filteredFiles[clampedSelectedIndex - fileOffset]
        if (model) handleModelSelect(model)
        else if (file) handleSelect(file)
      },
      selectPreviousScope: () => handleScopeCycle(-1),
      selectNextScope: () => handleScopeCycle(1),
    }
  }, [
    filteredFiles,
    filteredModels,
    fileOffset,
    modelOffset,
    itemCount,
    clampedSelectedIndex,
    handleSelect,
    handleModelSelect,
    handleScopeCycle,
  ])

  // Scroll selected item into view
  useEffect(() => {
    const list = listRef.current
    if (!list) return

    const selectedItem = list.querySelector(
      `[data-index="${clampedSelectedIndex}"]`
    )
    selectedItem?.scrollIntoView({ block: 'nearest' })
  }, [clampedSelectedIndex])

  // Scroll selected project scope into view when cycling with keyboard.
  useEffect(() => {
    const scopeList = scopeListRef.current
    if (!open || !scopeList || selectedScopeIndex < 0) return

    const selectedScopeItem = scopeList.querySelector(
      `[data-scope-index="${selectedScopeIndex}"]`
    )
    selectedScopeItem?.scrollIntoView({
      block: 'nearest',
      inline: 'nearest',
    })
  }, [open, selectedScopeIndex])

  if (!open || !anchorPosition) return null

  const modelGroup = filteredModels.length > 0 && (
    <CommandGroup heading="Delegate to a model">
      {filteredModels.map((model, modelIndex) => {
        const index = modelOffset + modelIndex
        const Icon = getBackendIcon(model.backend)
        return (
          <CommandItem
            key={`${model.backend}:${model.value}`}
            data-index={index}
            value={`model:${model.backend}:${model.value}`}
            onSelect={() => handleModelSelect(model)}
            className={cn(
              'flex items-center gap-2 cursor-pointer',
              'data-[selected=true]:bg-transparent data-[selected=true]:text-foreground',
              index === clampedSelectedIndex &&
                '!bg-accent !text-accent-foreground'
            )}
          >
            <Icon className="h-4 w-4 shrink-0" />
            <span className="truncate text-sm">{model.label}</span>
            <span className="ml-auto shrink-0 text-xs text-muted-foreground">
              {getBackendLabel(model.backend)}
            </span>
          </CommandItem>
        )
      })}
    </CommandGroup>
  )

  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverAnchor
        className="-mx-4 md:-mx-6"
        style={{
          position: 'absolute',
          top: anchorPosition.top,
          left: 0,
          right: 0,
          pointerEvents: 'none',
        }}
      />
      <PopoverContent
        className="p-0"
        style={containerWidth ? { width: containerWidth } : undefined}
        align="start"
        collisionPadding={0}
        side="top"
        sideOffset={20}
        onOpenAutoFocus={e => e.preventDefault()}
        onCloseAutoFocus={e => e.preventDefault()}
      >
        <div className="space-y-2 border-b px-3 py-2">
          <div className="flex min-h-5 items-center justify-between gap-3">
            <span className="text-xs font-medium text-muted-foreground">
              {mentionBackends.length > 0
                ? 'Files, or type a model name to delegate'
                : 'File links'}
            </span>
            {scopes.length > 1 && (
              <KbdGroup
                className="gap-0.5"
                aria-label="Use Control Shift Left or Right to switch scope"
              >
                <Kbd>Ctrl</Kbd>
                <Kbd>Shift</Kbd>
                <Kbd>←</Kbd>
                <Kbd>→</Kbd>
              </KbdGroup>
            )}
          </div>

          {scopes.length > 0 && (
            <div className="space-y-1.5">
              <div
                ref={scopeListRef}
                className="flex gap-1.5 overflow-x-auto pb-0.5"
                aria-label="Project scope selector"
              >
                {scopes.map((scope, index) => {
                  const isActiveScope = scope.rootPath === selectedRootPath
                  const label = scope.isCurrent
                    ? `${scope.name} current`
                    : scope.name

                  return (
                    <button
                      key={`${scope.id}:${scope.rootPath}`}
                      type="button"
                      title={scope.name}
                      data-scope-index={index}
                      aria-label={`Search files in ${label}`}
                      aria-pressed={isActiveScope}
                      onClick={() => handleScopeSelect(scope)}
                      className={cn(
                        'flex max-w-[11rem] shrink-0 items-center gap-2 rounded-lg border px-3 py-1.5 text-sm font-medium transition-colors',
                        isActiveScope
                          ? 'border-primary/55 bg-primary/15 text-foreground shadow-sm'
                          : 'border-transparent bg-muted/40 text-muted-foreground hover:bg-muted/70 hover:text-foreground'
                      )}
                    >
                      <FolderIcon className="h-4 w-4 shrink-0" />
                      <span className="truncate">{scope.name}</span>
                    </button>
                  )
                })}
              </div>
            </div>
          )}
        </div>
        <Command shouldFilter={false}>
          <CommandList
            ref={listRef}
            className={cn(
              'min-h-[280px] max-h-[min(360px,60vh)]',
              BOTTOM_UP_LIST_CLASS
            )}
          >
            {itemCount === 0 && (
              <CommandEmpty>
                {scopes.length === 0
                  ? 'No files found'
                  : 'No files found in selected project'}
              </CommandEmpty>
            )}
            {modelsFirst && modelGroup}
            {filteredFiles.length > 0 && (
              <CommandGroup heading="Files">
                {filteredFiles.map((file, fileIndex) => {
                  const index = fileOffset + fileIndex
                  const isSelected = index === clampedSelectedIndex
                  return (
                    <CommandItem
                      key={file.relative_path}
                      data-index={index}
                      value={file.relative_path}
                      onSelect={() => handleSelect(file)}
                      className={cn(
                        'flex items-center gap-2 cursor-pointer',
                        // Override cmdk's internal selection styling - we manage selection ourselves
                        'data-[selected=true]:bg-transparent data-[selected=true]:text-foreground',
                        isSelected && '!bg-accent !text-accent-foreground'
                      )}
                    >
                      {file.is_dir ? (
                        <FolderIcon className="h-4 w-4 shrink-0 text-muted-foreground/80" />
                      ) : (
                        <FileIcon
                          className={cn(
                            'h-4 w-4 shrink-0',
                            getExtensionColor(file.extension)
                          )}
                        />
                      )}
                      <span className="truncate text-sm">
                        {file.is_dir
                          ? `${file.relative_path}/`
                          : file.relative_path}
                      </span>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            )}
            {!modelsFirst && modelGroup}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
