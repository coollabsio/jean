import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { AgentPicker } from '@/components/chat/AgentPicker'
import { DELEGATE_BACKENDS } from '@/components/chat/model-mention'
import { PARALLEL_REVIEW_MODES } from '@/components/chat/parallel-plan-utils'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import type { CliBackend, ParallelReviewMode } from '@/types/preferences'

const SESSION_MODEL = { value: 'session', label: 'Same as the session' }

/** Defaults for the review row of the "Run in parallel" card. */
export function ParallelReviewSettings() {
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const { installedBackends } = useInstalledBackends()
  const catalog = useReasoningCatalog({
    enabled: installedBackends.includes('opencode'),
  })
  if (!preferences) return null

  const mode = preferences.parallel_review_mode ?? 'parent'
  return (
    <>
      <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2">
        <span className="text-xs text-muted-foreground">Review</span>
        <Select
          value={mode}
          onValueChange={value =>
            patchPreferences.mutate({
              parallel_review_mode: value as ParallelReviewMode,
            })
          }
        >
          <SelectTrigger
            aria-label="Review of parallel work"
            size="sm"
            className="w-full min-w-0 text-xs"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {PARALLEL_REVIEW_MODES.map(({ value, label, description }) => (
              <SelectItem key={value} value={value}>
                {label}
                <span className="text-muted-foreground">{description}</span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      {mode === 'sub_sessions' && (
        <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2">
          <span className="text-xs text-muted-foreground">Reviewer</span>
          <AgentPicker
            triggerClassName="flex w-full max-w-none justify-between border-input font-normal text-foreground dark:bg-input/30"
            choice={{
              backend: (preferences.parallel_review_backend ??
                preferences.default_backend ??
                'claude') as CliBackend,
              model: preferences.parallel_review_model ?? SESSION_MODEL.value,
              level: preferences.parallel_review_effort_level,
            }}
            onChange={({ backend, model, level }) => {
              const own = model !== SESSION_MODEL.value
              patchPreferences.mutate({
                parallel_review_backend: own ? backend : null,
                parallel_review_model: own ? model : null,
                parallel_review_effort_level: own ? (level ?? null) : null,
              })
            }}
            catalog={catalog}
            backends={installedBackends.filter(b => DELEGATE_BACKENDS.has(b))}
            profiles={preferences.custom_cli_profiles}
            defaultModelOption={SESSION_MODEL}
          />
        </div>
      )}
    </>
  )
}
