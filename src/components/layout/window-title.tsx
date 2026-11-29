/**
 * Title shown in the mobile title bar and the web browser tab. Project pages
 * use the project, and on desktop also the worktree. An open chat on a phone
 * uses the session name, the same place the desktop title bar names the
 * worktree you are in.
 */
export function resolveWindowTitle({
  projectName,
  worktreeName,
  worktreeBranch,
  sessionName,
  isMobile,
}: {
  projectName?: string | null
  worktreeName?: string | null
  worktreeBranch?: string | null
  sessionName?: string | null
  isMobile: boolean
}): string {
  if (!projectName || !worktreeName) return 'Jean'
  if (isMobile) {
    const session = sessionName?.trim()
    return session || projectName
  }
  const branchSuffix =
    worktreeBranch && worktreeBranch !== worktreeName
      ? ` (${worktreeBranch})`
      : ''
  return `${projectName} › ${worktreeName}${branchSuffix}`
}
