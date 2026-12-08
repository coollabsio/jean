import { Checkbox } from '@/components/ui/checkbox'
import { BackendLabel, getBackendIcon } from '@/components/ui/backend-label'
import { cn } from '@/lib/utils'
import { AI_BACKENDS, type AIBackend, type CliFlow } from './cli-setup-flows'

export type BackendDetection = 'ready' | 'found' | null

/** Ready = installed and signed in; Found = on this machine, not signed in. */
export function detectBackend(flow: CliFlow): BackendDetection {
  if (flow.ready) return 'ready'
  if (flow.installed || flow.pathFound) return 'found'
  return null
}

/** Preselect every detected backend; fall back to Claude. */
export function preselectBackends(
  flows: Record<AIBackend, CliFlow>
): AIBackend[] {
  const detected = AI_BACKENDS.filter(b => detectBackend(flows[b]) !== null)
  return detected.length > 0 ? detected : ['claude']
}

interface BackendPickerProps {
  flows: Record<AIBackend, CliFlow>
  selected: AIBackend[]
  onToggle: (backend: AIBackend, checked: boolean) => void
  loading: boolean
}

export function BackendPicker({
  flows,
  selected,
  onToggle,
  loading,
}: BackendPickerProps) {
  return (
    <div className="grid gap-0.5 sm:grid-cols-2 sm:gap-x-2">
      {AI_BACKENDS.map(backend => {
        const id = `backend-${backend}`
        const checked = selected.includes(backend)
        const Icon = getBackendIcon(backend)
        const detection = loading ? null : detectBackend(flows[backend])

        return (
          <label
            key={backend}
            htmlFor={id}
            className={cn(
              'flex h-9 min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 text-sm transition-colors md:h-8',
              checked ? 'bg-accent' : 'hover:bg-accent/60'
            )}
          >
            <Checkbox
              id={id}
              checked={checked}
              onCheckedChange={value => onToggle(backend, value === true)}
            />
            <Icon className="size-4 shrink-0" />
            <BackendLabel backend={backend} className="min-w-0 truncate" />
            {detection === 'ready' && (
              <span className="ml-auto shrink-0 text-xs text-success">
                Ready
              </span>
            )}
            {detection === 'found' && (
              <span className="ml-auto shrink-0 text-xs text-muted-foreground">
                Found
              </span>
            )}
          </label>
        )
      })}
    </div>
  )
}
