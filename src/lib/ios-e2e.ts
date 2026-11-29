import { invoke } from '@/lib/transport'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'

const VIEWS = [
  'welcome',
  'sidebar',
  'settings',
  'servers',
  'project',
  'chat',
  'right-panel',
] as const

export type JeanE2EView = (typeof VIEWS)[number]

interface SeededProject {
  id: string
}

interface SeededWorktree {
  id: string
  path: string
}

interface SeededSessions {
  sessions?: { id: string }[]
}

/** Build-gated. A release bundle constant-folds this to false. */
export function jeanE2EEnabled(
  flag: string | boolean | undefined = import.meta.env.VITE_JEAN_E2E
): boolean {
  return flag === 'true' || flag === true
}

export function jeanE2EViewFromSeed(
  value: unknown,
  enabled = jeanE2EEnabled()
): JeanE2EView | null {
  if (!enabled || !value || typeof value !== 'object') return null
  const view = (value as { e2eView?: unknown }).e2eView
  if (typeof view !== 'string') return null
  return (VIEWS as readonly string[]).includes(view)
    ? (view as JeanE2EView)
    : null
}

function resetChrome(): void {
  const ui = useUIStore.getState()
  ui.setLeftSidebarVisible(false)
  ui.setFileBrowserVisible(false)
  ui.setPreferencesOpen(false)
  ui.setSessionChatModalOpen(false)
  useUIStore.setState({ onboardingOpen: false, onboardingDismissed: true })
  useProjectsStore.getState().selectProject(null)
}

async function openSeededProject(): Promise<{
  projectId: string
  worktree: SeededWorktree
  sessionId: string | null
} | null> {
  const projects = await invoke<SeededProject[]>('list_projects')
  const project = projects?.[0]
  if (!project?.id) return null
  const worktrees = await invoke<SeededWorktree[]>('list_worktrees', {
    projectId: project.id,
  })
  const worktree = worktrees?.find(item => item?.id && item?.path)
  if (!worktree) return null
  useProjectsStore.getState().selectProject(project.id)
  useChatStore.getState().setActiveWorktree(worktree.id, worktree.path)
  let sessionId: string | null = null
  try {
    const listed = await invoke<SeededSessions>('get_sessions', {
      worktreeId: worktree.id,
      worktreePath: worktree.path,
    })
    sessionId = listed.sessions?.[0]?.id ?? null
    if (sessionId) {
      useChatStore.getState().setActiveSession(worktree.id, sessionId)
    }
  } catch {
    sessionId = null
  }
  return { projectId: project.id, worktree, sessionId }
}

export async function applyJeanE2EView(view: JeanE2EView): Promise<void> {
  if (!jeanE2EEnabled()) return
  resetChrome()
  if (view === 'sidebar') {
    useUIStore.getState().setLeftSidebarVisible(true)
  } else if (view === 'settings') {
    useUIStore.getState().setPreferencesOpen(true)
  } else if (view === 'servers') {
    window.dispatchEvent(new CustomEvent('open-remote-connections'))
  } else if (view === 'project') {
    await openSeededProject()
    useUIStore.getState().setSessionChatModalOpen(false)
  } else if (view === 'chat') {
    const seeded = await openSeededProject()
    if (seeded) {
      useUIStore.getState().setSessionChatModalOpen(true, seeded.worktree.id)
    }
  } else if (view === 'right-panel') {
    await openSeededProject()
    useUIStore.getState().setSessionChatModalOpen(false)
    useUIStore.getState().setFileBrowserVisible(true)
  }
  document.documentElement.dataset.jeanE2e = view
}

/** Apply the view from the launch seed after the first socket opens. */
export function installJeanE2ETour(seed: unknown): void {
  const view = jeanE2EViewFromSeed(seed)
  if (!view) return
  const run = () => {
    void applyJeanE2EView(view)
  }
  window.addEventListener('jean:remote-connected', run, { once: true })
}
