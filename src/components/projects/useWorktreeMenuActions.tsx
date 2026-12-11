import { useState, useCallback } from 'react'
import { isBaseSession, type Worktree } from '@/types/projects'
import {
  useDeleteWorktree,
  useOpenWorktreeInFinder,
  useOpenWorktreeInTerminal,
  useOpenWorktreeInEditor,
  useRunScripts,
} from '@/services/projects'
import { usePreferences } from '@/services/preferences'
import { useSessions } from '@/services/chat'
import { useTerminalStore } from '@/store/terminal-store'
import { useUIStore } from '@/store/ui-store'
import {
  canOpenInEditor,
  canOpenInFinder,
  canOpenInTerminal,
} from '@/lib/environment'
import {
  canCreateWorktreeFromBranch,
  useNewWorktreeFromBranch,
} from './useNewWorktreeFromBranch'

interface UseWorktreeMenuActionsProps {
  worktree: Worktree
  projectId: string
}

export function useWorktreeMenuActions({
  worktree,
  projectId,
}: UseWorktreeMenuActionsProps) {
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const deleteWorktree = useDeleteWorktree()
  const openInFinder = useOpenWorktreeInFinder()
  const openInTerminal = useOpenWorktreeInTerminal()
  const openInEditor = useOpenWorktreeInEditor()
  const { data: runScripts = [] } = useRunScripts(worktree.path, worktree.id)
  const { data: preferences } = usePreferences()
  const { data: sessionsData } = useSessions(worktree.id, worktree.path)
  const isBase = isBaseSession(worktree)
  const newWorktreeFromBranch = useNewWorktreeFromBranch()
  const canNewWorktreeFromBranch = canCreateWorktreeFromBranch(worktree)

  // Mirrors WorktreeMenuItems: without any item the sidebar menus would
  // open empty (web access base session).
  const hasMenuItems =
    canNewWorktreeFromBranch ||
    runScripts.length > 0 ||
    canOpenInEditor() ||
    canOpenInTerminal() ||
    canOpenInFinder(worktree.serverId) ||
    !isBase

  const hasMessages = sessionsData?.sessions?.some(
    session => session.messages.length > 0
  )

  const handleRun = useCallback(() => {
    const first = runScripts[0]
    if (first) {
      useTerminalStore.getState().startRun(worktree.id, first)
      useUIStore.getState().setSessionChatModalOpen(true, worktree.id)
      useTerminalStore.getState().setModalTerminalOpen(worktree.id, true)
    }
  }, [runScripts, worktree.id])

  const handleRunCommand = useCallback(
    (cmd: string) => {
      useTerminalStore.getState().startRun(worktree.id, cmd)
      useUIStore.getState().setSessionChatModalOpen(true, worktree.id)
      useTerminalStore.getState().setModalTerminalOpen(worktree.id, true)
    },
    [worktree.id]
  )

  const handleOpenTerminalPanel = useCallback(() => {
    useTerminalStore.getState().addTerminal(worktree.id)
  }, [worktree.id])

  const handleOpenInFinder = useCallback(() => {
    openInFinder.mutate({
      worktreePath: worktree.path,
      worktreeId: worktree.id,
    })
  }, [openInFinder, worktree.path, worktree.id])

  const handleOpenInTerminal = useCallback(() => {
    openInTerminal.mutate({
      worktreePath: worktree.path,
      worktreeId: worktree.id,
      terminal: preferences?.terminal,
    })
  }, [openInTerminal, worktree.path, worktree.id, preferences?.terminal])

  const handleOpenInEditor = useCallback(() => {
    openInEditor.mutate({
      worktreePath: worktree.path,
      worktreeId: worktree.id,
      editor: preferences?.editor,
    })
  }, [openInEditor, worktree.path, worktree.id, preferences?.editor])

  const handleNewWorktreeFromBranch = useCallback(
    () => newWorktreeFromBranch(worktree),
    [newWorktreeFromBranch, worktree]
  )

  // The base session is permanent: it never closes.
  const handleClose = useCallback(() => {
    if (isBase) return
    deleteWorktree.mutate({ worktreeId: worktree.id, projectId })
  }, [isBase, deleteWorktree, worktree.id, projectId])

  const handleDelete = useCallback(
    (skipTeardown = false) => {
      deleteWorktree.mutate({
        worktreeId: worktree.id,
        projectId,
        skipTeardown,
      })
      setShowDeleteConfirm(false)
    },
    [deleteWorktree, worktree.id, projectId]
  )

  return {
    // State
    worktree,
    showDeleteConfirm,
    setShowDeleteConfirm,
    isBase,
    canNewWorktreeFromBranch,
    hasMenuItems,
    hasMessages,
    runScripts,
    preferences,

    // Handlers
    handleRun,
    handleRunCommand,
    handleNewWorktreeFromBranch,
    handleOpenTerminalPanel,
    handleOpenInFinder,
    handleOpenInTerminal,
    handleOpenInEditor,
    handleClose,
    handleDelete,
  }
}
