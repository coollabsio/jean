/**
 * First native onboarding step: where Jean runs AI backends.
 *
 * Local continues into WSL (Windows) / backend setup on this machine.
 * Remote installs jean-server over SSH (or connects an existing Web Access
 * URL), then continues into backend setup on that server.
 */

import { Monitor, Server } from '@/components/icons/reicon'
import { ActionRow } from './ActionRow'

export type OnboardingUsageMode = 'local' | 'remote'

interface UsageModeStepProps {
  onSelect: (mode: OnboardingUsageMode) => void
}

const MODES = [
  {
    id: 'local',
    icon: Monitor,
    title: 'This computer',
    hint: 'Run everything locally',
  },
  {
    id: 'remote',
    icon: Server,
    title: 'Remote server',
    hint: 'Set up over SSH',
  },
] as const

export function UsageModeStep({ onSelect }: UsageModeStepProps) {
  return (
    <div className="space-y-0.5">
      {MODES.map(mode => (
        <ActionRow
          key={mode.id}
          icon={mode.icon}
          title={mode.title}
          hint={mode.hint}
          onClick={() => onSelect(mode.id)}
        />
      ))}
    </div>
  )
}
