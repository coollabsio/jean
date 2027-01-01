import type { ComponentType, ReactNode } from 'react'
import { useIsMobile } from '@/hooks/use-mobile'
import { cn } from '@/lib/utils'

/** Group of label/value rows in the details menu. */
export function DetailsRows({
  testId,
  children,
}: {
  testId: string
  children: ReactNode
}) {
  const isMobile = useIsMobile()
  return (
    <div
      data-testid={testId}
      className={cn('flex flex-col px-2 py-1.5 text-xs', isMobile && 'px-3')}
    >
      {children}
    </div>
  )
}

export function DetailsRow({
  label,
  value,
  Icon,
}: {
  label: string
  value: string
  Icon?: ComponentType<{ className?: string }>
}) {
  const isMobile = useIsMobile()
  return (
    <div
      className={cn(
        'flex items-center py-0.5',
        // Match mobile menu item spacing so the icon lines up (App.css)
        isMobile ? 'gap-3' : 'gap-2'
      )}
    >
      {Icon ? (
        <Icon className="h-4 w-4 shrink-0 text-muted-foreground" />
      ) : (
        <span className="w-4 shrink-0" />
      )}
      <span className="text-muted-foreground">{label}</span>
      <span className="ml-auto pl-3 tabular-nums">{value}</span>
    </div>
  )
}
