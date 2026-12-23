import { useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Loader2 } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { InlineField } from '@/components/preferences/InlineField'

export interface OrbitSettingsValues {
  apiToken: string
  baseUrl: string
}

const FIELDS = ['apiToken', 'baseUrl'] as const

type FieldHints = Partial<Record<keyof OrbitSettingsValues, ReactNode>>

interface OrbitSettingsFormProps {
  saved: OrbitSettingsValues
  /** Description under each field (e.g. the inherited global value) */
  hints?: FieldHints
  /** Placeholder of the token field (e.g. "Configured on server") */
  apiTokenPlaceholder?: string
  isSaving: boolean
  /**
   * Receives only the changed fields, trimmed; an empty string clears a
   * setting. Unchanged fields are left out so a redacted secret is not cleared.
   */
  onSave: (changes: Partial<OrbitSettingsValues>) => Promise<unknown>
}

/** API token and instance URL fields for the Orbit integration. */
export function OrbitSettingsForm({
  saved,
  hints,
  apiTokenPlaceholder = 'orb_...',
  isSaving,
  onSave,
}: OrbitSettingsFormProps) {
  const [draft, setDraft] = useState<OrbitSettingsValues | null>(null)
  const [showToken, setShowToken] = useState(false)
  const values = draft ?? saved
  const changed =
    draft !== null && FIELDS.some(key => draft[key] !== saved[key])

  const setField = (key: keyof OrbitSettingsValues, value: string) =>
    setDraft({ ...values, [key]: value })

  const handleSave = async () => {
    const changes: Partial<OrbitSettingsValues> = {}
    for (const key of FIELDS) {
      const value = values[key].trim()
      if (value !== saved[key]) changes[key] = value
    }
    if (changes.baseUrl && !/^https?:\/\/[^/\s]+/i.test(changes.baseUrl)) {
      toast.error('Orbit instance URL must start with http:// or https://')
      return
    }
    try {
      await onSave(changes)
      setDraft(null)
    } catch {
      // The mutation shows the error; keep the draft so the user can fix it.
    }
  }

  return (
    <>
      <InlineField
        layout="stacked"
        label="API Token"
        description={
          hints?.apiToken ??
          'Create one in Orbit under workspace settings → API tokens. A token belongs to one workspace and the projects you approve for it. Jean only reads tasks.'
        }
      >
        <div className="flex items-center gap-2">
          <Input
            type={showToken ? 'text' : 'password'}
            placeholder={apiTokenPlaceholder}
            aria-label="Orbit API token"
            value={values.apiToken}
            onChange={e => setField('apiToken', e.target.value)}
            className="flex-1 text-base md:text-sm font-mono"
          />
          <Button
            variant="outline"
            size="sm"
            onClick={() => setShowToken(!showToken)}
          >
            {showToken ? 'Hide' : 'Show'}
          </Button>
        </div>
      </InlineField>
      <InlineField
        layout="stacked"
        label="Instance URL"
        description={
          hints?.baseUrl ??
          'Leave empty for Orbit Cloud (https://app.orbit.so). For self-hosted Orbit, enter your Orbit URL.'
        }
      >
        <Input
          placeholder="https://app.orbit.so"
          aria-label="Orbit instance URL"
          value={values.baseUrl}
          onChange={e => setField('baseUrl', e.target.value)}
          className="text-base md:text-sm font-mono"
        />
      </InlineField>
      <div className="flex items-center gap-2">
        <Button
          size="sm"
          onClick={() => void handleSave()}
          disabled={!changed || isSaving}
        >
          {isSaving && <Loader2 className="h-4 w-4 animate-spin" />}
          Save
        </Button>
      </div>
    </>
  )
}
