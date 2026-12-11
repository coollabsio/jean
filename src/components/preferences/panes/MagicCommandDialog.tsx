import { useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { BackendLabel } from '@/components/ui/backend-label'
import type { MagicCommand, MagicCommandTarget } from '@/types/preferences'
import {
  MAGIC_COMMAND_MODE_LABELS,
  MAGIC_COMMAND_TARGET_LABELS,
  MAGIC_COMMAND_VARIABLES,
  normalizeMagicCommand,
  validateMagicCommand,
  type MagicCommandMode,
  type MagicRunnerOptions,
} from './magic-command-draft'

const USE_DEFAULT = '__default__'

interface MagicCommandDialogProps {
  /** The command to edit; null closes the dialog. */
  command: MagicCommand | null
  isNew: boolean
  runner: MagicRunnerOptions
  onSave: (command: MagicCommand) => void
  onClose: () => void
}

export function MagicCommandDialog({
  command,
  isNew,
  runner,
  onSave,
  onClose,
}: MagicCommandDialogProps) {
  return (
    <Dialog open={command !== null} onOpenChange={open => !open && onClose()}>
      <DialogContent className="flex max-h-[min(90dvh,760px)] min-w-0 flex-col overflow-hidden sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{isNew ? 'New command' : 'Edit command'}</DialogTitle>
          <DialogDescription>
            Shown in the Magic menu. The prompt is sent with the variables
            filled in.
          </DialogDescription>
        </DialogHeader>
        {command && (
          <MagicCommandForm
            key={command.id}
            initial={command}
            runner={runner}
            onSave={saved => {
              onSave(saved)
              onClose()
            }}
            onCancel={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

const FIELD_ROW =
  'grid gap-1.5 sm:grid-cols-[96px_minmax(0,1fr)] sm:items-center'

function MagicCommandForm({
  initial,
  runner,
  onSave,
  onCancel,
}: {
  initial: MagicCommand
  runner: MagicRunnerOptions
  onSave: (command: MagicCommand) => void
  onCancel: () => void
}) {
  const [draft, setDraft] = useState(initial)
  const [submitted, setSubmitted] = useState(false)
  const errors = validateMagicCommand(draft)
  const shownErrors = submitted ? errors : {}
  const update = (patch: Partial<MagicCommand>) =>
    setDraft(current => ({ ...current, ...patch }))

  const modelOptions = draft.backend
    ? runner.getModelOptions(draft.backend)
    : []
  const reasoning =
    draft.backend && draft.model
      ? runner.getReasoning({ backend: draft.backend, model: draft.model })
      : undefined

  const handleBackendChange = (value: string) => {
    if (value === USE_DEFAULT) {
      update({ backend: null, model: null, reasoning_effort: null })
      return
    }
    const model = runner.getModelOptions(value)[0]?.value ?? null
    update({
      backend: value,
      model,
      reasoning_effort: model
        ? (runner.getReasoning({ backend: value, model })?.default ?? null)
        : null,
    })
  }

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault()
    setSubmitted(true)
    if (errors.name || errors.prompt) return
    onSave(normalizeMagicCommand(draft))
  }

  return (
    <form
      onSubmit={handleSubmit}
      noValidate
      className="flex min-h-0 flex-1 flex-col gap-4"
    >
      <div className="-mx-1 flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-1">
        <div className={FIELD_ROW}>
          <Label htmlFor="magic-command-name" className="text-xs">
            Name
          </Label>
          <div className="min-w-0 space-y-1">
            <Input
              id="magic-command-name"
              value={draft.name}
              onChange={e => update({ name: e.target.value })}
              placeholder="e.g. Write tests"
              aria-invalid={Boolean(shownErrors.name)}
              className="text-base md:text-sm"
              autoFocus
            />
            {shownErrors.name && (
              <p className="text-xs text-destructive">{shownErrors.name}</p>
            )}
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor="magic-command-prompt" className="text-xs">
            Prompt
          </Label>
          <div className="flex flex-wrap gap-1.5">
            {MAGIC_COMMAND_VARIABLES.map(variable => (
              <span
                key={variable.name}
                className="inline-flex items-center gap-1 text-2xs"
                title={variable.description}
              >
                <code className="rounded bg-muted px-1 py-0.5 font-mono">
                  {variable.name}
                </code>
                <span className="text-muted-foreground">
                  {variable.description}
                </span>
              </span>
            ))}
          </div>
          <Textarea
            id="magic-command-prompt"
            value={draft.prompt}
            onChange={e => update({ prompt: e.target.value })}
            aria-invalid={Boolean(shownErrors.prompt)}
            className="min-h-40 font-mono text-base md:text-xs"
            placeholder="Write tests for the changes on {branch} compared to {base_branch}."
          />
          {shownErrors.prompt && (
            <p className="text-xs text-destructive">{shownErrors.prompt}</p>
          )}
        </div>

        <div className={FIELD_ROW}>
          <span className="text-xs font-medium">Runs in</span>
          <Select
            value={draft.target}
            onValueChange={value =>
              update({ target: value as MagicCommandTarget })
            }
          >
            <SelectTrigger aria-label="Runs in" size="sm" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.entries(MAGIC_COMMAND_TARGET_LABELS).map(
                ([value, label]) => (
                  <SelectItem key={value} value={value}>
                    {label}
                  </SelectItem>
                )
              )}
            </SelectContent>
          </Select>
        </div>

        <div className={FIELD_ROW}>
          <span className="text-xs font-medium">Mode</span>
          <Select
            value={draft.mode ?? 'plan'}
            onValueChange={value => update({ mode: value as MagicCommandMode })}
          >
            <SelectTrigger aria-label="Mode" size="sm" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.entries(MAGIC_COMMAND_MODE_LABELS).map(
                ([value, label]) => (
                  <SelectItem key={value} value={value}>
                    {label}
                  </SelectItem>
                )
              )}
            </SelectContent>
          </Select>
        </div>

        <div className={FIELD_ROW}>
          <span className="text-xs font-medium">Backend</span>
          <Select
            value={draft.backend ?? USE_DEFAULT}
            onValueChange={handleBackendChange}
          >
            <SelectTrigger aria-label="Backend" size="sm" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={USE_DEFAULT}>Use default</SelectItem>
              {runner.backends.map(backend => (
                <SelectItem key={backend} value={backend}>
                  <BackendLabel backend={backend} />
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        {draft.backend && (
          <>
            <div className={FIELD_ROW}>
              <span className="text-xs font-medium">Model</span>
              <Select
                value={draft.model ?? undefined}
                onValueChange={model =>
                  update({
                    model,
                    reasoning_effort:
                      runner.getReasoning({
                        backend: draft.backend ?? '',
                        model,
                      })?.default ?? null,
                  })
                }
              >
                <SelectTrigger
                  aria-label="Model"
                  size="sm"
                  className="w-full min-w-0"
                >
                  <SelectValue placeholder="Select a model" />
                </SelectTrigger>
                <SelectContent>
                  {modelOptions.map(option => (
                    <SelectItem key={option.value} value={option.value}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className={FIELD_ROW}>
              <span className="text-xs font-medium">Reasoning</span>
              <Select
                value={draft.reasoning_effort ?? USE_DEFAULT}
                onValueChange={value =>
                  update({
                    reasoning_effort: value === USE_DEFAULT ? null : value,
                  })
                }
                disabled={!reasoning}
              >
                <SelectTrigger
                  aria-label="Reasoning"
                  size="sm"
                  className="w-full min-w-0"
                >
                  <SelectValue placeholder="Not supported" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={USE_DEFAULT}>Use default</SelectItem>
                  {reasoning?.levels.map(level => (
                    <SelectItem key={level.value} value={level.value}>
                      {level.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </>
        )}
      </div>

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit">Save command</Button>
      </DialogFooter>
    </form>
  )
}
