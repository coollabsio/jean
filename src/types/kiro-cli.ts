/**
 * Types for Kiro CLI management.
 */

export interface KiroCliStatus {
  installed: boolean
  version: string | null
  path: string | null
}

export interface KiroAuthStatus {
  authenticated: boolean
  error: string | null
  timedOut?: boolean
}

export interface KiroModelInfo {
  id: string
  label: string
  isDefault?: boolean
}

export interface KiroAgentInfo {
  name: string
  description?: string | null
  isDefault?: boolean
}

export interface KiroReleaseInfo {
  version: string
  tagName: string
  publishedAt: string
  prerelease: boolean
}

export interface KiroInstallCommand {
  command: string
  args: string[]
  description: string
}

export interface KiroInstallProgress {
  stage: string
  message: string
  percent: number
}
