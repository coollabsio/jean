import React, { useCallback } from 'react'
import { Loader2, RefreshCw } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { ClaudeIcon } from '@/components/icons/ClaudeIcon'
import { CodexIcon } from '@/components/icons/CodexIcon'
import { GrokIcon } from '@/components/icons/GrokIcon'
import { OpenCodeIcon } from '@/components/icons/OpenCodeIcon'
import {
  useClaudeCliAuth,
  useClaudeCliStatus,
  useClaudeUsage,
} from '@/services/claude-cli'
import {
  useCodexCliAuth,
  useCodexCliStatus,
  useCodexUsage,
} from '@/services/codex-cli'
import {
  useGrokCliAuth,
  useGrokCliStatus,
  useGrokUsage,
} from '@/services/grok-cli'
import { useOpencodeCliStatus, useOpencodeUsage } from '@/services/opencode-cli'
import type { ClaudeUsageSnapshot } from '@/types/claude-cli'
import type { CodexUsageSnapshot } from '@/types/codex-cli'
import { useNow } from '@/hooks/useNow'
import {
  formatCompactDuration,
  formatPlanName,
  toEpochMs,
} from '@/lib/usage-format'
import { HOUR_SECONDS, WEEK_SECONDS } from '@/lib/usage-pace'
import {
  UsageChartLegend,
  UsageWindows,
  type UsageWindowSpec,
} from '@/components/usage/usage-windows'
import { TokenCostCard } from '@/components/usage/token-cost-card'
import { cn } from '@/lib/utils'
import { SettingsSection } from '../SettingsSection'

/** One section per backend: icon, name, plan badge, then usage windows. */
function UsageCard({
  title,
  Icon,
  plan,
  anchorId,
  children,
}: {
  title: string
  Icon: React.ComponentType<{ className?: string }>
  plan?: string | null
  anchorId: string
  children: React.ReactNode
}) {
  return (
    <SettingsSection
      anchorId={anchorId}
      title={
        <span className="flex items-center gap-2">
          <Icon className="size-4 shrink-0" />
          {title}
        </span>
      }
      actions={
        plan ? (
          <Badge variant="subtle" className="min-w-0">
            <span className="truncate">{plan} plan</span>
          </Badge>
        ) : null
      }
    >
      {children}
    </SettingsSection>
  )
}

/** `5-hour session` from the window length, `Session` when unknown. */
function sessionLabel(limitWindowSeconds?: number | null): string {
  if (!limitWindowSeconds) return 'Session'
  return `${Math.round(limitWindowSeconds / 3600)}-hour session`
}

function getQueryErrorMessage(error: unknown, fallback: string) {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (
    error &&
    typeof error === 'object' &&
    'message' in error &&
    typeof error.message === 'string'
  ) {
    return error.message
  }
  return fallback
}

function InlineStatus({
  children,
  tone = 'muted',
}: {
  children: React.ReactNode
  tone?: 'muted' | 'error'
}) {
  return (
    <p
      className={cn(
        'text-xs leading-snug',
        tone === 'error' ? 'text-destructive' : 'text-muted-foreground'
      )}
    >
      {children}
    </p>
  )
}

function MetaLine({ items }: { items: (string | null | undefined)[] }) {
  const parts = items.filter((p): p is string => !!p && p.length > 0)
  if (parts.length === 0) return null
  return (
    <p className="truncate text-xs text-muted-foreground">
      {parts.map((part, i) => (
        <React.Fragment key={part}>
          {i > 0 ? (
            <span className="mx-1.5 text-border" aria-hidden>
              ·
            </span>
          ) : null}
          <span>{part}</span>
        </React.Fragment>
      ))}
    </p>
  )
}

function LoadingLine({ label }: { label: string }) {
  return (
    <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
      <Loader2 className="size-3 animate-spin" />
      {label}
    </div>
  )
}

function ErrorLine({
  message,
  onRetry,
}: {
  message: string
  onRetry: () => void
}) {
  return (
    <div className="flex items-center justify-between gap-2">
      <InlineStatus tone="error">{message}</InlineStatus>
      <Button
        variant="ghost"
        size="sm"
        className="h-6 shrink-0 px-2 text-xs"
        onClick={onRetry}
      >
        <RefreshCw className="size-3" />
        Retry
      </Button>
    </div>
  )
}

