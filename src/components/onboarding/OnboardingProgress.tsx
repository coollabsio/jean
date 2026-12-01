import { ChevronRight } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'

interface OnboardingProgressProps {
  labels: readonly string[]
  /** Index of the active step. */
  current: number
}

/** Compact step breadcrumb shown in the onboarding dialog header. */
export function OnboardingProgress({
  labels,
  current,
}: OnboardingProgressProps) {
  return (
    <ol className="flex shrink-0 items-center gap-1 text-xs">
      {labels.map((label, index) => (
        <li
          key={label}
          aria-current={index === current ? 'step' : undefined}
          className="flex items-center gap-1"
        >
          {index > 0 && (
            <ChevronRight
              aria-hidden
              className="size-3 text-muted-foreground/50"
            />
          )}
          <span
            className={cn(
              index === current
                ? 'font-medium text-foreground'
                : index < current
                  ? 'text-muted-foreground'
                  : 'text-muted-foreground/60'
            )}
          >
            {label}
          </span>
        </li>
      ))}
    </ol>
  )
}
