import { FileCode, Package, ShieldAlert } from '@/components/icons/reicon'
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from '@/components/chat/message-thread-context-menu'
import { cn } from '@/lib/utils'
import type { DependabotAlert, RepositoryAdvisory } from '@/types/github'

const SEVERITY_COLORS: Record<string, string> = {
  critical: 'bg-destructive/15 text-destructive border-destructive/30',
  high: 'bg-warning/15 text-warning border-warning/30',
  medium: 'bg-warning/15 text-warning border-warning/30',
  low: 'bg-info/15 text-info border-info/30',
}

const SECURITY_ALERT_STATE_COLORS: Record<string, string> = {
  open: 'text-destructive',
  fixed: 'text-success',
  dismissed: 'text-muted-foreground',
  auto_dismissed: 'text-muted-foreground',
}

export const ADVISORY_STATE_COLORS: Record<string, string> = {
  published: 'text-warning',
  closed: 'text-success',
  draft: 'text-muted-foreground',
  triage: 'text-warning',
}

export function SecurityAlertContent({ alert }: { alert: DependabotAlert }) {
  const severityClass =
    SEVERITY_COLORS[alert.severity] ??
    'bg-muted text-muted-foreground border-border'

  const stateLabel =
    alert.state === 'auto_dismissed' ? 'Auto-dismissed' : alert.state

  return (
    <>
      {/* Header */}
      <div className="flex items-start gap-3">
        <ShieldAlert className="h-5 w-5 mt-0.5 flex-shrink-0 text-warning" />
        <div className="min-w-0 flex-1 mt-0.5">
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <span>opened on {formatDateShort(alert.createdAt)}</span>
          </div>
        </div>
      </div>

      {/* Severity badge */}
      <div className="flex items-center gap-3">
        <span
          className={cn(
            'px-3 py-1 text-sm font-semibold rounded-md border capitalize',
            severityClass
          )}
        >
          {alert.severity}
        </span>
        <span
          className={cn(
            'text-sm font-medium capitalize',
            SECURITY_ALERT_STATE_COLORS[alert.state] ?? 'text-muted-foreground'
          )}
        >
          {stateLabel}
        </span>
      </div>

      {/* Details */}
      <div className="border border-border rounded-lg overflow-hidden">
        <div className="px-4 py-2.5 bg-muted/50 border-b border-border">
          <span className="text-sm font-medium">Advisory Details</span>
        </div>
        <div className="px-4 py-3 space-y-3">
          {/* Summary */}
          <p className="text-sm">{alert.summary}</p>

          {/* Advisory IDs */}
          <div className="flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-muted-foreground">
            <span>
              <span className="font-medium text-foreground">GHSA:</span>{' '}
              {alert.ghsaId}
            </span>
            {alert.cveId && (
              <span>
                <span className="font-medium text-foreground">CVE:</span>{' '}
                {alert.cveId}
              </span>
            )}
          </div>

          {/* Package info */}
          <div className="flex flex-col gap-1.5 text-sm">
            <div className="flex items-center gap-2">
              <Package className="h-3.5 w-3.5 text-muted-foreground flex-shrink-0" />
              <span className="text-muted-foreground">Package:</span>
              <code className="bg-muted px-1.5 py-0.5 rounded font-mono text-xs">
                {alert.packageName}
              </code>
              <span className="text-xs text-muted-foreground">
                ({alert.packageEcosystem})
              </span>
            </div>
            <div className="flex items-center gap-2">
              <FileCode className="h-3.5 w-3.5 text-muted-foreground flex-shrink-0" />
              <span className="text-muted-foreground">Manifest:</span>
              <code className="bg-muted px-1.5 py-0.5 rounded font-mono text-xs">
                {alert.manifestPath}
              </code>
            </div>
          </div>
        </div>
      </div>
    </>
  )
}

