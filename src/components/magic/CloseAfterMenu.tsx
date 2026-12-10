import { ChevronDown } from '@/components/icons/reicon'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

/**
 * Mobile: a dropdown next to a magic option to run it, or to run it and then
 * close the session. On mobile the menu opens as a bottom sheet.
 */
export function CloseAfterMenu({
  label,
  disabled,
  onRun,
}: {
  label: string
  disabled?: boolean
  onRun: (closeSession: boolean) => void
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
        <DropdownMenuItem onSelect={() => onRun(false)}>
          {label}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => onRun(true)}>
          {label} & close session
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
