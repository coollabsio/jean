import { Checkbox } from '@/components/ui/checkbox'
import { cn } from '@/lib/utils'

export interface ItemSelectCheckboxProps {
  checked: boolean
  disabled?: boolean
  ariaLabel: string
  onCheckedChange: (checked: boolean) => void
  className?: string
}

/**
 * Touch-friendly row checkbox for New Session multi-select lists.
 * Aligns with status icons (`h-4 w-4 mt-0.5`) and first-line text; hit area
 * expands via padding without shifting the visual box.
 */
export function ItemSelectCheckbox({
  checked,
  disabled,
  ariaLabel,
  onCheckedChange,
  className,
}: ItemSelectCheckboxProps) {
  return (
    <div
      className={cn(
        'shrink-0 -ml-2 -mt-2 -mb-2 -mr-1 p-2 flex items-start',
        className
      )}
      onClick={e => e.stopPropagation()}
      // Keep focus in the search field so arrows and Shift+Space keep working
      // after a mouse click on the checkbox.
      onMouseDown={e => e.preventDefault()}
      onKeyDown={e => e.stopPropagation()}
    >
      <Checkbox
        checked={checked}
        disabled={disabled}
        onCheckedChange={value => onCheckedChange(value === true)}
        aria-label={ariaLabel}
        className="size-4 mt-0.5"
      />
    </div>
  )
}

export interface SelectAllControlProps {
  id: string
  allChecked: boolean
  someChecked: boolean
  onToggleAll: (checked: boolean) => void
  label?: string
  ariaLabel?: string
  /** Leading middle-dot separator (for filter rows that already have other controls). */
  showSeparator?: boolean
}

/** Compact "Select all" checkbox + label for list filter rows. */
export function SelectAllControl({
  id,
  allChecked,
  someChecked,
  onToggleAll,
  label = 'Select all',
  ariaLabel = 'Select all visible items',
  showSeparator = true,
}: SelectAllControlProps) {
  return (
    <>
      {showSeparator && (
        <span className="text-muted-foreground/40 text-xs">·</span>
      )}
      <Checkbox
        id={id}
        checked={allChecked ? true : someChecked ? 'indeterminate' : false}
        onCheckedChange={checked => onToggleAll(checked === true)}
        aria-label={ariaLabel}
      />
      <label
        htmlFor={id}
        className="hidden cursor-pointer pr-1 text-xs text-muted-foreground sm:inline"
      >
        {label}
      </label>
    </>
  )
}