export function AdvisoryContent({
  advisory,
}: {
  advisory: RepositoryAdvisory
}) {
  const severityClass =
    SEVERITY_COLORS[advisory.severity] ??
    'bg-muted text-muted-foreground border-border'

  return (
    <>
      {/* Header */}
      <div className="flex items-start gap-3">
        <ShieldAlert className="h-5 w-5 mt-0.5 flex-shrink-0 text-warning" />
        <div className="min-w-0 flex-1 mt-0.5">
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            {advisory.authorLogin && <span>{advisory.authorLogin}</span>}
            <span>created on {formatDateShort(advisory.createdAt)}</span>
          </div>
        </div>
      </div>

      {/* Severity badge */}
      <div className="flex items-center gap-3">
        <span
          className={cn(
            'px-3 py-1 text-sm font-semibold rounded-md border capitalize',
            severityClass
          )}
        >
          {advisory.severity}
        </span>
        <span
          className={cn(
            'text-sm font-medium capitalize',
            ADVISORY_STATE_COLORS[advisory.state] ?? 'text-muted-foreground'
          )}
        >
          {advisory.state}
        </span>
      </div>

      {/* Details */}
      <div className="border border-border rounded-lg overflow-hidden">
        <div className="px-4 py-2.5 bg-muted/50 border-b border-border">
          <span className="text-sm font-medium">Advisory Details</span>
        </div>
        <div className="px-4 py-3 space-y-3">
          <p className="text-sm">{advisory.summary}</p>

          <div className="flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-muted-foreground">
            <span>
              <span className="font-medium text-foreground">GHSA:</span>{' '}
              {advisory.ghsaId}
            </span>
            {advisory.cveId && (
              <span>
                <span className="font-medium text-foreground">CVE:</span>{' '}
                {advisory.cveId}
              </span>
            )}
          </div>

          {advisory.description && (
            <div className="pt-2">
              <MessageThreadContextMenu
                messageText={advisory.description}
                copyMessageLabel="Copy text"
              >
                <div>
                  <Markdown compact className="text-sm">
                    {advisory.description}
                  </Markdown>
                </div>
              </MessageThreadContextMenu>
            </div>
          )}
        </div>
      </div>

      {/* Vulnerabilities */}
      {advisory.vulnerabilities.length > 0 && (
        <div className="space-y-3">
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Package className="h-4 w-4" />
            <span>
              {advisory.vulnerabilities.length} affected package
              {advisory.vulnerabilities.length !== 1 && 's'}
            </span>
          </div>
          {advisory.vulnerabilities.map(vuln => (
            <div
              key={`vuln:${vuln.packageName}:${vuln.packageEcosystem}:${vuln.vulnerableVersionRange ?? ''}`}
              className="border border-border rounded-lg overflow-hidden"
            >
              <div className="px-4 py-2.5 bg-muted/50 border-b border-border">
                <div className="flex items-center gap-2">
                  <code className="bg-muted px-1.5 py-0.5 rounded font-mono text-xs">
                    {vuln.packageName}
                  </code>
                  <span className="text-xs text-muted-foreground">
                    ({vuln.packageEcosystem})
                  </span>
                </div>
              </div>
              <div className="px-4 py-2.5 space-y-1 text-sm">
                {vuln.vulnerableVersionRange && (
                  <div className="flex items-center gap-2">
                    <span className="text-muted-foreground">Vulnerable:</span>
                    <code className="bg-muted px-1.5 py-0.5 rounded font-mono text-xs">
                      {vuln.vulnerableVersionRange}
                    </code>
                  </div>
                )}
                {vuln.patchedVersions && (
                  <div className="flex items-center gap-2">
                    <span className="text-muted-foreground">Patched:</span>
                    <code className="bg-muted px-1.5 py-0.5 rounded font-mono text-xs">
                      {vuln.patchedVersions}
                    </code>
                  </div>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </>
  )
}

function formatDateShort(dateStr: string): string {
  const date = new Date(dateStr)
  if (isNaN(date.getTime())) return dateStr
  return date.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  })
}
