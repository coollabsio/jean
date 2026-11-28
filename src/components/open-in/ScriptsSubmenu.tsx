import { Play, Star } from '@/components/icons/reicon'
import {
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from '@/components/ui/dropdown-menu'
import { usePackageScripts, type PackageScript } from '@/services/projects'
import type { GitRepoOwner } from '@/services/git-status'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import { cn } from '@/lib/utils'

interface ScriptsSubmenuProps {
  projectId?: string
  /** Worktree or project that owns `worktreePath` */
  owner: GitRepoOwner
  worktreePath: string
  onRun: (script: PackageScript) => void
}

function ScriptMenuItems({
  projectId,
  owner,
  worktreePath,
  onRun,
}: ScriptsSubmenuProps) {
  const { data: scripts = [] } = usePackageScripts(worktreePath, owner)
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const favoriteKeys = preferences?.favorite_package_scripts ?? []
  const favoritePrefix = projectId ? `${projectId}:` : null
  const favoriteScriptNames = new Set(
    favoritePrefix
      ? favoriteKeys.flatMap(key =>
          key.startsWith(favoritePrefix)
            ? [key.slice(favoritePrefix.length)]
            : []
        )
      : []
  )
  const sortedScripts = [...scripts].sort(
    (a, b) =>
      Number(favoriteScriptNames.has(b.name)) -
      Number(favoriteScriptNames.has(a.name))
  )

  const toggleFavorite = (scriptName: string) => {
    if (!projectId) return
    const key = `${projectId}:${scriptName}`
    patchPreferences.mutate({
      favorite_package_scripts: favoriteKeys.includes(key)
        ? favoriteKeys.filter(favorite => favorite !== key)
        : [...favoriteKeys, key],
    })
  }

  return sortedScripts.map(script => (
    <DropdownMenuItem
      key={script.name}
      aria-label={script.name}
      onSelect={() => onRun(script)}
    >
      <Play className="h-3.5 w-3.5" />
      <span className="min-w-0 flex-1 truncate font-mono text-xs">
        {script.name}
      </span>
      {projectId && (
        <button
          type="button"
          className="-my-1 -mr-1 flex h-7 w-7 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          aria-label={`${favoriteScriptNames.has(script.name) ? 'Unfavorite' : 'Favorite'} ${script.name}`}
          aria-pressed={favoriteScriptNames.has(script.name)}
          onClick={event => {
            event.preventDefault()
            event.stopPropagation()
            toggleFavorite(script.name)
          }}
        >
          <Star
            className={cn(
              'h-3.5 w-3.5',
              favoriteScriptNames.has(script.name) &&
                'fill-warning text-warning'
            )}
          />
        </button>
      )}
    </DropdownMenuItem>
  ))
}

/** Package scripts as a submenu, for hosting inside another menu. */
export function ScriptsSubmenu({
  open,
  onOpenChange,
  ...props
}: ScriptsSubmenuProps & {
  open?: boolean
  onOpenChange?: (open: boolean) => void
}) {
  const { data: scripts = [] } = usePackageScripts(
    props.worktreePath,
    props.owner
  )
  if (scripts.length === 0) return null

  return (
    <DropdownMenuSub open={open} onOpenChange={onOpenChange}>
      <DropdownMenuSubTrigger className="gap-2">
        <Play className="h-4 w-4 text-muted-foreground" />
        <span className="flex-1">Scripts</span>
        <span className="ml-3 text-2xs text-muted-foreground">
          package.json
        </span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="min-w-48">
        <ScriptMenuItems {...props} />
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}
