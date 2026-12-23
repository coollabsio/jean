import type { CliBackend } from '@/types/preferences'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

export type DraftExecutionMode = 'plan' | 'supervised' | 'build' | 'yolo'

export const DRAFT_EXECUTION_MODES: {
  value: DraftExecutionMode
  label: string
}[] = [
  { value: 'plan', label: 'Plan' },
  { value: 'supervised', label: 'Supervised' },
  { value: 'build', label: 'Build' },
  { value: 'yolo', label: 'Yolo' },
]

/** The preferences default when it is a draft mode, else build. */
export function resolveDraftExecutionMode(
  defaultMode: string | null | undefined
): DraftExecutionMode {
  if (defaultMode == null || defaultMode === 'supervised') return 'supervised'
  return defaultMode === 'plan' || defaultMode === 'yolo'
    ? defaultMode
    : 'build'
}

/**
 * Project default, then the server's default, falling back to the first
 * installed backend when that one is not installed on the target server.
 */
export function resolveDraftBackend(
  projectDefault: string | null | undefined,
  preferencesDefault: string | null | undefined,
  installedBackends: readonly CliBackend[]
): CliBackend {
  const preferred = (projectDefault ||
    preferencesDefault ||
    'claude') as CliBackend
  if (installedBackends.length === 0 || installedBackends.includes(preferred)) {
    return preferred
  }
  return installedBackends[0] ?? preferred
}

/**
 * The local server always runs this build. A remote one needs the
 * cross-server capability to start a prompt with one target.
 */
export function canServerStartDraftPrompt(
  serverId: string,
  targetCanStartPrompt: boolean | undefined,
  capabilityVersion: number | undefined
): boolean {
  if (serverId === LOCAL_SERVER_ID) return true
  return targetCanStartPrompt ?? (capabilityVersion ?? 0) >= 1
}

/** Base branch options: fetched branches plus the default, default first. */
export function draftBaseBranchOptions(
  branches: readonly string[],
  defaultBranch: string | null | undefined
): string[] {
  const rest = [...new Set(branches)]
    .filter(branch => branch !== defaultBranch)
    .sort((a, b) => a.localeCompare(b))
  return defaultBranch ? [defaultBranch, ...rest] : rest
}
