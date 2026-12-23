import React, { useCallback, useState } from 'react'
import { invokeForOptionalServer } from '@/lib/transport'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import { DEFAULT_OPINIONATED_AUTO_UPDATE } from '@/types/preferences'
import {
  Download,
  Loader2,
  RefreshCw,
  Trash2,
  Copy,
  Check,
} from '@/components/icons/reicon'
import { copyToClipboard } from '@/lib/clipboard'
import { isNewerVersion } from '@/lib/version-utils'
import { toast } from 'sonner'
import { SettingsSection } from '../SettingsSection'
import {
  ExtensionDetail,
  ExtensionGroup,
  ExtensionLink,
  ExtensionRow,
} from '../ExtensionRow'

interface UsageStep {
  label?: string
  command?: string
  note?: string
}

interface PluginDefinition {
  id: string
  name: string
  description: string
  githubUrl: string
  usage: UsageStep[]
  scope: 'system-wide' | 'ai-backends' | 'claude-cli'
  backends: string[]
}

const PLUGINS: PluginDefinition[] = [
  {
    id: 'rtk',
    name: 'RTK',
    description:
      'CLI proxy that reduces LLM token consumption by 60-90% on common dev commands. Filters and compresses command outputs before they reach your AI assistant.',
    githubUrl: 'https://github.com/rtk-ai/rtk',
    scope: 'system-wide',
    backends: ['Claude', 'Codex', 'OpenCode', 'Cursor', 'all CLIs'],
    usage: [
      {
        note: "On Linux and macOS, installs through RTK's documented curl installer into ~/.local/bin.",
      },
      {
        note: 'Runs transparently — once installed, use your normal CLI commands (git, npm, docker, cargo, etc.) and RTK auto-rewrites them to token-optimized versions.',
      },
      {
        label: 'Verify hooks active',
        command: 'rtk status',
      },
      {
        label: 'Re-run setup if hooks missing',
        command: 'rtk init -g',
      },
      {
        label: 'Configure filters per-command',
        command: 'rtk config',
      },
    ],
  },
  {
    id: 'caveman',
    name: 'Caveman',
    description:
      'Cross-backend skill/plugin that reduces output tokens by ~65-75% through terse, caveman-style communication while maintaining technical accuracy.',
    githubUrl: 'https://github.com/JuliusBrussee/caveman',
    scope: 'ai-backends',
    backends: [
      'Claude',
      'Codex',
      'OpenCode',
      'Cursor',
      'Pi',
      'Command Code',
      'Grok',
    ],
    usage: [
      {
        note: "On Linux and macOS, installs through Caveman's documented curl installer. Jean then mirrors skills into each backend's CLI path (including ~/.grok/skills for Grok) plus Jean-global mirrors.",
      },
      {
        note: 'Claude and OpenCode can auto-activate. Codex and Cursor expose skills for per-session activation with /caveman; Cursor also gets an always-on rule when the installer can write one.',
      },
      {
        label: 'Switch intensity level',
        command: '/caveman lite|full|ultra',
      },
      {
        label: 'Disable',
        command: 'stop caveman',
      },
      {
        label: 'Specialized commands',
        command: '/caveman-commit, /caveman-review, /caveman-compress',
      },
    ],
  },
  {
    id: 'superpowers',
    name: 'Superpowers',
    description:
      'Cross-backend skill pack. Adds brainstorming, TDD, systematic debugging, code review, plan writing/execution, parallel agent dispatch, and git worktree workflows.',
    githubUrl: 'https://github.com/obra/superpowers',
    scope: 'ai-backends',
    backends: [
      'Claude',
      'Codex',
      'OpenCode',
      'Cursor',
      'Pi',
      'Command Code',
      'Grok',
    ],
    usage: [
      {
        note: 'Installs through Claude when available, then mirrors Superpowers skills into each backend CLI path (including ~/.grok/skills for Grok) plus Jean-global mirrors. Without Claude, Jean fetches the Superpowers repo directly.',
      },
      {
        label: 'Brainstorm a feature',
        command: '/superpowers:brainstorm',
      },
      {
        label: 'Write an implementation plan',
        command: '/superpowers:writing-plans',
      },
      {
        label: 'Execute a plan',
        command: '/superpowers:executing-plans',
      },
      {
        label: 'Request code review',
        command: '/superpowers:requesting-code-review',
      },
    ],
  },
  {
    id: 'pstack',
    name: 'pstack',
    description:
      "Poteto's cross-backend engineering skill pack. Adds Poteto Mode, architecture and investigation workflows, TDD, concise writing, verification, and focused parallel work.",
    githubUrl: 'https://github.com/michael-denyer/pstack-claude',
    scope: 'ai-backends',
    backends: [
      'Claude',
      'Codex',
      'OpenCode',
      'Cursor',
      'Pi',
      'Command Code',
      'Grok',
    ],
    usage: [
      {
        note: 'Uses the pstack-claude port of the Cursor pstack. Claude and Codex get the native pstack@pstack-claude plugin (skills, routing hook; Claude also gets subagents, Codex asks you to trust the hook via /hooks). Other backends, and Codex if its plugin install fails, get the skills copied into each backend path and Jean-global mirror, without setup-pstack.',
      },
      {
        label: 'Start rigorous engineering mode',
        command: '/poteto-mode',
      },
    ],
  },
  {
    id: 'tstack',
    name: 'tstack',
    description:
      "Theo's everyday engineering skill pack. Adds full send and full stop, council multi-model review, file a PR, babysit a PR, takeover, and modernize.",
    githubUrl: 'https://github.com/t3dotgg/tstack',
    scope: 'ai-backends',
    backends: [
      'Claude',
      'Codex',
      'OpenCode',
      'Cursor',
      'Pi',
      'Command Code',
      'Grok',
    ],
    usage: [
      {
        note: 'Installs the upstream t3dotgg/tstack skills as-is into each backend path and the Jean-global mirror. Some skills mention T3 Code tools (watch_pull_request, delegate_task) and fall back to gh or native tools elsewhere.',
      },
      {
        label: 'Ship a change through merge',
        command: 'full send',
      },
      {
        label: 'Stop when the PR is ready to merge',
        command: 'full stop',
      },
      {
        label: 'Multi-model review',
        command: 'council',
      },
      {
        label: 'File a short PR',
        command: 'file a PR',
      },
      {
        label: 'Watch CI and review bots',
        command: 'babysit',
      },
      {
        label: "Finish someone else's PR",
        command: 'take over',
      },
      {
        label: 'Rebase an old PR',
        command: 'modernize',
      },
    ],
  },
  {
    id: 'security-audit',
    name: 'Security Audit',
    description:
      "Cloudflare's source-first security audit skill. It maps trust boundaries, hunts by coverage, checks each candidate with a fresh verifier, and writes structured findings.",
    githubUrl: 'https://github.com/cloudflare/security-audit-skill',
    scope: 'ai-backends',
    backends: [
      'Claude',
      'Codex',
      'OpenCode',
      'Cursor',
      'Pi',
      'Command Code',
      'Grok',
    ],
    usage: [
      {
        note: 'Installs the upstream cloudflare/security-audit-skill pack as-is into each backend path and the Jean-global mirror. A full audit needs Node.js for the findings validators. The skill runs target code only inside an OS sandbox. Without that sandbox it keeps the lead as needs_validation.',
      },
      {
        label: 'Audit a codebase',
        command: 'security audit this codebase',
      },
      {
        label: 'Review one area',
        command: 'find security vulnerabilities in ./src',
      },
    ],
  },
]

