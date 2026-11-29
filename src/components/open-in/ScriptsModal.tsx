import { Play, Star } from '@/components/icons/reicon'
import {
  CommandDialog,
  CommandEmpty,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { runPackageScript } from '@/lib/package-scripts'
import { usePreferences } from '@/services/preferences'
import {
  usePackageScripts,
  useProjects,
  useWorktree,
} from '@/services/projects'
import { useUIStore } from '@/store/ui-store'

/** Package scripts picker for the open_scripts_menu shortcut. */
export function ScriptsModal() {
  const worktreeId = useUIStore(state => state.scriptsModalWorktreeId)
  const { data: worktree } = useWorktree(worktreeId)
  const { data: projects = [] } = useProjects()
  const { data: preferences } = usePreferences()
  const project = worktree
    ? projects.find(p => p.id === worktree.project_id)
    : undefined
  const worktreePath = worktree && !project?.server ? worktree.path : null
  const { data: scripts = [], isLoading } = usePackageScripts(
    worktreePath,
    worktreeId ? { worktreeId } : null
  )

  const favoritePrefix = project ? `${project.id}:` : null
  const favorites = new Set(
    favoritePrefix
      ? (preferences?.favorite_package_scripts ?? []).flatMap(key =>
          key.startsWith(favoritePrefix)
            ? [key.slice(favoritePrefix.length)]
            : []
        )
      : []
  )
  const sortedScripts = [...scripts].sort(
    (a, b) => Number(favorites.has(b.name)) - Number(favorites.has(a.name))
  )

  const close = () => useUIStore.getState().setScriptsModalWorktreeId(null)

  return (
    <CommandDialog
      open={!!worktreeId}
      onOpenChange={open => !open && close()}
      title="Scripts"
      description="Run a package.json script"
      className="sm:max-w-md"
    >
      <CommandInput placeholder="Run a script…" />
      <CommandList className="max-h-[300px]">
        <CommandEmpty>
          {isLoading ? 'Loading scripts…' : 'No package.json scripts.'}
        </CommandEmpty>
        {sortedScripts.map(script => (
          <CommandItem
            key={script.name}
            value={script.name}
            onSelect={() => {
              if (!worktreeId) return
              close()
              runPackageScript(worktreeId, script)
            }}
          >
            <Play className="size-4 text-muted-foreground" />
            <span className="min-w-0 flex-1 truncate font-mono text-xs">
              {script.name}
            </span>
            {favorites.has(script.name) && (
              <Star className="size-3.5 fill-warning text-warning" />
            )}
          </CommandItem>
        ))}
      </CommandList>
    </CommandDialog>
  )
}
