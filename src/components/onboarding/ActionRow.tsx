import type { ComponentType } from 'react'
import { ChevronRight } from '@/components/icons/reicon'

interface ActionRowProps {
  icon: ComponentType<{ className?: string }>
  title: string
  hint: string
  onClick: () => void
  disabled?: boolean
}

/** Compact clickable choice row used by onboarding steps. */
export function ActionRow({
  icon: Icon,
  title,
  hint,
  onClick,
  disabled,
}: ActionRowProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      className="group flex h-11 w-full items-center gap-2.5 rounded-md px-2 text-left text-sm transition-colors hover:bg-accent/60 focus-visible:bg-accent focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-50"
    >
      <Icon className="size-4 shrink-0 text-muted-foreground group-hover:text-foreground" />
      <span className="min-w-0 flex-1 truncate">
        {title}
        <span className="ml-2 text-xs text-muted-foreground">{hint}</span>
      </span>
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100" />
    </button>
  )
}
