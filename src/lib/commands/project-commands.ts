import {
  FolderPlus,
  Bug,
  Keyboard,
  Settings,
  RefreshCw,
  BellDot,
  Download,
  Pencil,
  RotateCcw,
  Plug,
  PenLine,
} from '@/components/icons/reicon'
import type { AppCommand } from './types'
import { requestImportExistingWorktree } from '@/lib/import-existing-worktree'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import { isDesktopWindow } from '@/lib/environment'
import { openWorktreeDraftForSelectedProject } from '@/components/chat/open-worktree-draft'

export const projectCommands: AppCommand[] = [
  {
    id: 'add-project',
    label: 'Add Project',
    description: 'Add an existing git repository as a project',
    icon: FolderPlus,
    group: 'projects',
    keywords: ['project', 'add', 'import', 'repository', 'git'],

    isAvailable: context => context.hasInstalledBackend(),

    execute: context => {
      context.addProject()
    },
  },

  {
    id: 'project-settings',
    label: 'Project Settings',
    description: 'Configure settings for the current project',
    icon: Settings,
    group: 'projects',
    keywords: [
      'project',
      'settings',
      'configure',
      'mcp',
      'branch',
      'jean.json',
    ],

    isAvailable: context => context.hasSelectedProject(),

    execute: context => {
      context.openProjectSettings()
    },
  },

  {
    id: 'mcp-servers',
    label: 'MCP Servers',
    description: 'View all MCP servers, check status, and sign in',
    icon: Plug,
    group: 'settings',
    keywords: [
      'mcp',
      'servers',
      'login',
      'sign in',
      'auth',
      'oauth',
      'connect',
      'tools',
    ],

    isAvailable: context => context.hasInstalledBackend(),

    execute: () => {
      useUIStore.getState().setMcpServersModalOpen(true)
    },
  },

  {
    id: 'new-worktree-draft',
    label: 'New Worktree from a Prompt',
    description: 'Write the first prompt, then start a new worktree with it',
    icon: PenLine,
    group: 'projects',
    keywords: ['worktree', 'new', 'draft', 'prompt', 'start', 'compose'],
    shortcut: 'mod+shift+n',

    isAvailable: context => isDesktopWindow() && context.hasSelectedProject(),

    execute: () => {
      openWorktreeDraftForSelectedProject()
    },
  },

  {
    id: 'import-existing-worktree',
    label: 'Import Existing Worktree',
    description:
      'Import git worktrees that already exist for the current project',
    icon: Download,
    group: 'projects',
    keywords: ['import', 'worktree', 'existing', 'git', 'unmanaged'],

    isAvailable: context => context.hasSelectedProject(),

    execute: () => {
      const projectId = useProjectsStore.getState().selectedProjectId
      if (!projectId) return
      requestImportExistingWorktree(projectId)
    },
  },

  {
    id: 'toggle-debug-mode',
    label: 'Copy Debug Details',
    description: 'Copy current session debug details to clipboard',
    icon: Bug,
    group: 'settings',
    keywords: ['debug', 'developer', 'dev', 'details', 'clipboard', 'copy'],
    isAvailable: context =>
      context.hasActiveSession() || context.hasActiveWorktree(),

    execute: async context => {
      await context.copySessionDebugDetails()
    },
  },

  {
    id: 'help.feature-tour',
    label: 'Show Onboarding Tour',
    description: 'Replay the Magic Menu and productivity tour',
    icon: Keyboard,
    group: 'help',
    keywords: [
      'tour',
      'boarding',
      'onboarding',
      'magic',
      'menu',
      'automation',
      'mr',
      'robot',
      'shortcuts',
      'keybindings',
      'help',
      'keyboard',
    ],

    execute: () => {
      useUIStore.setState({
        featureTourOpen: true,
        onboardingOpen: false,
        onboardingManuallyTriggered: false,
      })
    },
  },

  {
    id: 'help.install-ai-backends',
    label: 'Install AI Backends',
    description: 'Open onboarding to install or reconfigure AI backend CLIs',
    icon: Download,
    group: 'help',
    keywords: [
      'install',
      'setup',
      'boarding',
      'onboarding',
      'backend',
      'backends',
      'ai',
      'cli',
      'claude',
      'codex',
      'opencode',
      'pi',
      'command',
      'grok',
    ],

    execute: () => {
      useUIStore.setState({
        featureTourOpen: false,
        onboardingOpen: true,
        onboardingManuallyTriggered: true,
        onboardingDismissed: false,
        onboardingStartStep: null,
      })
    },
  },

  {
    id: 'unread-sessions',
    label: 'Unread Sessions',
    description: 'View sessions with new activity since last opened',
    icon: BellDot,
    group: 'sessions',
    keywords: [
      'unread',
      'new',
      'activity',
      'sessions',
      'inbox',
      'notifications',
    ],

    execute: context => {
      context.openUnreadSessions()
    },
  },

  {
    id: 'clear-session-context',
    label: 'Clear Context',
    description: 'Clear the current chat history and start with fresh context',
    icon: RotateCcw,
    group: 'sessions',
    keywords: ['session', 'chat', 'clear', 'context', 'history', 'reset'],

    isAvailable: context =>
      context.hasActiveSession() && !context.hasCurrentSessionRunning(),

    execute: context => context.clearSessionHistory(),
  },

  {
    id: 'rename-session',
    label: 'Rename Session',
    description: 'Rename the current session tab',
    icon: Pencil,
    group: 'sessions',
    keywords: ['session', 'title', 'name', 'rename', 'tab'],

    isAvailable: context => context.hasActiveSession(),

    execute: context => {
      context.renameSession()
    },
  },

  {
    id: 'regenerate-session-title',
    label: 'Regenerate Session Title',
    description: 'Use AI to generate a new title for the current session',
    icon: RefreshCw,
    group: 'sessions',
    keywords: ['session', 'title', 'name', 'regenerate', 'rename', 'ai'],

    execute: context => {
      context.regenerateSessionName()
    },
  },
]
