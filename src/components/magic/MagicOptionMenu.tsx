import { ChevronDown } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

export interface MagicOptionMenuItem {
  label: string
  onSelect: () => void
}

/**
 * A dropdown next to a magic option with its alternative actions (for
 * example: run it and then close the session). The row button already runs
 * the base action. On mobile the menu opens as a bottom sheet.
 */
export function MagicOptionMenu({
  label,
  disabled,
  compact,
  items,
}: {
  label: string
  disabled?: boolean
  /** Smaller trigger for desktop rows. */
  compact?: boolean
  items: MagicOptionMenuItem[]
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`${label} options`}
          disabled={disabled}
          className={cn(
            'flex shrink-0 items-center justify-center rounded-lg text-muted-foreground active:bg-accent disabled:opacity-40',
            compact ? 'mr-2 size-8 hover:bg-accent' : 'size-12'
          )}
        >
          <ChevronDown className="h-4 w-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {items.map(item => (
          <DropdownMenuItem key={item.label} onSelect={item.onSelect}>
            {item.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
