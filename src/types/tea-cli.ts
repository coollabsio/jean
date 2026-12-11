/**
 * Types for Gitea CLI (tea) integration
 */

/**
 * Status of the Gitea CLI installation
 */
export interface TeaCliStatus {
  /** Whether Gitea CLI is installed */
  installed: boolean
  /** Installed version (if any) */
  version: string | null
  /** Path to the CLI binary (if installed) */
  path: string | null
}

/**
 * Result of checking Gitea CLI authentication status
 */
export interface TeaAuthStatus {
  /** Whether the CLI is authenticated */
  authenticated: boolean
  /** Error message if authentication check failed */
  error: string | null
}

/**
 * Information about a Gitea CLI release
 */
export interface TeaReleaseInfo {
  /** Version string (e.g., "0.10.1") */
  version: string
  /** Git tag name (e.g., "v0.10.1") - camelCase alias */
  tagName: string
  /** Publication date in ISO format - camelCase alias */
  publishedAt: string
  /** Whether this is a prerelease / upcoming release */
  prerelease: boolean
}

/**
 * Progress event for CLI installation
 */
export interface TeaInstallProgress {
  /** Current stage of installation */
  stage:
    | 'starting'
    | 'downloading'
    | 'extracting'
    | 'installing'
    | 'verifying'
    | 'complete'
  /** Progress message */
  message: string
  /** Percentage complete (0-100) */
  percent: number
}
