import type { ReactNode } from 'react'
import { Label } from '@/components/ui/label'
import { HelpTip } from '@/components/ui/help-tip'
import { cn } from '@/lib/utils'

/**
 * A row with the label left and the control right; `stacked` puts the control
 * under the label. Below `sm`, inline controls also drop under the label,
 * except a lone switch or checkbox, which stays on the label line.
 */
const INLINE_ROW =
  'flex-col sm:flex-row sm:items-center sm:gap-6 has-[>[data-slot=settings-control]>:is([data-slot=switch],[data-slot=checkbox]):only-child]:flex-row has-[>[data-slot=settings-control]>:is([data-slot=switch],[data-slot=checkbox]):only-child]:items-center'

const INLINE_CONTROL =
  'flex items-center gap-2 sm:shrink-0 sm:justify-end max-sm:[&_[data-slot=input]]:w-full max-sm:[&_[data-slot=select-trigger]]:w-full sm:[&_[data-slot=input]]:w-56 sm:[&_[data-slot=select-trigger]]:w-56 [&_[data-slot=input][type=number]]:w-24'

export function InlineField({
  id,
  label,
  description,
  help,
  layout = 'inline',
  htmlFor,
  className,
  children,
}: {
  id?: string
  label: ReactNode
  /** One short muted line under the label. */
  description?: ReactNode
  /** Longer explanation, shown in a tooltip next to the label. */
  help?: ReactNode
  layout?: 'inline' | 'stacked'
  htmlFor?: string
  className?: string
  children?: ReactNode
}) {
  const inline = layout === 'inline'
  return (
    <div
      id={id}
      className={cn(
        'flex min-w-0 gap-3',
        inline ? INLINE_ROW : 'flex-col',
        className
      )}
    >
      <div className="min-w-0 flex-1 space-y-0.5">
        <div className="flex items-center gap-1.5">
          <Label
            htmlFor={htmlFor}
            className="text-sm font-normal text-foreground"
          >
            {label}
          </Label>
          {help && (
            <HelpTip
              label={`About ${typeof label === 'string' ? label : 'this setting'}`}
            >
              {help}
            </HelpTip>
          )}
        </div>
        {description && (
          <div className="text-xs break-words text-muted-foreground">
            {description}
          </div>
        )}
      </div>
      {children && (
        <div
          data-slot="settings-control"
          className={cn('min-w-0', inline ? INLINE_CONTROL : 'space-y-2')}
        >
          {children}
        </div>
      )}
    </div>
  )
}
