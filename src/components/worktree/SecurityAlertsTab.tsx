import { useCallback, useMemo } from 'react'
import { Loader2, AlertCircle } from '@/components/icons/reicon'
import { isGhAuthError } from '@/services/github'
import { ForgeCliAuthError } from '@/components/shared/ForgeCliAuthError'
import { ScrollArea } from '@/components/ui/scroll-area'
import { SecurityAlertItem, AdvisoryItem } from './NewWorktreeItems'
import { BulkInvestigateBar } from './BulkInvestigateBar'
import type { GetContextLinkMatches } from './ContextLinkBadge'
import type { ContextLinkMatch } from '@/hooks/useContextLinkUsage'
import { SelectAllControl } from './ItemSelectCheckbox'
import { useMultiSelect } from './hooks/useMultiSelect'
import { ListGroupHeader, ListToolbar, OpenAllToggle } from './compact-list'
import type { DependabotAlert, RepositoryAdvisory } from '@/types/github'

const ALERT_STATE_LABELS: Record<string, string> = {
  open: 'Open',
  dismissed: 'Dismissed',
  fixed: 'Fixed',
  auto_dismissed: 'Auto-Dismissed',
}

const ADVISORY_STATE_LABELS: Record<string, string> = {
  published: 'Published',
  triage: 'Triage',
  draft: 'Draft',
  closed: 'Closed',
}

export type SecuritySelection =
  | { kind: 'alert'; alert: DependabotAlert }
  | { kind: 'advisory'; advisory: RepositoryAdvisory }

export interface SecurityAlertsTabProps {
  searchQuery: string
  setSearchQuery: (query: string) => void
  includeClosed: boolean
  setIncludeClosed: (include: boolean) => void
  alerts: DependabotAlert[]
  isLoading: boolean
  isRefetching: boolean
  error: Error | null
  onRefresh: () => void
  selectedIndex: number
  setSelectedIndex: (index: number) => void
  onSelectAlert: (alert: DependabotAlert, background?: boolean) => void
  onInvestigateAlert: (alert: DependabotAlert, background?: boolean) => void
  onPreviewAlert: (alert: DependabotAlert) => void
  creatingFromNumber: number | null
  searchInputRef: React.RefObject<HTMLInputElement | null>
  onGhLogin: () => void
  isGhInstalled: boolean
  // Repository advisories
  filteredAdvisories: RepositoryAdvisory[]
  isLoadingAdvisories: boolean
  isRefetchingAdvisories: boolean
  onSelectAdvisory: (advisory: RepositoryAdvisory, background?: boolean) => void
  onInvestigateAdvisory: (
    advisory: RepositoryAdvisory,
    background?: boolean
  ) => void
  onPreviewAdvisory: (advisory: RepositoryAdvisory) => void
  creatingFromGhsaId: string | null
  onBulkInvestigateSecurity?: (
    items: SecuritySelection[]
  ) => void | Promise<void>
  isBulkInvestigating?: boolean
  getContextMatches?: GetContextLinkMatches
}

function alertKey(number: number) {
  return `alert:${number}`
}

function advisoryKey(ghsaId: string) {
  return `advisory:${ghsaId}`
}