interface PluginStatus {
  installed: boolean
  version: string | null
  install_supported?: boolean
  unsupported_reason?: string
  backends?: BackendPluginStatus[]
  latest_version?: string | null
  installed_version?: string | null
}

interface BackendPluginStatus {
  id: string
  label: string
  installed: boolean
}

// The backend reports `installed` only when every detected CLI has the pack.
// A pack that some backends have is still present (shown as Partial).
function isPluginPresent(status: PluginStatus): boolean {
  return (
    status.installed ||
    (status.backends?.some(backend => backend.installed) ?? false)
  )
}

function PluginCard({ plugin }: { plugin: PluginDefinition }) {
  const [status, setStatus] = useState<PluginStatus | null>(null)
  const [checking, setChecking] = useState(true)
  const [installing, setInstalling] = useState(false)
  const [uninstalling, setUninstalling] = useState(false)
  const serverId = useOptionalSettingsTargetServerId()
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const autoUpdateIds =
    preferences?.opinionated_auto_update ?? DEFAULT_OPINIONATED_AUTO_UPDATE
  const autoUpdate = autoUpdateIds.includes(plugin.id)

  const handleAutoUpdateChange = useCallback(
    (enabled: boolean) => {
      const others = autoUpdateIds.filter(id => id !== plugin.id)
      patchPreferences.mutate({
        opinionated_auto_update: enabled ? [...others, plugin.id] : others,
      })
    },
    [autoUpdateIds, patchPreferences, plugin.id]
  )

  const checkStatus = useCallback(async () => {
    setChecking(true)
    try {
      const result = await invokeForOptionalServer<PluginStatus>(
        serverId,
        'check_opinionated_plugin_status',
        { pluginName: plugin.id }
      )
      setStatus(result)
    } catch {
      setStatus({ installed: false, version: null })
    } finally {
      setChecking(false)
    }
  }, [plugin.id, serverId])

  React.useEffect(() => {
    checkStatus()
  }, [checkStatus])

  const handleInstall = useCallback(async () => {
    setInstalling(true)
    const toastId = toast.loading(`Installing ${plugin.name}...`)

    try {
      const message = await invokeForOptionalServer<string>(
        serverId,
        'install_opinionated_plugin',
        {
          pluginName: plugin.id,
        }
      )
      toast.success(message, { id: toastId })
    } catch (error) {
      toast.error(`Failed to install ${plugin.name}: ${error}`, {
        id: toastId,
      })
    } finally {
      setInstalling(false)
      await checkStatus()
    }
  }, [plugin.id, plugin.name, checkStatus, serverId])

  const present = status ? isPluginPresent(status) : false
  const hasMissingBackend =
    plugin.scope === 'ai-backends' &&
    (status?.backends?.some(backend => !backend.installed) ?? false)
  const statusLabel = hasMissingBackend ? 'Partial' : 'Installed'
  const installUnsupported = status?.install_supported === false
  const canUninstall = plugin.scope === 'ai-backends'
  const busy = installing || uninstalling
  // Skill packs report covered backends in `version`, and their release in
  // `installed_version`; system-wide tools report their release in `version`.
  const installedVersion =
    plugin.scope === 'ai-backends' ? status?.installed_version : status?.version
  const versionParts = [
    installedVersion ? `v${installedVersion.replace(/^v/, '')}` : null,
    plugin.scope === 'ai-backends' ? status?.version : null,
  ].filter(Boolean)
  const versionText =
    present && versionParts.length > 0 ? ` (${versionParts.join(' · ')})` : null
  const updateVersion =
    present &&
    installedVersion &&
    status?.latest_version &&
    isNewerVersion(status.latest_version, installedVersion)
      ? status.latest_version
      : null

  const handleUninstall = useCallback(async () => {
    setUninstalling(true)
    const toastId = toast.loading(`Uninstalling ${plugin.name}...`)

    try {
      const message = await invokeForOptionalServer<string>(
        serverId,
        'uninstall_opinionated_plugin',
        {
          pluginName: plugin.id,
        }
      )
      toast.success(message, { id: toastId })
    } catch (error) {
      toast.error(`Failed to uninstall ${plugin.name}: ${error}`, {
        id: toastId,
      })
    } finally {
      setUninstalling(false)
      await checkStatus()
    }
  }, [plugin.id, plugin.name, checkStatus, serverId])

  return (
    <ExtensionRow
      name={plugin.name}
      status={
        checking ? null : present ? (
          <Badge
            variant="success"
            title={`${statusLabel}${versionText ?? ''}`}
            className="w-auto min-w-0 max-w-full shrink justify-start gap-1 overflow-hidden"
          >
            <span className="shrink-0">{statusLabel}</span>
            {versionText && (
              <span className="min-w-0 truncate">{versionText}</span>
            )}
          </Badge>
        ) : (
          <Badge variant="subtle" className="max-w-full shrink">
            <span className="truncate">
              {installUnsupported ? 'Unsupported' : 'Not installed'}
            </span>
          </Badge>
        )
      }
      actions={
        checking ? (
          <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
        ) : present ? (
          <>
            {!installUnsupported && (
              <Tooltip>
                <TooltipTrigger asChild>
                  <label className="flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground">
                    <Switch
                      checked={autoUpdate}
                      onCheckedChange={handleAutoUpdateChange}
                      aria-label={`Auto-update ${plugin.name}`}
                    />
                    Auto
                  </label>
                </TooltipTrigger>
                <TooltipContent className="max-w-72">
                  {installedVersion
                    ? `Jean installs new ${plugin.name} releases by itself (checked every hour).`
                    : `Jean installs ${plugin.name} again from upstream once a day.`}
                </TooltipContent>
              </Tooltip>
            )}
            <Button
              variant="ghost"
              size="sm"
              aria-label={`Refresh ${plugin.name} status`}
              onClick={checkStatus}
              disabled={busy}
            >
              <RefreshCw className="h-4 w-4" />
            </Button>
            {updateVersion && (
              <Button
                size="sm"
                onClick={handleInstall}
                disabled={busy}
                className="flex-1 sm:flex-none"
              >
                {installing ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Download className="h-4 w-4" />
                )}
                Update to v{updateVersion}
              </Button>
            )}
            {plugin.scope === 'ai-backends' && !updateVersion && (
              <Button
                variant={hasMissingBackend ? 'default' : 'outline'}
                size="sm"
                onClick={handleInstall}
                disabled={busy}
                className="flex-1 sm:flex-none"
              >
                {installing ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Download className="h-4 w-4" />
                )}
                {hasMissingBackend ? 'Reinstall' : 'Install again'}
              </Button>
            )}
            {canUninstall && (
              <Button
                variant="outline"
                size="sm"
                onClick={handleUninstall}
                disabled={busy}
                className="flex-1 sm:flex-none"
              >
                {uninstalling ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Trash2 className="h-4 w-4" />
                )}
                Uninstall
              </Button>
            )}
          </>
        ) : installUnsupported && status?.unsupported_reason ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <span className="inline-flex w-full cursor-not-allowed sm:w-auto">
                <Button
                  size="sm"
                  onClick={handleInstall}
                  disabled
                  className="pointer-events-none w-full sm:w-auto"
                >
                  Unsupported
                </Button>
              </span>
            </TooltipTrigger>
            <TooltipContent className="max-w-72">
              {status.unsupported_reason}
            </TooltipContent>
          </Tooltip>
        ) : (
          <Button
            size="sm"
            onClick={handleInstall}
            disabled={busy || installUnsupported}
            className="w-full sm:w-auto"
          >
            {installUnsupported ? null : installing ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Download className="h-4 w-4" />
            )}
            {installUnsupported ? 'Unsupported' : 'Install'}
          </Button>
        )
      }
    >
      <div className="space-y-1">
        <div className="text-2xs text-muted-foreground">
          Applies to:{' '}
          <span className="text-foreground/70">
            {plugin.backends.join(', ')}
          </span>
        </div>
        <p className="text-xs text-muted-foreground">{plugin.description}</p>
        {status?.unsupported_reason && (
          <p className="text-xs text-destructive">
            {status.unsupported_reason}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-3">
          <ExtensionLink url={plugin.githubUrl} label="GitHub" />
        </div>
      </div>

      {plugin.scope === 'ai-backends' && status?.backends && (
        <ExtensionDetail title="Backend status">
          <div className="grid gap-1.5">
            {status.backends.map(backend => (
              <div
                key={backend.id}
                className="flex items-center justify-between rounded-md bg-muted/40 px-2 py-1.5 text-xs"
              >
                <span className="text-foreground/80">{backend.label}</span>
                <Badge
                  variant={backend.installed ? 'secondary' : 'outline'}
                  className="text-xs"
                >
                  {backend.installed ? 'Installed' : 'Not installed'}
                </Badge>
              </div>
            ))}
          </div>
        </ExtensionDetail>
      )}

      {plugin.usage.length > 0 && (
        <ExtensionDetail title="How to use">
          <ul className="space-y-1.5">
            {plugin.usage.map(step => (
              <li
                key={step.command ?? step.label ?? step.note}
                className="text-xs text-muted-foreground space-y-1"
              >
                {step.note && <div>{step.note}</div>}
                {step.label && (
                  <div className="text-foreground/70">{step.label}:</div>
                )}
                {step.command && <CopyableCommand command={step.command} />}
              </li>
            ))}
          </ul>
        </ExtensionDetail>
      )}
    </ExtensionRow>
  )
}