function ClaudeUsageBody({
  data,
  nowMs,
}: {
  data: ClaudeUsageSnapshot
  nowMs: number
}) {
  const extra =
    data.extraUsageSpent != null || data.extraUsageLimit != null
      ? `Extra usage: ${data.extraUsageSpent ?? 0}${
          data.extraUsageLimit != null ? ` / ${data.extraUsageLimit}` : ''
        }`
      : null

  return (
    <div className="space-y-2">
      <MetaLine items={[extra]} />
      <UsageWindows
        nowMs={nowMs}
        primary={[
          {
            key: 'session',
            label: '5-hour session',
            usage: data.session,
            windowSeconds: 5 * HOUR_SECONDS,
          },
          {
            key: 'weekly',
            label: 'Weekly',
            usage: data.weekly,
            windowSeconds: WEEK_SECONDS,
          },
        ]}
        secondary={[
          {
            key: 'sonnet-weekly',
            label: 'Weekly · Sonnet',
            usage: data.sonnetWeekly,
            windowSeconds: WEEK_SECONDS,
          },
        ]}
      />
    </div>
  )
}

function CodexUsageBody({
  data,
  nowMs,
}: {
  data: CodexUsageSnapshot
  nowMs: number
}) {
  const credits =
    data.creditsRemaining !== null
      ? `Credits remaining: ${data.creditsRemaining}`
      : null

  const extraLimits = data.modelLimits.flatMap((limit): UsageWindowSpec[] => [
    {
      key: `${limit.label}-session`,
      label: limit.label,
      usage: limit.session,
    },
    {
      key: `${limit.label}-weekly`,
      label: `${limit.label} · Weekly`,
      usage: limit.weekly,
    },
  ])

  return (
    <div className="space-y-2">
      <MetaLine items={[credits]} />
      {data.rateLimitReachedType ? (
        <InlineStatus tone="error">
          Rate limit reached ({data.rateLimitReachedType.replace(/_/g, ' ')})
        </InlineStatus>
      ) : null}
      <UsageWindows
        nowMs={nowMs}
        primary={[
          {
            key: 'session',
            label: sessionLabel(data.session?.limitWindowSeconds),
            usage: data.session,
          },
          { key: 'weekly', label: 'Weekly', usage: data.weekly },
        ]}
        secondary={[
          { key: 'reviews', label: 'Code reviews', usage: data.reviews },
          ...extraLimits,
        ]}
      />
    </div>
  )
}