export function SecurityAlertsTab({
  searchQuery,
  setSearchQuery,
  includeClosed,
  setIncludeClosed,
  alerts,
  isLoading,
  isRefetching,
  error,
  onRefresh,
  selectedIndex,
  setSelectedIndex,
  onSelectAlert,
  onInvestigateAlert,
  onPreviewAlert,
  creatingFromNumber,
  searchInputRef,
  onGhLogin,
  isGhInstalled,
  filteredAdvisories,
  isLoadingAdvisories,
  isRefetchingAdvisories,
  onSelectAdvisory,
  onInvestigateAdvisory,
  onPreviewAdvisory,
  creatingFromGhsaId,
  onBulkInvestigateSecurity,
  isBulkInvestigating = false,
  getContextMatches,
}: SecurityAlertsTabProps) {
  const selectableItems = useMemo(() => {
    const items: SecuritySelection[] = [
      ...alerts.map(alert => ({ kind: 'alert' as const, alert })),
      ...filteredAdvisories.map(advisory => ({
        kind: 'advisory' as const,
        advisory,
      })),
    ]
    return items
  }, [alerts, filteredAdvisories])

  const getKey = useCallback((item: SecuritySelection) => {
    return item.kind === 'alert'
      ? alertKey(item.alert.number)
      : advisoryKey(item.advisory.ghsaId)
  }, [])

  const multi = useMultiSelect(selectableItems, getKey, selectedIndex)
  const matchesByKey = useMemo(() => {
    const map = new Map<string, ContextLinkMatch[]>()
    if (!getContextMatches) return map
    for (const alert of alerts) {
      map.set(
        alertKey(alert.number),
        getContextMatches({ type: 'security', id: alert.number })
      )
    }
    for (const advisory of filteredAdvisories) {
      map.set(
        advisoryKey(advisory.ghsaId),
        getContextMatches({ type: 'advisory', id: advisory.ghsaId })
      )
    }
    return map
  }, [alerts, filteredAdvisories, getContextMatches])

  const handleBulkInvestigate = useCallback(async () => {
    if (!onBulkInvestigateSecurity || multi.selectedItems.length < 1) return
    await onBulkInvestigateSecurity(multi.selectedItems)
    multi.clear()
  }, [onBulkInvestigateSecurity, multi])

  const hasItems = alerts.length > 0 || filteredAdvisories.length > 0

  return (
    <div className="flex flex-col flex-1 min-h-0" onKeyDown={multi.onKeyDown}>
      <ListToolbar
        searchInputRef={searchInputRef}
        searchQuery={searchQuery}
        setSearchQuery={setSearchQuery}
        placeholder="Search alerts by #number, package, CVE, or GHSA ID..."
        onRefresh={onRefresh}
        isRefreshing={isRefetching || isRefetchingAdvisories}
        refreshLabel="Refresh security data"
      >
        <OpenAllToggle
          includeClosed={includeClosed}
          setIncludeClosed={setIncludeClosed}
          ariaLabel="Alert state"
          allTitle="Include resolved alerts"
        />
        {!isLoading && !isLoadingAdvisories && !error && hasItems && (
          <SelectAllControl
            id="select-all-security"
            allChecked={multi.allVisibleChecked}
            someChecked={multi.someVisibleChecked}
            onToggleAll={multi.toggleAllVisible}
            ariaLabel="Select all visible security items"
            showSeparator={false}
          />
        )}
      </ListToolbar>

      <ScrollArea className="flex-1">
        {isLoading && isLoadingAdvisories && (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Loading security data...
            </span>
          </div>
        )}

        {error &&
          (isGhAuthError(error) ? (
            <ForgeCliAuthError
              provider="github"
              onLogin={onGhLogin}
              isCliInstalled={isGhInstalled}
            />
          ) : (
            <div className="flex flex-col items-center justify-center py-8 px-4 text-center">
              <AlertCircle className="h-5 w-5 text-destructive mb-2" />
              <span className="text-sm text-muted-foreground">
                {error.message || 'Failed to load security alerts'}
              </span>
            </div>
          ))}

        {!isLoading &&
          !isLoadingAdvisories &&
          !error &&
          alerts.length === 0 &&
          filteredAdvisories.length === 0 && (
            <div className="flex items-center justify-center py-8">
              <span className="text-sm text-muted-foreground">
                {searchQuery
                  ? 'No alerts or advisories match your search'
                  : 'No open security alerts or advisories found'}
              </span>
            </div>
          )}

        {!isLoading && !error && alerts.length > 0 && (
          <div className="px-2 py-1">
            <div className="px-2 py-1.5 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
              Dependabot Alerts
            </div>
            {alerts.map((alert, index) => {
              const showStateHeader =
                index === 0 || alert.state !== alerts[index - 1]?.state
              const key = alertKey(alert.number)
              return (
                <div key={alert.number}>
                  {showStateHeader && (
                    <ListGroupHeader
                      label={ALERT_STATE_LABELS[alert.state] ?? alert.state}
                    />
                  )}
                  <SecurityAlertItem
                    alert={alert}
                    index={index}
                    isSelected={index === selectedIndex}
                    isCreating={creatingFromNumber === alert.number}
                    contextMatches={matchesByKey.get(key)}
                    isChecked={multi.isChecked(key)}
                    onCheckedChange={checked => multi.toggle(key, checked)}
                    onMouseEnter={() => setSelectedIndex(index)}
                    onClick={bg => onSelectAlert(alert, bg)}
                    onInvestigate={bg => onInvestigateAlert(alert, bg)}
                    onPreview={() => onPreviewAlert(alert)}
                  />
                </div>
              )
            })}
          </div>
        )}

        {!isLoadingAdvisories && filteredAdvisories.length > 0 && (
          <div className="px-2 py-1">
            <div className="px-2 py-1.5 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
              Repository Advisories
            </div>
            {filteredAdvisories.map((advisory, index) => {
              const combinedIndex = alerts.length + index
              const showStateHeader =
                index === 0 ||
                advisory.state !== filteredAdvisories[index - 1]?.state
              const key = advisoryKey(advisory.ghsaId)
              return (
                <div key={advisory.ghsaId}>
                  {showStateHeader && (
                    <ListGroupHeader
                      label={
                        ADVISORY_STATE_LABELS[advisory.state] ?? advisory.state
                      }
                    />
                  )}
                  <AdvisoryItem
                    advisory={advisory}
                    index={combinedIndex}
                    isSelected={combinedIndex === selectedIndex}
                    isCreating={creatingFromGhsaId === advisory.ghsaId}
                    contextMatches={matchesByKey.get(key)}
                    isChecked={multi.isChecked(key)}
                    onCheckedChange={checked => multi.toggle(key, checked)}
                    onMouseEnter={() => setSelectedIndex(combinedIndex)}
                    onClick={bg => onSelectAdvisory(advisory, bg)}
                    onInvestigate={bg => onInvestigateAdvisory(advisory, bg)}
                    onPreview={() => onPreviewAdvisory(advisory)}
                  />
                </div>
              )
            })}
          </div>
        )}
      </ScrollArea>

      {multi.showBulkBar && onBulkInvestigateSecurity && (
        <BulkInvestigateBar
          count={multi.checkedCount}
          isLoading={isBulkInvestigating}
          noun={multi.checkedCount === 1 ? 'item' : 'items'}
          onClear={multi.clear}
          onInvestigate={() => void handleBulkInvestigate()}
        />
      )}
    </div>
  )
}
