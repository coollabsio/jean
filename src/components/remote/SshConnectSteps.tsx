import { Check, X } from '@/components/icons/reicon'
import { InlineError, errorSummary } from '@/components/onboarding/InlineError'
import { Button } from '@/components/ui/button'
import { DialogFooter } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/utils'
import {
  CONNECT_STEPS,
  installsJean,
  type ConnectStep,
  type SshPhase,
} from './use-ssh-connect'

const STEP_LABELS: Record<ConnectStep, string> = {
  ssh: 'Connect over SSH',
  probe: 'Check for Jean',
  install: 'Install Jean',
  tunnel: 'Open secure tunnel',
}

type StepState = 'pending' | 'active' | 'done' | 'skipped' | 'failed'

function stepState(
  step: ConnectStep,
  reached: ConnectStep[],
  failed: boolean
): StepState {
  const active = reached.at(-1)
  if (step === active) return failed ? 'failed' : 'active'
  if (reached.includes(step)) return 'done'
  const isBefore =
    active && CONNECT_STEPS.indexOf(step) < CONNECT_STEPS.indexOf(active)
  return isBefore ? 'skipped' : 'pending'
}

type StepsPhase = Extract<SshPhase, { kind: 'trust' | 'connecting' }>

export const sshStepsTitle = (phase: StepsPhase) =>
  phase.kind === 'trust'
    ? 'Trust this machine?'
    : `Connecting to ${phase.request.host}`

/** The steps after the address: trust the host key, then watch the progress. */
export function SshConnectSteps({
  phase,
  error,
  onTrust,
  onCancel,
}: {
  phase: StepsPhase
  error: string | null
  onTrust: () => void
  onCancel: () => void
}) {
  const { hostKey, request } = phase

  if (phase.kind === 'trust') {
    return (
      <div className="space-y-4">
        <p className="text-sm">
          Check that this is the fingerprint of{' '}
          <span className="font-medium">{hostKey.host}</span>
          {hostKey.canonicalHost !== hostKey.host &&
            ` (${hostKey.canonicalHost})`}
          . Jean refuses to connect if it changes later.
        </p>
        <p className="break-all rounded-md border bg-muted/40 px-3 py-2 font-mono text-xs">
          {hostKey.keyType} {hostKey.fingerprint}
        </p>
        <DialogFooter>
          <Button type="button" variant="outline" size="sm" onClick={onCancel}>
            Cancel
          </Button>
          <Button type="button" size="sm" onClick={onTrust}>
            Trust and connect
          </Button>
        </DialogFooter>
      </div>
    )
  }

  const steps = installsJean(request) ? CONNECT_STEPS : (['tunnel'] as const)
  return (
    <div className="space-y-3">
      <ol aria-label="Connection progress">
        {steps.map(step => {
          const state = stepState(step, phase.reached, phase.failed)
          return (
            <li
              key={step}
              data-step={step}
              data-state={state}
              className={cn(
                'flex h-8 items-center gap-2 text-sm',
                (state === 'pending' || state === 'skipped') &&
                  'text-muted-foreground',
                state === 'failed' && 'text-destructive'
              )}
            >
              <span className="flex size-4 shrink-0 items-center justify-center">
                {state === 'active' && <Spinner className="size-3.5" />}
                {state === 'done' && (
                  <Check className="size-3.5 text-success" />
                )}
                {state === 'skipped' && <Check className="size-3.5" />}
                {state === 'failed' && <X className="size-3.5" />}
                {state === 'pending' && (
                  <span className="size-1.5 rounded-full bg-muted-foreground/40" />
                )}
              </span>
              {STEP_LABELS[step]}
              {state === 'skipped' && (
                <span className="text-xs">not needed</span>
              )}
            </li>
          )
        })}
      </ol>
      {error && (
        <InlineError
          message={errorSummary(error)}
          details={error}
          onRetry={onTrust}
        />
      )}
    </div>
  )
}