export const UsagePane: React.FC = () => {
  const claudeStatus = useClaudeCliStatus()
  const claudeAuth = useClaudeCliAuth({
    enabled: !!claudeStatus.data?.installed,
  })
  const claudeUsage = useClaudeUsage({
    enabled: !!claudeStatus.data?.installed && !!claudeAuth.data?.authenticated,
  })

  const codexStatus = useCodexCliStatus()
  const codexAuth = useCodexCliAuth({ enabled: !!codexStatus.data?.installed })
  const codexUsage = useCodexUsage({
    enabled: !!codexStatus.data?.installed && !!codexAuth.data?.authenticated,
  })

  const grokStatus = useGrokCliStatus()
  const grokAuth = useGrokCliAuth({ enabled: !!grokStatus.data?.installed })
  const grokUsage = useGrokUsage({
    enabled: !!grokStatus.data?.installed && !!grokAuth.data?.authenticated,
  })

  const opencodeStatus = useOpencodeCliStatus()
  const opencodeUsage = useOpencodeUsage({
    enabled: !!opencodeStatus.data?.installed,
  })

  const claudeErrorMessage = getQueryErrorMessage(
    claudeUsage.error,
    'Failed to load Claude usage.'
  )
  const codexErrorMessage = getQueryErrorMessage(
    codexUsage.error,
    'Failed to load Codex usage.'
  )
  const grokErrorMessage = getQueryErrorMessage(
    grokUsage.error,
    'Failed to load Grok usage.'
  )
  const opencodeErrorMessage = getQueryErrorMessage(
    opencodeUsage.error,
    'Failed to load OpenCode Go usage.'
  )
  const isRefreshing =
    claudeUsage.isFetching ||
    claudeAuth.isFetching ||
    codexUsage.isFetching ||
    codexAuth.isFetching ||
    grokUsage.isFetching ||
    grokAuth.isFetching ||
    opencodeUsage.isFetching

  const handleRefresh = useCallback(() => {
    void Promise.all([
      claudeStatus.refetch(),
      claudeAuth.refetch(),
      claudeUsage.refetch(),
      codexStatus.refetch(),
      codexAuth.refetch(),
      codexUsage.refetch(),
      grokStatus.refetch(),
      grokAuth.refetch(),
      grokUsage.refetch(),
      opencodeStatus.refetch(),
      opencodeUsage.refetch(),
    ])
  }, [
    claudeAuth,
    claudeStatus,
    claudeUsage,
    codexAuth,
    codexStatus,
    codexUsage,
    grokAuth,
    grokStatus,
    grokUsage,
    opencodeStatus,
    opencodeUsage,
  ])

  const latestFetchedAt = Math.max(
    claudeUsage.data?.fetchedAt ?? 0,
    codexUsage.data?.fetchedAt ?? 0,
    grokUsage.data?.fetchedAt ?? 0,
    opencodeUsage.data?.fetchedAt ?? 0
  )

  // Only surface backends that are installed and logged in.
  const claudeReady =
    !!claudeStatus.data?.installed && !!claudeAuth.data?.authenticated
  const codexReady =
    !!codexStatus.data?.installed && !!codexAuth.data?.authenticated
  const grokReady =
    !!grokStatus.data?.installed && !!grokAuth.data?.authenticated

  const claudePendingAuth =
    !!claudeStatus.data?.installed && claudeAuth.isLoading
  const codexPendingAuth = !!codexStatus.data?.installed && codexAuth.isLoading
  const grokPendingAuth = !!grokStatus.data?.installed && grokAuth.isLoading

  const showClaude = claudeReady || claudePendingAuth
  const showCodex = codexReady || codexPendingAuth
  const showGrok = grokReady || grokPendingAuth
  // Usage is null without a Go subscription.
  const showOpencode = !!opencodeUsage.data || opencodeUsage.isError
  const hasAnyBackend = showClaude || showCodex || showGrok || showOpencode

  const statusLoading =
    claudeStatus.isLoading ||
    codexStatus.isLoading ||
    grokStatus.isLoading ||
    opencodeStatus.isLoading ||
    opencodeUsage.isLoading

  const nowMs = useNow(hasAnyBackend)
  const claudePlan = formatPlanName(
    claudeUsage.data?.planType,
    claudeUsage.data?.planTier
  )
  const codexPlan = formatPlanName(codexUsage.data?.planType)
  const grokPlan = formatPlanName(grokUsage.data?.planType)

  const renderClaude = () => {
    if (claudePendingAuth) {
      return <LoadingLine label="Checking authentication…" />
    }
    if (claudeUsage.isLoading) {
      return <LoadingLine label="Loading usage…" />
    }
    // Keep showing last-good data when only a background refetch failed.
    if (claudeUsage.isError && !claudeUsage.data) {
      return (
        <ErrorLine
          message={claudeErrorMessage}
          onRetry={() => claudeUsage.refetch()}
        />
      )
    }
    if (!claudeUsage.data) {
      return <InlineStatus>No usage data available.</InlineStatus>
    }

    return <ClaudeUsageBody data={claudeUsage.data} nowMs={nowMs} />
  }

  const renderCodex = () => {
    if (codexPendingAuth) {
      return <LoadingLine label="Checking authentication…" />
    }
    if (codexUsage.isLoading) {
      return <LoadingLine label="Loading usage…" />
    }
    // Keep showing last-good data when only a background refetch failed.
    if (codexUsage.isError && !codexUsage.data) {
      return (
        <ErrorLine
          message={codexErrorMessage}
          onRetry={() => codexUsage.refetch()}
        />
      )
    }
    if (!codexUsage.data) {
      return <InlineStatus>No usage data available.</InlineStatus>
    }

    return <CodexUsageBody data={codexUsage.data} nowMs={nowMs} />
  }

  const renderGrok = () => {
    if (grokPendingAuth) {
      return <LoadingLine label="Checking authentication…" />
    }
    if (grokUsage.isLoading) {
      return <LoadingLine label="Loading usage…" />
    }
    // Keep showing last-good data when only a background refetch failed.
    if (grokUsage.isError && !grokUsage.data) {
      return (
        <ErrorLine
          message={grokErrorMessage}
          onRetry={() => grokUsage.refetch()}
        />
      )
    }
    if (!grokUsage.data) {
      return <InlineStatus>No usage data available.</InlineStatus>
    }

    const data = grokUsage.data
    const codeAccess =
      data.hasGrokCodeAccess == null
        ? null
        : data.hasGrokCodeAccess
          ? 'Grok Code access: Yes'
          : 'Grok Code access: No'
    const period =
      data.periodStart || data.periodEnd
        ? `${data.periodStart ? new Date(data.periodStart).toLocaleDateString() : '—'} → ${
            data.periodEnd ? new Date(data.periodEnd).toLocaleDateString() : '—'
          }`
        : null

    // Avoid duplicating primary session as a product row when names match.
    const sessionPct = data.session?.usedPercent
    const products = data.products.filter(product => {
      const isBuild =
        /build/i.test(product.product) || product.product === 'GrokBuild'
      if (isBuild && sessionPct != null) {
        return Math.abs(product.usedPercent - sessionPct) > 0.5
      }
      return true
    })

    const tasks: string[] = []
    if (data.frequentLimit != null) {
      tasks.push(`Frequent: ${data.frequentUsed ?? 0} / ${data.frequentLimit}`)
    }
    if (data.occasionalLimit != null) {
      tasks.push(
        `Occasional: ${data.occasionalUsed ?? 0} / ${data.occasionalLimit}`
      )
    }

    return (
      <div className="space-y-2">
        <MetaLine items={[codeAccess, period]} />
        <UsageWindows
          nowMs={nowMs}
          primary={[
            { key: 'build', label: 'Grok Build', usage: data.session },
            { key: 'weekly', label: 'Weekly credits', usage: data.weekly },
          ]}
          secondary={products.map(product => ({
            key: product.product,
            label: product.product,
            usage: {
              usedPercent: product.usedPercent,
              resetsAt: data.session?.resetsAt ?? data.weekly?.resetsAt ?? null,
            },
          }))}
        />
        {tasks.length > 0 ? <MetaLine items={tasks} /> : null}
      </div>
    )
  }

  return (
    <div className="space-y-10">
      <div className="space-y-3">
        <div className="flex items-center justify-between gap-2 px-1 text-2xs text-muted-foreground">
          <span className="min-w-0 truncate">
            {isRefreshing ? (
              'Refreshing…'
            ) : latestFetchedAt > 0 ? (
              <Tooltip>
                <TooltipTrigger asChild>
                  <span className="tabular-nums">
                    Updated{' '}
                    {formatCompactDuration(
                      Math.max(0, nowMs - toEpochMs(latestFetchedAt))
                    )}{' '}
                    ago
                  </span>
                </TooltipTrigger>
                <TooltipContent>
                  {new Date(latestFetchedAt * 1000).toLocaleString()}
                </TooltipContent>
              </Tooltip>
            ) : (
              'Up to date'
            )}
            <span className="mx-1.5 text-border">·</span>
            Auto-refresh every 5m
          </span>
          <Button
            variant="ghost"
            size="sm"
            className="h-6 shrink-0 gap-1 px-1.5 text-2xs"
            onClick={handleRefresh}
            disabled={isRefreshing}
          >
            <RefreshCw
              className={cn('size-3', isRefreshing && 'animate-spin')}
            />
            Refresh
          </Button>
        </div>

        {statusLoading && !hasAnyBackend ? (
          <LoadingLine label="Checking installed backends…" />
        ) : null}

        {!statusLoading && !hasAnyBackend ? (
          <InlineStatus>
            No AI backends with usage are installed and signed in. Install and
            log in to Claude, Codex, Grok, or OpenCode Go to see limits here.
          </InlineStatus>
        ) : null}

        {hasAnyBackend ? <UsageChartLegend /> : null}
      </div>

      {showClaude ? (
        <UsageCard
          title="Claude"
          Icon={ClaudeIcon}
          plan={claudePlan}
          anchorId="pref-usage-section-claude"
        >
          {renderClaude()}
        </UsageCard>
      ) : null}

      {showCodex ? (
        <UsageCard
          title="Codex"
          Icon={CodexIcon}
          plan={codexPlan}
          anchorId="pref-usage-section-codex"
        >
          {renderCodex()}
        </UsageCard>
      ) : null}

      {showGrok ? (
        <UsageCard
          title="Grok"
          Icon={GrokIcon}
          plan={grokPlan}
          anchorId="pref-usage-section-grok"
        >
          {renderGrok()}
        </UsageCard>
      ) : null}

      {showOpencode ? (
        <UsageCard
          title="OpenCode"
          Icon={OpenCodeIcon}
          plan="Go"
          anchorId="pref-usage-section-opencode"
        >
          {opencodeUsage.data ? (
            <UsageWindows
              nowMs={nowMs}
              primary={[
                {
                  key: 'session',
                  label: sessionLabel(
                    opencodeUsage.data.session.limitWindowSeconds
                  ),
                  usage: opencodeUsage.data.session,
                },
                {
                  key: 'weekly',
                  label: 'Weekly',
                  usage: opencodeUsage.data.weekly,
                },
              ]}
              secondary={[
                {
                  key: 'monthly',
                  label: 'Monthly',
                  usage: opencodeUsage.data.monthly,
                },
              ]}
            />
          ) : (
            <ErrorLine
              message={opencodeErrorMessage}
              onRetry={() => opencodeUsage.refetch()}
            />
          )}
        </UsageCard>
      ) : null}

      <TokenCostCard />
    </div>
  )
}
