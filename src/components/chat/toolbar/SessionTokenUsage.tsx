import { Layers } from '@/components/icons/reicon'
import { DropdownMenuSeparator } from '@/components/ui/dropdown-menu'
import { useIsMobile } from '@/hooks/use-mobile'
import { formatTokens } from '@/lib/session-debug'
import { cn } from '@/lib/utils'
import type { Backend, UsageData } from '@/types/chat'

/**
 * Prompt size of a turn: fresh input plus cache reads and writes. This is what
 * occupies the model's context window, unlike `input_tokens` alone (Claude
 * reports most of a long conversation as cache reads).
 */
// eslint-disable-next-line react-refresh/only-export-components
export function contextTokenCount(usage?: UsageData | null): number {
  if (!usage) return 0
  return (
    (usage.input_tokens ?? 0) +
    (usage.cache_read_input_tokens ?? 0) +
    (usage.cache_creation_input_tokens ?? 0)
  )
}

function Row({
  label,
  value,
  icon = false,
  gapClass,
}: {
  label: string
  value: string
  icon?: boolean
  gapClass: string
}) {
  return (
    <div className={cn('flex items-center py-0.5', gapClass)}>
      {icon ? (
        <Layers className="h-4 w-4 shrink-0 text-muted-foreground" />
      ) : (
        <span className="w-4 shrink-0" />
      )}
      <span className="text-muted-foreground">{label}</span>
      <span className="ml-auto pl-3 tabular-nums">{value}</span>
    </div>
  )
}

/**
 * The context row. Backends that report `context_tokens` give the real size.
 * Without it, the turn's counters are the only estimate, except for Claude:
 * it adds up every API call of the turn, far more than the context holds.
 */
function contextRow(latest: UsageData, backend?: Backend) {
  const exact = latest.context_tokens ?? 0
  if (exact === 0) {
    const estimate = backend === 'claude' ? 0 : contextTokenCount(latest)
    return estimate > 0
      ? { label: 'Context (last turn)', value: formatTokens(estimate) }
      : null
  }
  const window = latest.context_window ?? 0
  return {
    label: 'Context',
    value:
      window > 0
        ? `${formatTokens(exact)} / ${formatTokens(window)} (${Math.round((exact / window) * 100)}%)`
        : formatTokens(exact),
  }
}

/**
 * Details menu section: the context size and the session's token totals.
 * Hidden until a run reports usage.
 */
export function SessionTokenUsage({
  latest,
  total,
  backend,
}: {
  latest?: UsageData | null
  total?: UsageData | null
  backend?: Backend
}) {
  const isMobile = useIsMobile()
  // Match mobile menu item spacing so the icon lines up (App.css)
  const gapClass = isMobile ? 'gap-3' : 'gap-2'
  if (!latest) return null

  const context = contextRow(latest, backend)
  const totals = total ?? latest
  // Grok reports a context size but no token counts
  const hasTotals = totals.input_tokens > 0 || totals.output_tokens > 0
  const cacheRead = totals.cache_read_input_tokens ?? 0
  const cacheWrite = totals.cache_creation_input_tokens ?? 0
  const hasCache = cacheRead > 0 || cacheWrite > 0
  if (!context && !hasTotals && !hasCache) return null

  return (
    <>
      <div
        data-testid="thread-details-tokens"
        className={cn('flex flex-col px-2 py-1.5 text-xs', isMobile && 'px-3')}
      >
        {context && (
          <Row
            icon
            gapClass={gapClass}
            label={context.label}
            value={context.value}
          />
        )}
        {hasTotals && (
          <Row
            icon={!context}
            gapClass={gapClass}
            label="Session"
            value={`${formatTokens(totals.input_tokens)} in · ${formatTokens(totals.output_tokens)} out`}
          />
        )}
        {hasCache && (
          <Row
            gapClass={gapClass}
            label="Cache"
            value={`${formatTokens(cacheRead)} read · ${formatTokens(cacheWrite)} write`}
          />
        )}
      </div>
      <DropdownMenuSeparator />
    </>
  )
}
