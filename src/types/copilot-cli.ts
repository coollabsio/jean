/**
 * Types for GitHub Copilot CLI management.
 */

export interface CopilotCliStatus {
  installed: boolean
  version: string | null
  path: string | null
}

/**
 * Jean does not probe Copilot auth: an installed CLI counts as ready, and
 * sign-in errors surface on the first turn. See useCopilotCliAuth.
 */
export interface CopilotAuthStatus {
  authenticated: boolean
  error: string | null
}

export interface CopilotModelInfo {
  id: string
  label: string
  isDefault?: boolean
}

export interface CopilotReleaseInfo {
  version: string
  tagName: string
  publishedAt: string
  prerelease: boolean
}

export interface CopilotInstallProgress {
  stage: string
  message: string
  percent: number
}
