import { toast } from 'sonner'
import { isDesktopWindow } from '@/lib/environment'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import { selectProjectWorktree } from '@/services/projects'

/** Open the draft composer for the selected project (desktop app only). */
export function openWorktreeDraftForSelectedProject(): void {
  if (!isDesktopWindow()) return
  const projectId = useProjectsStore.getState().selectedProjectId
  if (!projectId) {
    toast.info('Select a project first')
    return
  }
  useUIStore.getState().openWorktreeDraft(projectId)
}

/**
 * Show a worktree that start_prompt_on_models just created: select its
 * project on the canvas, which opens its session once the worktree is ready.
 */
export function openStartedWorktree(projectId: string, worktreeId: string) {
  selectProjectWorktree(projectId, worktreeId)
  useChatStore.getState().clearActiveWorktree()
  useUIStore.getState().markWorktreeForAutoOpenSession(worktreeId)
}
