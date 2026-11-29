import { invoke } from '@/lib/transport'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'

const VIEWS = [
  'welcome',
  'sidebar',
  'settings',
  'settings-scrolled',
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

interface SeededSession {
  id: string
  name?: string
}

interface SeededSessions {
  sessions?: SeededSession[]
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
    const sessions = listed.sessions ?? []
    const seeded =
      sessions.find(session => session.name === 'Layout check') ??
      sessions[sessions.length - 1]
    sessionId = seeded?.id ?? null
    if (sessionId) {
      useChatStore
        .getState()
        .setActiveSession(worktree.id, sessionId, { markOpened: false })
    }
  } catch {
    sessionId = null
  }
  return { projectId: project.id, worktree, sessionId }
}

function openSeededChat(seeded: {
  worktree: SeededWorktree
  sessionId: string | null
}): void {
  if (!seeded.sessionId) return
  window.dispatchEvent(
    new CustomEvent('open-session-modal', {
      detail: {
        sessionId: seeded.sessionId,
        worktreeId: seeded.worktree.id,
        worktreePath: seeded.worktree.path,
      },
    })
  )
}

export async function applyJeanE2EView(view: JeanE2EView): Promise<void> {
  if (!jeanE2EEnabled()) return
  resetChrome()
  if (view === 'sidebar') {
    useUIStore.getState().setLeftSidebarVisible(true)
  } else if (view === 'settings' || view === 'settings-scrolled') {
    useUIStore.getState().setPreferencesOpen(true)
    if (view === 'settings-scrolled') {
      window.setTimeout(() => {
        const node = document.querySelector('[data-preferences-scroll]')
        if (node instanceof HTMLElement) node.scrollTop = node.scrollHeight
      }, 50)
    }
  } else if (view === 'servers') {
    window.dispatchEvent(new CustomEvent('open-remote-connections'))
  } else if (view === 'project') {
    const projects = await invoke<SeededProject[]>('list_projects')
    const project = projects?.[0]
    if (project?.id) useProjectsStore.getState().selectProject(project.id)
    useChatStore.getState().clearActiveWorktree()
    useUIStore.getState().setSessionChatModalOpen(false)
  } else if (view === 'chat') {
    const seeded = await openSeededProject()
    if (seeded) openSeededChat(seeded)
  } else if (view === 'right-panel') {
    await openSeededProject()
    useUIStore.getState().setSessionChatModalOpen(false)
    useUIStore.getState().setLeftSidebarVisible(false)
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
  window.addEventListener(
    'jean:remote-connected',
    () => {
      run()
      // Saved UI state restores the sidebar and right panel after the first
      // paint. Apply again once that restore has finished.
      window.setTimeout(run, 1500)
      window.setTimeout(run, 3500)
      window.setTimeout(run, 5500)
    },
    { once: true }
  )
}
