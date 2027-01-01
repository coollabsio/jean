import * as React from 'react'
import { ChevronDownIcon } from '@/components/icons/reicon'

import { cn } from '@/lib/utils'

function NativeSelect({
  className,
  compact,
  fullWidth,
  ...props
}: React.ComponentProps<'select'> & {
  compact?: boolean
  fullWidth?: boolean
}) {
  return (
    <div
      className={cn(
        'group/native-select relative',
        fullWidth ? 'w-full' : 'w-fit',
        compact
          ? 'has-[select:disabled]:opacity-70'
          : 'has-[select:disabled]:opacity-50'
      )}
      data-slot="native-select-wrapper"
    >
      <select
        data-slot="native-select"
        className={cn(
          'border-input placeholder:text-muted-foreground selection:bg-primary selection:text-primary-foreground dark:bg-input/30 dark:hover:bg-input/50 h-9 w-full min-w-0 appearance-none rounded-md border bg-transparent px-3 py-2 pr-9 text-sm shadow-xs transition-[color,box-shadow] outline-none disabled:pointer-events-none disabled:cursor-not-allowed',
          'focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]',
          'aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive',
          compact && 'h-auto py-1 pl-1 pr-6 text-xs',
          className
        )}
        {...props}
      />
      <ChevronDownIcon
        className={cn(
          'text-muted-foreground pointer-events-none absolute top-1/2 -translate-y-1/2 opacity-50 select-none',
          compact ? 'right-1.5 size-3' : 'right-3.5 size-4'
        )}
        aria-hidden="true"
        data-slot="native-select-icon"
      />
    </div>
  )
}

function NativeSelectOption({ ...props }: React.ComponentProps<'option'>) {
  return <option data-slot="native-select-option" {...props} />
}

function NativeSelectOptGroup({
  className,
  ...props
}: React.ComponentProps<'optgroup'>) {
  return (
    <optgroup
      data-slot="native-select-optgroup"
      className={cn(className)}
      {...props}
    />
  )
}

export { NativeSelect, NativeSelectOptGroup, NativeSelectOption }
