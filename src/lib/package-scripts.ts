import type { PackageScript } from '@/services/projects'
import { useTerminalStore } from '@/store/terminal-store'

/** Runs a package script in a new terminal and shows the terminal modal. */
export function runPackageScript(worktreeId: string, script: PackageScript) {
  const terminals = useTerminalStore.getState()
  terminals.addTerminal(worktreeId, script.command, script.name, {
    commandArgs: script.args,
  })
  terminals.setModalTerminalOpen(worktreeId, true)
}