function CopyableCommand({ command }: { command: string }) {
  const [copied, setCopied] = useState(false)
  const handleCopy = useCallback(async () => {
    try {
      await copyToClipboard(command)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      toast.error('Failed to copy')
    }
  }, [command])

  return (
    <div className="flex items-center gap-1 rounded bg-muted py-0.5 pl-2 pr-0.5">
      <code className="min-w-0 flex-1 select-all break-all font-mono text-2xs text-foreground">
        {command}
      </code>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="size-6 shrink-0"
        onClick={handleCopy}
        aria-label="Copy command"
      >
        {copied ? (
          <Check className="size-3.5" />
        ) : (
          <Copy className="size-3.5" />
        )}
      </Button>
    </div>
  )
}

const PLUGIN_SECTIONS: {
  scope: PluginDefinition['scope']
  title: string
}[] = [
  { scope: 'system-wide', title: 'System-wide (shell)' },
  { scope: 'ai-backends', title: 'AI backend skills' },
  { scope: 'claude-cli', title: 'Claude CLI plugin' },
]

export const OpinionatedPane: React.FC = () => {
  // Fixed order by name, so install state never moves a card.
  const sections = PLUGIN_SECTIONS.map(section => ({
    ...section,
    plugins: PLUGINS.filter(plugin => plugin.scope === section.scope).sort(
      (a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })
    ),
  })).filter(section => section.plugins.length > 0)

  return (
    <div className="space-y-10">
      <SettingsSection
        title="Recommended Plugins"
        description="Curated tools that enhance your development workflow across Jean AI backends."
        anchorId="pref-opinionated-section-recommended-plugins"
      >
        {sections.map(section => (
          <ExtensionGroup
            key={section.scope}
            id={`opinionated-plugins-${section.scope}`}
            title={section.title}
          >
            {section.plugins.map(plugin => (
              <PluginCard key={plugin.id} plugin={plugin} />
            ))}
          </ExtensionGroup>
        ))}
      </SettingsSection>
    </div>
  )
}
