import { useMemo, useState } from 'react'
import { Copy, Pencil, Plus, Trash2 } from '@/components/icons/reicon'
import { SettingsSection } from '@/components/preferences/SettingsSection'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { getBackendPlainLabel } from '@/components/ui/backend-label'
import type { EffectiveMagicCommand } from '@/services/magic'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import type { ProjectMagicWrites } from '@/components/projects/panes/project-magic-writes'
import type { CliBackend, MagicCommand } from '@/types/preferences'
import { MagicCommandDialog } from './MagicCommandDialog'
import {
  MAGIC_COMMAND_MODE_LABELS,
  MAGIC_COMMAND_TARGET_LABELS,
  newMagicCommand,
  type MagicCommandMode,
  type MagicRunnerOptions,
} from './magic-command-draft'

interface MagicCommandsSectionProps {
  runner: MagicRunnerOptions
  /** Project mode: the merged list, written as project commands. */
  project?: {
    writes: ProjectMagicWrites
    commands: EffectiveMagicCommand[]
  }
}

/** Custom commands of the global preferences, or of one project. */
export function MagicCommandsSection({
  runner,
  project,
}: MagicCommandsSectionProps) {
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const globalCommands = preferences?.custom_magic_commands

  const commands = useMemo<EffectiveMagicCommand[]>(
    () =>
      project?.commands ??
      (globalCommands ?? []).map(command => ({
        ...command,
        source: 'global' as const,
      })),
    [project?.commands, globalCommands]
  )

  const handleSave = (command: MagicCommand) => {
    if (project) {
      project.writes.upsertCommand(command)
      return
    }
    const existing = globalCommands ?? []
    const next = existing.some(item => item.id === command.id)
      ? existing.map(item => (item.id === command.id ? command : item))
      : [...existing, command]
    patchPreferences.mutate({ custom_magic_commands: next })
  }

  const handleDelete = (commandId: string) => {
    if (project) {
      project.writes.deleteCommand(commandId)
      return
    }
    patchPreferences.mutate({
      custom_magic_commands: (globalCommands ?? []).filter(
        item => item.id !== commandId
      ),
    })
  }

  return (
    <MagicCommandList
      scope={project ? 'project' : 'global'}
      commands={commands}
      runner={runner}
      onSave={handleSave}
      onDelete={handleDelete}
    />
  )
}

interface MagicCommandListProps {
  scope: 'global' | 'project'
  commands: EffectiveMagicCommand[]
  runner: MagicRunnerOptions
  onSave: (command: MagicCommand) => void
  onDelete: (commandId: string) => void
}

/** Only commands of the layer being edited can change. */
function editableSource(scope: 'global' | 'project') {
  return scope === 'global' ? 'global' : 'project'
}

function toMagicCommand(command: EffectiveMagicCommand): MagicCommand {
  return {
    id: command.id,
    name: command.name,
    prompt: command.prompt,
    target: command.target,
    mode: command.mode ?? 'plan',
    backend: command.backend ?? null,
    model: command.model ?? null,
    reasoning_effort: command.reasoning_effort ?? null,
  }
}

function commandSummary(command: MagicCommand): string {
  const parts = [
    MAGIC_COMMAND_TARGET_LABELS[command.target] ?? command.target,
    MAGIC_COMMAND_MODE_LABELS[(command.mode ?? 'plan') as MagicCommandMode] ??
      command.mode,
  ]
  if (command.backend) {
    const backend = getBackendPlainLabel(command.backend as CliBackend)
    parts.push(command.model ? `${backend} · ${command.model}` : backend)
  } else {
    parts.push('Default model')
  }
  return parts.join(' · ')
}

function MagicCommandList({
  scope,
  commands,
  runner,
  onSave,
  onDelete,
}: MagicCommandListProps) {
  const [editing, setEditing] = useState<{
    command: MagicCommand
    isNew: boolean
  } | null>(null)
  const editable = editableSource(scope)

  return (
    <SettingsSection
      title="Custom Commands"
      description={
        scope === 'global'
          ? 'Your own prompts in the Magic menu, for every project.'
          : 'Commands for this project, saved on this machine. They replace jean.json and global commands with the same ID.'
      }
      actions={
        <Button
          variant="outline"
          size="sm"
          className="h-7 text-xs"
          onClick={() =>
            setEditing({ command: newMagicCommand(), isNew: true })
          }
        >
          <Plus className="size-3.5" />
          New command
        </Button>
      }
    >
      {commands.length === 0 && (
        <p className="text-xs text-muted-foreground">No custom commands yet.</p>
      )}
      {commands.map(command => {
        const canEdit = command.source === editable
        return (
          <div
            key={`${command.source}:${command.id}`}
            data-testid={`magic-command-${command.id}`}
            className="flex flex-wrap items-center gap-x-3 gap-y-2"
          >
            <div className="min-w-0 flex-1 basis-56">
              <div className="flex min-w-0 items-center gap-2">
                <span className="truncate text-sm font-medium">
                  {command.name}
                </span>
                {command.source === 'jean_json' && (
                  <Badge variant="info">From jean.json</Badge>
                )}
                {scope === 'project' && command.source === 'global' && (
                  <Badge variant="subtle">Global</Badge>
                )}
              </div>
              <p className="truncate text-xs text-muted-foreground">
                {command.source === 'global' && scope === 'project'
                  ? 'Edit global commands in Settings → Magic Prompts.'
                  : commandSummary(command)}
              </p>
            </div>
            <div className="ml-auto flex shrink-0 items-center gap-1">
              {canEdit && (
                <>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`Edit ${command.name}`}
                    onClick={() =>
                      setEditing({
                        command: toMagicCommand(command),
                        isNew: false,
                      })
                    }
                  >
                    <Pencil className="size-3.5" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`Delete ${command.name}`}
                    onClick={() => onDelete(command.id)}
                  >
                    <Trash2 className="size-3.5" />
                  </Button>
                </>
              )}
              {scope === 'project' && command.source === 'jean_json' && (
                <Button
                  variant="outline"
                  size="sm"
                  className="h-7 text-xs"
                  title="Copy to this machine's project settings to change mode, backend, or model"
                  onClick={() => onSave(toMagicCommand(command))}
                >
                  <Copy className="size-3.5" />
                  Customize locally
                </Button>
              )}
            </div>
          </div>
        )
      })}
      <MagicCommandDialog
        command={editing?.command ?? null}
        isNew={editing?.isNew ?? false}
        runner={runner}
        onSave={onSave}
        onClose={() => setEditing(null)}
      />
    </SettingsSection>
  )
}
