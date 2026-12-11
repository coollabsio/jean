/**
 * CLI Reinstall Modal
 *
 * Simple modal for installing or updating a single CLI (Claude or GitHub).
 * Used from Advanced Settings when user wants to change CLI version.
 * Separate from OnboardingDialog which handles the combined first-time setup flow.
 *
 * Architecture:
 * - ClaudeCliReinstallModal: Calls ONLY useClaudeCliSetup (no duplicate listeners)
 * - GhCliReinstallModal: Calls ONLY useGhCliSetup (no duplicate listeners)
 * - CliReinstallModalUI: Shared UI component, receives setup as prop
 */

import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { CheckCircle2, Minus } from '@/components/icons/reicon'
import { toast } from 'sonner'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { useClaudeCliSetup } from '@/services/claude-cli'
import { useGhCliSetup } from '@/services/gh-cli'
import { useGlabCliSetup } from '@/services/glab-cli'
import { useTeaCliSetup } from '@/services/tea-cli'
import { FORGE_CLIS } from '@/services/forge-cli'
import { useCodexCliSetup } from '@/services/codex-cli'
import { useOpenCodeCliSetup } from '@/services/opencode-cli'
import { usePiCliSetup } from '@/services/pi-cli'
import { useCodeRabbitCliSetup } from '@/services/coderabbit-cli'
import { useCommandCodeCliSetup } from '@/services/commandcode-cli'
import { useGrokCliSetup } from '@/services/grok-cli'
import { useKimiCliSetup } from '@/services/kimi-cli'
import { useDevinCliSetup } from '@/services/devin-cli'
import { logger } from '@/lib/logger'
import { updateTargetLabel } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import { useUIStore } from '@/store/ui-store'
import {
  SetupState,
  InstallingState,
  ErrorState,
} from '@/components/onboarding/CliSetupComponents'

/**
 * Common interface for CLI setup objects (both hooks return compatible shapes)
 */
interface CliSetupInterface {
  status:
    | { installed?: boolean; version?: string | null; path?: string | null }
    | undefined
  versions: { version: string; prerelease: boolean }[]
  isVersionsLoading: boolean
  progress: { stage: string; message: string; percent: number } | null
  install: (
    version: string,
    options?: { onSuccess?: () => void; onError?: (error: Error) => void }
  ) => void
  checkManualVersion?: (version: string) => Promise<boolean>
  refetchStatus: () => void
}

interface ModalProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

type ModalStep = 'setup' | 'installing' | 'complete'

/**
 * Claude CLI specific modal - calls ONLY useClaudeCliSetup
 * This ensures only one event listener is active
 */
export function ClaudeCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <ClaudeCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function ClaudeCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useClaudeCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="claude"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

/**
 * GitHub CLI specific modal - calls ONLY useGhCliSetup
 * This ensures only one event listener is active
 */
export function GhCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return <GhCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
}

function GhCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useGhCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="gh"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

/**
 * GitLab CLI specific modal - calls ONLY useGlabCliSetup
 * This ensures only one event listener is active
 */
export function GlabCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <GlabCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function GlabCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useGlabCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="glab"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

/**
 * Gitea CLI specific modal - calls ONLY useTeaCliSetup
 * This ensures only one event listener is active
 */
export function TeaCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return <TeaCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
}

function TeaCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useTeaCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="tea"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

/**
 * Codex CLI specific modal - calls ONLY useCodexCliSetup
 * This ensures only one event listener is active
 */
export function CodexCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <CodexCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function CodexCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useCodexCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="codex"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

/**
 * OpenCode CLI specific modal - calls ONLY useOpenCodeCliSetup
 * This ensures only one event listener is active
 */
export function OpenCodeCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <OpenCodeCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function OpenCodeCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useOpenCodeCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="opencode"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

