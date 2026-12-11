/**
 * Git hosting provider for a project.
 *
 * Mirrors the provider values in `internal/projects/provider.go`.
 * A project's provider is resolved from its `jean.json` `provider` block, or
 * auto-detected from the origin remote, defaulting to GitHub.
 */
export type GitProvider = 'github' | 'gitlab' | 'gitea'

/**
 * The optional `provider` block in `jean.json`.
 *
 * Non-secret only — each CLI (`gh` / `glab` / `tea`) manages its own auth.
 * `host` is used for self-hosted GitLab and Gitea instances.
 */
export interface ProviderConfig {
  git?: GitProvider | null
  host?: string | null
}
