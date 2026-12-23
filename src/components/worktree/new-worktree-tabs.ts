import {
  Zap,
  CircleDot,
  GitPullRequest,
  Shield,
  GitBranch,
  Sentry,
  MessagesSquare,
} from '@/components/icons/reicon'
import { LinearIcon } from '@/components/icons/LinearIcon'
import { PlaneIcon } from '@/components/icons/PlaneIcon'
import { OrbitIcon } from '@/components/icons/OrbitIcon'
import type { LucideIcon } from '@/components/icons/reicon'

export type TabId =
  | 'quick'
  | 'issues'
  | 'prs'
  | 'security'
  | 'branches'
  | 'linear'
  | 'plane'
  | 'orbit'
  | 'sentry'
  | 'discussions'

export interface Tab {
  id: TabId
  label: string
  /** ⌘/Ctrl+key shortcut; absent = no shortcut */
  key?: string
  icon: LucideIcon
}

/** New Session tabs in display order; `key` is the ⌘/Ctrl+digit shortcut. */
export const TABS: Tab[] = [
  { id: 'quick', label: 'Actions', key: '1', icon: Zap },
  { id: 'issues', label: 'Issues', key: '2', icon: CircleDot },
  { id: 'prs', label: 'PRs', key: '3', icon: GitPullRequest },
  { id: 'discussions', label: 'Discussions', key: '4', icon: MessagesSquare },
  { id: 'security', label: 'Security', key: '5', icon: Shield },
  { id: 'branches', label: 'Branches', key: '6', icon: GitBranch },
  { id: 'linear', label: 'Linear', key: '7', icon: LinearIcon },
  { id: 'sentry', label: 'Sentry', key: '8', icon: Sentry },
  { id: 'plane', label: 'Plane', key: '9', icon: PlaneIcon },
  // No shortcut: ⌘1-9 are taken and ⌘0 resets the zoom.
  { id: 'orbit', label: 'Orbit', icon: OrbitIcon },
]

/** Tabs that only exist for GitHub projects (hidden for GitLab and Gitea). */
export const GITHUB_ONLY_TABS: ReadonlySet<TabId> = new Set([
  'security',
  'discussions',
])
