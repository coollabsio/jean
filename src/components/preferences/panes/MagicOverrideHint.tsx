import { RotateCcw } from '@/components/icons/reicon'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { overrideHint } from '@/components/projects/panes/override-hint'
import { cn } from '@/lib/utils'
import type { MagicSettingSource } from '@/services/magic'

interface MagicOverrideHintProps {
  /** Name of the setting, used in the reset button label. */
  label: string
  source?: MagicSettingSource
  globalValue?: string | null
  onReset: () => void
  /** Indent under the control column of a `72px | 1fr` settings row. */
  inset?: boolean
  className?: string
}

/** Project mode: where a magic setting comes from, with a reset action. */
export function MagicOverrideHint({
  label,
  source,
  globalValue,
  onReset,
  inset = false,
  className,
}: MagicOverrideHintProps) {
  const content = (
    <div className="flex min-h-6 min-w-0 items-center gap-1.5 text-2xs text-muted-foreground">
      {source === 'jean_json' ? (
        <Badge variant="info">From jean.json</Badge>
      ) : (
        <span className="truncate">
          {overrideHint(source === 'project', globalValue)}
        </span>
      )}
      {source === 'project' && (
        <Button
          variant="ghost"
          size="icon-xs"
          className="shrink-0"
          aria-label={`Reset ${label} to inherited value`}
          title="Remove the project override"
          onClick={onReset}
        >
          <RotateCcw className="size-3" />
        </Button>
      )}
    </div>
  )
  if (!inset) return <div className={className}>{content}</div>
  return (
    <div
      className={cn(
        '-mt-1.5 grid grid-cols-[72px_minmax(0,1fr)] gap-2',
        className
      )}
    >
      <span aria-hidden />
      {content}
    </div>
  )
}
