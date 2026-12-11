import type { ForwardRefExoticComponent, RefAttributes } from 'react'
import type { LucideProps } from '@/components/icons/reicon'
import { BetaBadge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'
import { ClaudeIcon } from '@/components/icons/ClaudeIcon'
import { CodexIcon } from '@/components/icons/CodexIcon'
import { OpenCodeIcon } from '@/components/icons/OpenCodeIcon'
import { CursorIcon } from '@/components/icons/CursorIcon'
import { PiIcon } from '@/components/icons/PiIcon'
import { CommandCodeIcon } from '@/components/icons/CommandCodeIcon'
import { GrokIcon } from '@/components/icons/GrokIcon'
import { KimiIcon } from '@/components/icons/KimiIcon'
import { DevinIcon } from '@/components/icons/DevinIcon'
import { AntigravityIcon } from '@/components/icons/AntigravityIcon'
import { MuseIcon } from '@/components/icons/MuseIcon'
import { KiroIcon } from '@/components/icons/KiroIcon'
import { CopilotIcon } from '@/components/icons/CopilotIcon'
import type { CliBackend } from '@/types/preferences'

export type BackendIconComponent = ForwardRefExoticComponent<
  LucideProps & RefAttributes<SVGSVGElement>
>

export function getBackendIcon(backend: CliBackend): BackendIconComponent {
  switch (backend) {
    case 'claude':
      return ClaudeIcon
    case 'codex':
      return CodexIcon
    case 'opencode':
      return OpenCodeIcon
    case 'cursor':
      return CursorIcon
    case 'pi':
      return PiIcon
    case 'commandcode':
      return CommandCodeIcon
    case 'grok':
      return GrokIcon
    case 'kimi':
      return KimiIcon
    case 'devin':
      return DevinIcon
    case 'antigravity':
      return AntigravityIcon
    case 'muse':
      return MuseIcon
    case 'kiro':
      return KiroIcon
    case 'copilot':
      return CopilotIcon
  }
}

export function getBackendLabel(backend: CliBackend): string {
  switch (backend) {
    case 'claude':
      return 'Claude'
    case 'codex':
      return 'Codex'
    case 'opencode':
      return 'OpenCode'
    case 'cursor':
      return 'Cursor'
    case 'pi':
      return 'PI'
    case 'commandcode':
      return 'Command Code'
    case 'grok':
      return 'Grok'
    case 'kimi':
      return 'Kimi Code'
    case 'devin':
      return 'Devin'
    case 'antigravity':
      return 'Antigravity CLI'
    case 'muse':
      return 'Muse'
    case 'kiro':
      return 'Kiro'
    case 'copilot':
      return 'Copilot'
  }
}

export function isBetaBackend(backend: CliBackend): boolean {
  return (
    backend === 'antigravity' ||
    backend === 'muse' ||
    backend === 'devin' ||
    backend === 'kiro' ||
    backend === 'copilot'
  )
}

export function getBackendPlainLabel(backend: CliBackend): string {
  return isBetaBackend(backend)
    ? `${getBackendLabel(backend)} (Beta)`
    : getBackendLabel(backend)
}

export function BackendLabel({
  backend,
  className,
  badgeClassName,
}: {
  backend: CliBackend
  className?: string
  badgeClassName?: string
}) {
  const label = getBackendLabel(backend)

  if (!isBetaBackend(backend)) return <span className={className}>{label}</span>

  return (
    <span className={cn('inline-flex items-center gap-1.5', className)}>
      <span>{label}</span>
      <BetaBadge className={badgeClassName} />
    </span>
  )
}