export function CodeRabbitCliReinstallModal({
  open,
  onOpenChange,
}: ModalProps) {
  if (!open) return null
  return (
    <CodeRabbitCliReinstallModalContent
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

function CodeRabbitCliReinstallModalContent({
  open,
  onOpenChange,
}: ModalProps) {
  const setup = useCodeRabbitCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="coderabbit"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

export function PiCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return <PiCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
}

function PiCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = usePiCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="pi"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

export function GrokCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <GrokCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function GrokCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useGrokCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="grok"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

export function KimiCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <KimiCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function KimiCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useKimiCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="kimi"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

export function DevinCliReinstallModal({ open, onOpenChange }: ModalProps) {
  if (!open) return null
  return (
    <DevinCliReinstallModalContent open={open} onOpenChange={onOpenChange} />
  )
}

function DevinCliReinstallModalContent({ open, onOpenChange }: ModalProps) {
  const setup = useDevinCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="devin"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

export function CommandCodeCliReinstallModal({
  open,
  onOpenChange,
}: ModalProps) {
  if (!open) return null
  return (
    <CommandCodeCliReinstallModalContent
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

function CommandCodeCliReinstallModalContent({
  open,
  onOpenChange,
}: ModalProps) {
  const setup = useCommandCodeCliSetup()
  return (
    <CliReinstallModalUI
      setup={setup}
      cliType="commandcode"
      open={open}
      onOpenChange={onOpenChange}
    />
  )
}

/**
 * Shared UI component - receives setup as prop, no hooks here
 */
interface CliReinstallModalUIProps {
  setup: CliSetupInterface
  cliType:
    | 'claude'
    | 'gh'
    | 'glab'
    | 'tea'
    | 'codex'
    | 'opencode'
    | 'pi'
    | 'coderabbit'
    | 'commandcode'
    | 'grok'
    | 'kimi'
    | 'devin'
  open: boolean
  onOpenChange: (open: boolean) => void
}

function CliReinstallModalUI({
  setup,
  cliType,
  open,
  onOpenChange,
}: CliReinstallModalUIProps) {
  const cliName =
    cliType === 'claude'
      ? 'Claude CLI'
      : cliType === 'codex'
        ? 'Codex CLI'
        : cliType === 'opencode'
          ? 'OpenCode CLI'
          : cliType === 'pi'
            ? 'PI CLI'
            : cliType === 'coderabbit'
              ? 'CodeRabbit CLI'
              : cliType === 'commandcode'
                ? 'Command Code CLI'
                : cliType === 'grok'
                  ? 'Grok CLI'
                  : cliType === 'kimi'
                    ? 'Kimi Code CLI'
                    : cliType === 'devin'
                      ? 'Devin CLI'
                      : FORGE_CLIS[cliType].name
  const target = updateTargetLabel(useOptionalSettingsTargetServerId())

  // Store setup in ref for stable callback reference
  const setupRef = useRef(setup)
  useEffect(() => {
    setupRef.current = setup
  }, [setup])

  const [selectedVersion, setSelectedVersion] = useState<string | null>(null)
  const [step, setStep] = useState<ModalStep>('setup')
  const [installError, setInstallError] = useState<Error | null>(null)
  const minimized = useUIStore(
    state =>
      state.minimizedCliUpdate?.kind === 'reinstall' &&
      state.minimizedCliUpdate.type === cliType
  )
  // Guard against double-invocation
  const isInstallingRef = useRef(false)
  const minimizedRef = useRef(minimized)
  useEffect(() => {
    minimizedRef.current = minimized
  }, [minimized])

  useEffect(() => {
    if (minimized && setup.progress) {
      useUIStore
        .getState()
        .updateMinimizedCliUpdateProgress(setup.progress.percent)
    }
  }, [minimized, setup.progress])

  // Filter to stable releases only
  const stableVersions = useMemo(
    () => setup.versions.filter(v => !v.prerelease),
    [setup.versions]
  )

  const latestStableVersion = stableVersions[0]?.version ?? null

  // Reset state when modal opens
  useEffect(() => {
    if (open) {
      queueMicrotask(() => {
        setStep('setup')
        setInstallError(null)
        setSelectedVersion(latestStableVersion)
        isInstallingRef.current = false
      })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  // Auto-select version when versions load
  useEffect(() => {
    if (open && !selectedVersion && latestStableVersion) {
      queueMicrotask(() => {
        setSelectedVersion(latestStableVersion)
      })
    }
  }, [open, selectedVersion, latestStableVersion])

  const handleInstall = useCallback(() => {
    logger.info('[CliReinstallModal] handleInstall called', {
      cliType,
      selectedVersion,
      isInstallingRef: isInstallingRef.current,
    })

    if (!selectedVersion) {
      logger.warn('[CliReinstallModal] No version selected, aborting')
      return
    }
    // Guard against double-invocation
    if (isInstallingRef.current) {
      logger.warn(
        '[CliReinstallModal] Already installing, aborting duplicate call'
      )
      return
    }
    isInstallingRef.current = true

    logger.info('[CliReinstallModal] Starting installation', {
      cliType,
      selectedVersion,
    })
    setStep('installing')
    setInstallError(null)

    setupRef.current.install(selectedVersion, {
      onSuccess: () => {
        logger.info('[CliReinstallModal] Installation succeeded', { cliType })
        isInstallingRef.current = false
        setupRef.current.refetchStatus()
        if (minimizedRef.current) {
          toast.success(
            `${cliName} (${target}) ${setupRef.current.status?.installed ? 'updated' : 'installed'} successfully`
          )
          onOpenChange(false)
        } else {
          setStep('complete')
        }
      },
      onError: error => {
        logger.error('[CliReinstallModal] Installation failed', {
          cliType,
          error,
        })
        isInstallingRef.current = false
        if (minimizedRef.current) {
          toast.error(
            `Failed to ${setupRef.current.status?.installed ? 'update' : 'install'} ${cliName} (${target})`,
            {
              description: error.message,
            }
          )
          onOpenChange(false)
        } else {
          setInstallError(error)
          setStep('setup')
        }
      },
    })
  }, [selectedVersion, cliType, cliName, target, onOpenChange])

  const handleMinimize = useCallback(() => {
    useUIStore.getState().setMinimizedCliUpdate({
      type: cliType,
      name: cliName,
      target,
      kind: 'reinstall',
      progress: setup.progress?.percent ?? 0,
    })
  }, [cliType, cliName, target, setup.progress?.percent])

  const handleComplete = useCallback(() => {
    onOpenChange(false)
  }, [onOpenChange])

  const isReinstall = setup.status?.installed

  return (
    <Dialog open={open && !minimized} onOpenChange={onOpenChange}>
      <DialogContent
        className="sm:max-w-[450px]"
        // ESC closes like the X button; never while an install is running
        preventClose={step === 'installing'}
        onInteractOutside={e => e.preventDefault()}
        showCloseButton={step !== 'installing'}
      >
        {step === 'installing' && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={handleMinimize}
            aria-label={`Minimize ${cliName} update`}
            className="absolute right-5 top-4"
          >
            <Minus className="size-4" />
          </Button>
        )}
        <DialogHeader>
          <DialogTitle>
            {step === 'complete'
              ? 'Installation Complete'
              : isReinstall
                ? `Update ${cliName}`
                : `Install ${cliName}`}
          </DialogTitle>
          <DialogDescription>
            {step === 'complete'
              ? `${cliName} has been successfully installed.`
              : isReinstall
                ? 'Select a version to install. This will replace the current installation.'
                : `${cliName} is required for ${
                    cliType === 'claude'
                      ? 'AI chat functionality'
                      : cliType === 'codex'
                        ? 'Codex AI sessions'
                        : cliType === 'opencode'
                          ? 'OpenCode AI sessions'
                          : cliType === 'coderabbit'
                            ? 'secondary CodeRabbit code reviews'
                            : cliType === 'commandcode'
                              ? 'Command Code AI sessions'
                              : cliType === 'grok'
                                ? 'Grok AI sessions'
                                : 'GitHub integration'
                  }.`}
          </DialogDescription>
        </DialogHeader>

        <div className="py-4">
          {step === 'complete' ? (
            <div className="space-y-6">
              <div className="flex flex-col items-center gap-4">
                <CheckCircle2 className="size-10 text-success" />
                <div className="text-center">
                  <p className="font-medium">Installation Successful</p>
                  <p className="text-sm text-muted-foreground mt-1">
                    {cliName}: v{selectedVersion}
                  </p>
                </div>
              </div>
              <Button onClick={handleComplete} className="w-full" size="lg">
                Done
              </Button>
            </div>
          ) : step === 'installing' ? (
            <InstallingState cliName={cliName} progress={setup.progress} />
          ) : installError ? (
            <ErrorState
              cliName={cliName}
              error={installError}
              onRetry={handleInstall}
            />
          ) : (
            <SetupState
              cliName={cliName}
              versions={stableVersions}
              selectedVersion={selectedVersion}
              currentVersion={isReinstall ? setup.status?.version : null}
              isLoading={setup.isVersionsLoading}
              onVersionChange={setSelectedVersion}
              onCheckManualVersion={setup.checkManualVersion}
              onInstall={handleInstall}
            />
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
