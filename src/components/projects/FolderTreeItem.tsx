import { useCallback, useState, useRef, useEffect } from 'react'
import { Folder, FolderOpen } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import type { Project } from '@/types/projects'
import { useProjectsStore } from '@/store/projects-store'
import { useRenameFolder } from '@/services/projects'
import { FolderContextMenu } from './FolderContextMenu'
import { CollapsedCountBadge } from './CollapsedCountBadge'

interface FolderTreeItemProps {
  folder: Project
  children: React.ReactNode
  depth: number
  childCount: number
  isDropTarget?: boolean
}

export function FolderTreeItem({
  folder,
  children,
  depth,
  childCount,
  isDropTarget,
}: FolderTreeItemProps) {
  const isExpanded = useProjectsStore(state =>
    state.expandedFolderIds.has(folder.id)
  )
  const toggleFolderExpanded = useProjectsStore(
    state => state.toggleFolderExpanded
  )
  const setEditingFolderId = useProjectsStore(state => state.setEditingFolderId)

  // Derive editing state from store - survives re-renders from query invalidation
  const isEditing = useProjectsStore(
    state => state.editingFolderId === folder.id
  )
  const [editName, setEditName] = useState(folder.name)
  const inputRef = useRef<HTMLInputElement>(null)
  const editStartTimeRef = useRef<number>(0)
  const renameFolder = useRenameFolder()

  // Sync editName when folder name changes or editing starts
  useEffect(() => {
    if (isEditing) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setEditName(folder.name)
      editStartTimeRef.current = Date.now()
    }
  }, [isEditing, folder.name])

  // Focus input when editing starts
  useEffect(() => {
    if (isEditing && inputRef.current) {
      inputRef.current.focus()
      inputRef.current.select()
    }
  }, [isEditing])

  const handleClick = useCallback(() => {
    toggleFolderExpanded(folder.id)
  }, [folder.id, toggleFolderExpanded])

  const handleChevronClick = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()
      toggleFolderExpanded(folder.id)
    },
    [folder.id, toggleFolderExpanded]
  )

  const startEditing = useCallback(() => {
    setEditName(folder.name)
    setEditingFolderId(folder.id)
  }, [folder.name, folder.id, setEditingFolderId])

  const handleDoubleClick = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()
      startEditing()
    },
    [startEditing]
  )

  const handleSubmitRename = useCallback(
    (fromBlur = false) => {
      // Ignore blur events within 300ms of edit start (prevents re-render blur issues)
      if (fromBlur && Date.now() - editStartTimeRef.current < 300) {
        // Re-focus since blur was caused by DnD-Kit/ContextMenu re-render
        inputRef.current?.focus()
        return
      }

      const trimmedName = editName.trim()
      if (trimmedName && trimmedName !== folder.name) {
        renameFolder.mutate({ folderId: folder.id, name: trimmedName })
      }
      setEditingFolderId(null)
    },
    [editName, folder.name, folder.id, renameFolder, setEditingFolderId]
  )

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      // Stop propagation for all keys to prevent drag handlers from capturing them
      e.stopPropagation()

      if (e.key === 'Enter') {
        handleSubmitRename(false)
      } else if (e.key === 'Escape') {
        setEditName(folder.name)
        setEditingFolderId(null)
      }
    },
    [handleSubmitRename, folder.name, setEditingFolderId]
  )

  return (
    <div>
      {/* Folder Row — only the row is the context-menu trigger, so nested
          rows' long-press does not also open this menu on touch. */}
      <FolderContextMenu folder={folder}>
        {/* react-doctor-disable-next-line react-doctor/no-static-element-interactions -- row click duplicates the nested expand/collapse folder <button>, which is the keyboard path */}
        <div
          className={cn(
            'group flex cursor-pointer items-center gap-1 px-5 py-1.5 transition-colors duration-150',
            'text-[13px] font-medium text-muted-foreground hover:bg-accent/50 hover:text-foreground',
            isDropTarget && 'bg-primary/10 text-foreground'
          )}
          style={{ paddingLeft: `${20 + depth * 12}px` }}
          onClick={handleClick}
          onDoubleClick={handleDoubleClick}
        >
          {/* Folder Icon */}
          <button
            type="button"
            aria-label={isExpanded ? 'Collapse folder' : 'Expand folder'}
            className="flex h-4 w-4 shrink-0 items-center justify-center rounded hover:bg-accent-foreground/10"
            onClick={handleChevronClick}
          >
            {isExpanded ? (
              <FolderOpen className="size-3.5" />
            ) : (
              <Folder className="size-3.5" />
            )}
          </button>

          {/* Name (editable) */}
          {isEditing ? (
            <input
              ref={inputRef}
              type="text"
              value={editName}
              onChange={e => setEditName(e.target.value)}
              onBlur={() => handleSubmitRename(true)}
              onKeyDown={handleKeyDown}
              aria-label="Rename folder"
              className="min-w-0 flex-1 bg-transparent text-base outline-none ring-1 ring-primary/50 rounded px-1 md:text-[13px]"
              onClick={e => e.stopPropagation()}
              autoFocus
            />
          ) : (
            <span className="flex-1 truncate text-[13px]">{folder.name}</span>
          )}
          <CollapsedCountBadge
            count={childCount}
            label="items"
            isExpanded={isExpanded}
          />
        </div>
      </FolderContextMenu>

      {/* Children (nested projects/folders) */}
      {isExpanded && children}
    </div>
  )
}
