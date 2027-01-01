import { Layers } from '@/components/icons/reicon'
import { DropdownMenuSeparator } from '@/components/ui/dropdown-menu'
import { formatTokens } from '@/lib/session-debug'
import type { Backend, UsageData } from '@/types/chat'
import { DetailsRow, DetailsRows } from './DetailsRow'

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
      <DetailsRows testId="thread-details-tokens">
        {context && (
          <DetailsRow
            Icon={Layers}
            label={context.label}
            value={context.value}
          />
        )}
        {hasTotals && (
          <DetailsRow
            Icon={context ? undefined : Layers}
            label="Session"
            value={`${formatTokens(totals.input_tokens)} in · ${formatTokens(totals.output_tokens)} out`}
          />
        )}
        {hasCache && (
          <DetailsRow
            label="Cache"
            value={`${formatTokens(cacheRead)} read · ${formatTokens(cacheWrite)} write`}
          />
        )}
      </DetailsRows>
      <DropdownMenuSeparator />
    </>
  )
}
