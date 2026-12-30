/**
 * Onboarding remote setup: the address field and SSH steps of the Connections
 * dialog. On success, the remote joins the native client's parallel connection
 * set and onboarding continues with backend setup on the remote.
 */
import { useEffect } from 'react'
import { ChevronLeft } from '@/components/icons/reicon'
import { AddRemote } from '@/components/remote/AddRemote'
import {
  SshConnectSteps,
  sshStepsTitle,
} from '@/components/remote/SshConnectSteps'
import { useSshConnect } from '@/components/remote/use-ssh-connect'
import { isNativeApp } from '@/lib/environment'
import { hasLocalMachine } from '@/lib/mobile-shell'

interface RemoteSetupStepProps {
  /** Called with the new connection's server id. */
  onComplete: (serverId: string) => void
  /** True while an SSH install or tunnel start runs. It cannot be cancelled. */
  onConnectingChange?: (connecting: boolean) => void
}

export function RemoteSetupStep({
  onComplete,
  onConnectingChange,
}: RemoteSetupStepProps) {
  const ssh = useSshConnect(onComplete)
  const { phase } = ssh
  const steps = phase.kind === 'trust' || phase.kind === 'connecting'
  const failed = phase.kind === 'connecting' && phase.failed
  const connecting = phase.kind === 'connecting' && !phase.failed

  useEffect(() => {
    onConnectingChange?.(connecting)
    return () => onConnectingChange?.(false)
  }, [connecting, onConnectingChange])

  return (
    <div className="overflow-hidden rounded-lg border border-border">
      {steps && (
        <>
          <div className="flex h-10 items-center gap-1 border-b border-border px-3">
            {failed && (
              <button
                type="button"
                aria-label="Back to the address"
                onClick={ssh.reset}
                className="-ml-1 inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <ChevronLeft className="size-3.5" />
              </button>
            )}
            <h3 className="min-w-0 flex-1 truncate text-sm font-medium">
              {sshStepsTitle(phase)}
            </h3>
          </div>
          <div className="p-4">
            <SshConnectSteps
              phase={phase}
              error={ssh.error}
              onTrust={() => void ssh.trust()}
              onCancel={ssh.reset}
            />
          </div>
        </>
      )}
      {/* Stays mounted during the steps, so Back keeps what was typed. */}
      <div hidden={steps}>
        <AddRemote
          pairing={null}
          // SSH runs on this machine; web access and the phone app have none.
          sshAvailable={isNativeApp() && hasLocalMachine()}
          sshBusy={phase.kind === 'checking'}
          sshError={ssh.error}
          onSshConnect={request => void ssh.begin(request)}
          onDone={onComplete}
        />
      </div>
    </div>
  )
}
