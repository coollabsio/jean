import { useState, type ReactNode, type RefObject } from 'react'
import { RefreshCw, Search } from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { formatRelative } from '@/lib/relative-time'
import { cn } from '@/lib/utils'
import { useIsMobile } from '@/hooks/use-mobile'

/** Single-line list row used by every New Session tab. */
export const compactRowClass = (
  isSelected: boolean,
  isChecked: boolean,
  busy: boolean
) =>
  cn(
    'group flex h-9 md:h-8 w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm transition-colors',
    'hover:bg-accent/60',
    isSelected && 'bg-accent',
    isChecked && !isSelected && 'bg-accent/50',
    busy && 'cursor-not-allowed opacity-50'
  )

/** Hides row controls on desktop until the row is hovered; mobile always shows them. */
export const revealOnRowHover = (shown: boolean) =>
  shown
    ? undefined
    : 'md:opacity-0 md:group-hover:opacity-100 md:focus-within:opacity-100'

/** Leading type/state icon of a row; hidden on narrow (mobile) screens to save space. */
export const ROW_TYPE_ICON = 'hidden size-3.5 shrink-0 sm:block'

export const ROW_ACTION_BUTTON =
  'inline-flex size-6 items-center justify-center rounded text-foreground/80 transition-colors hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:opacity-30'

/** Row action buttons; on desktop they show on hover or for the selected row. */
export function RowActions({
  shown,
  children,
}: {
  shown: boolean
  children: ReactNode
}) {
  return (
    // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- keeps action clicks from triggering the row click
    <div
      className={cn(
        'flex shrink-0 items-center gap-0.5',
        revealOnRowHover(shown)
      )}
      onClick={e => e.stopPropagation()}
    >
      {children}
    </div>
  )
}

/** "3d", "5h", "now": relative age without the "ago" suffix. */
export function shortAge(isoDate: string): string {
  const time = Date.parse(isoDate)
  if (Number.isNaN(time)) return ''
  return formatRelative(time / 1000).replace(/ ago$/, '')
}

export function RowAge({ date }: { date: string }) {
  const age = shortAge(date)
  if (!age) return null
  return (
    <span className="w-8 shrink-0 text-right text-xs tabular-nums text-muted-foreground">
      {age}
    </span>
  )
}

export function RowNumber({ children }: { children: ReactNode }) {
  return (
    <span className="min-w-10 shrink-0 text-xs tabular-nums text-muted-foreground">
      {children}
    </span>
  )
}

export function ListGroupHeader({
  label,
  count,
  leading,
  trailing,
}: {
  label: string
  count?: number
  /** Content before the label, such as a drag handle. */
  leading?: ReactNode
  /** Content at the right end of the header. */
  trailing?: ReactNode
}) {
  return (
    <div className="mt-1 mb-0.5 flex h-7 items-center gap-1.5 rounded-md bg-muted/50 px-2 text-xs first:mt-0">
      {leading}
      <span className="font-medium">{label}</span>
      {count !== undefined && (
        <span className="tabular-nums text-muted-foreground">{count}</span>
      )}
      {trailing && <div className="ml-auto flex items-center">{trailing}</div>}
    </div>
  )
}

export const githubAvatarUrl = (login: string) =>
  `https://github.com/${encodeURIComponent(login)}.png?size=32`

const AVATAR_FALLBACK_COLORS = [
  'bg-info',
  'bg-success',
  'bg-warning',
  'bg-destructive',
  'bg-primary',
]

export function AuthorAvatar({ login, src }: { login: string; src?: string }) {
  const [failed, setFailed] = useState(false)
  if (src && !failed) {
    return (
      <img
        src={src}
        alt={login}
        title={login}
        loading="lazy"
        onError={() => setFailed(true)}
        className="size-4 shrink-0 rounded-full bg-muted"
      />
    )
  }
  const hash = [...login].reduce((sum, char) => sum + char.charCodeAt(0), 0)
  return (
    <span
      role="img"
      aria-label={login}
      title={login}
      className={cn(
        'inline-flex size-4 shrink-0 items-center justify-center rounded-full text-2xs font-semibold leading-none text-background',
        AVATAR_FALLBACK_COLORS[hash % AVATAR_FALLBACK_COLORS.length]
      )}
    >
      {login[0]?.toUpperCase()}
    </span>
  )
}

export function SegmentedButtons<T extends string | boolean>({
  value,
  options,
  onChange,
  ariaLabel,
}: {
  value: T
  options: readonly { value: T; label: string; title?: string }[]
  onChange: (value: T) => void
  ariaLabel: string
}) {
  return (
    <div
      role="group"
      aria-label={ariaLabel}
      className="flex shrink-0 items-center gap-0.5"
    >
      {options.map(option => (
        <button
          type="button"
          key={String(option.value)}
          title={option.title}
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
          className={cn(
            'h-6 rounded-md border px-2 text-xs transition-colors',
            option.value === value
              ? 'border-border bg-muted text-foreground'
              : 'border-transparent text-muted-foreground hover:bg-accent hover:text-foreground'
          )}
        >
          {option.label}
        </button>
      ))}
    </div>
  )
}

/** Open | All toggle for lists with an `includeClosed` state. */
export function OpenAllToggle({
  includeClosed,
  setIncludeClosed,
  ariaLabel,
  allTitle,
}: {
  includeClosed: boolean
  setIncludeClosed: (include: boolean) => void
  ariaLabel: string
  allTitle?: string
}) {
  return (
    <SegmentedButtons
      value={includeClosed}
      onChange={setIncludeClosed}
      ariaLabel={ariaLabel}
      options={[
        { value: false, label: 'Open' },
        { value: true, label: 'All', title: allTitle },
      ]}
    />
  )
}

/** Borderless search + tab controls (children) + refresh, in one row. */
export function ListToolbar({
  searchInputRef,
  searchQuery,
  setSearchQuery,
  placeholder,
  onRefresh,
  isRefreshing,
  refreshLabel,
  children,
}: {
  searchInputRef: RefObject<HTMLInputElement | null>
  searchQuery: string
  setSearchQuery: (query: string) => void
  placeholder: string
  onRefresh: () => void
  isRefreshing: boolean
  refreshLabel: string
  children?: ReactNode
}) {
  const isMobile = useIsMobile()
  const refreshButton = (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          onClick={onRefresh}
          disabled={isRefreshing}
          aria-label={refreshLabel}
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50"
        >
          <RefreshCw
            className={cn('size-3.5', isRefreshing && 'animate-spin')}
          />
        </button>
      </TooltipTrigger>
      <TooltipContent>{refreshLabel}</TooltipContent>
    </Tooltip>
  )

  // On mobile the search takes its own line, so refresh sits beside it there.
  return (
    <div className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-border px-3 py-1.5">
      <div className="flex h-7 min-w-48 flex-1 basis-full items-center gap-1.5 text-muted-foreground sm:basis-0">
        <Search className="size-3.5 shrink-0" />
        <input
          ref={searchInputRef}
          type="text"
          placeholder={placeholder}
          aria-label={placeholder}
          value={searchQuery}
          onChange={e => setSearchQuery(e.target.value)}
          className="h-full min-w-0 flex-1 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground md:text-sm"
        />
        {isMobile && refreshButton}
      </div>
      {children}
      {!isMobile && refreshButton}
    </div>
  )
}
