import { ChevronDown } from '@/components/icons/reicon'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

/**
 * Mobile: a dropdown next to a magic option with its alternative action (run it
 * and then close the session). The row button already runs the base action.
 * On mobile the menu opens as a bottom sheet.
 */
export function CloseAfterMenu({
  label,
  disabled,
  onRunAndClose,
}: {
  label: string
  disabled?: boolean
  onRunAndClose: () => void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`${label} options`}
          disabled={disabled}
          className="flex size-12 shrink-0 items-center justify-center rounded-lg text-muted-foreground active:bg-accent disabled:opacity-40"
        >
          <ChevronDown className="h-4 w-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={onRunAndClose}>
          {label} & close session
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
