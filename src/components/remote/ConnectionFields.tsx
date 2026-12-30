import type { ComponentProps } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** Optional settings of the add and edit forms. Ports stay text while typed. */
export interface ConnectionOptions {
  name: string
  token: string
  sshPort: string
  jeanPort: string
  identityFile: string
  editorUser: string
  editorHost: string
  editorPort: string
}

export const EMPTY_OPTIONS: ConnectionOptions = {
  name: '',
  token: '',
  sshPort: '',
  jeanPort: '',
  identityFile: '',
  editorUser: '',
  editorHost: '',
  editorPort: '',
}

export function readPort(raw: string, label: string, fallback: number): number {
  const text = raw.trim()
  if (!text) return fallback
  const port = Number(text)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error(`${label} must be an integer between 1 and 65535.`)
  }
  return port
}

interface FieldsProps {
  options: ConnectionOptions
  onChange: (patch: Partial<ConnectionOptions>) => void
  disabled: boolean
}

export function ConnectionField({
  id,
  label,
  onValueChange,
  ...props
}: Omit<ComponentProps<typeof Input>, 'onChange' | 'id'> & {
  id: string
  label: string
  onValueChange: (value: string) => void
}) {
  return (
    <div className="min-w-0 space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        onChange={event => onValueChange(event.target.value)}
        {...props}
      />
    </div>
  )
}

export function NameField({ options, onChange, disabled }: FieldsProps) {
  return (
    <ConnectionField
      id="remote-name"
      label="Name"
      value={options.name}
      onValueChange={name => onChange({ name })}
      placeholder="Build server"
      disabled={disabled}
    />
  )
}

export function TokenField({
  options,
  onChange,
  disabled,
  placeholder,
}: FieldsProps & { placeholder: string }) {
  return (
    <ConnectionField
      id="remote-token"
      label="Access token"
      type="password"
      autoComplete="off"
      value={options.token}
      onValueChange={token => onChange({ token })}
      placeholder={placeholder}
      disabled={disabled}
    />
  )
}

/** Ports and identity file of an SSH machine. */
export function SshOptionFields({
  options,
  onChange,
  disabled,
  defaultSshPort = 22,
}: FieldsProps & { defaultSshPort?: number }) {
  const browse = async () => {
    const { nativeInvoke } = await import('@/lib/native-bridge')
    const selected = await nativeInvoke<string | null>('dialog_open', {
      title: 'SSH identity file',
    })
    if (typeof selected === 'string') onChange({ identityFile: selected })
  }
  return (
    <>
      <div className="grid grid-cols-2 gap-3">
        <ConnectionField
          id="remote-ssh-port"
          label="SSH port"
          inputMode="numeric"
          value={options.sshPort}
          onValueChange={sshPort => onChange({ sshPort })}
          placeholder={String(defaultSshPort)}
          disabled={disabled}
        />
        <ConnectionField
          id="remote-jean-port"
          label="Jean port"
          inputMode="numeric"
          value={options.jeanPort}
          onValueChange={jeanPort => onChange({ jeanPort })}
          placeholder="3456"
          disabled={disabled}
        />
      </div>
      <div className="flex items-end gap-2">
        <div className="min-w-0 flex-1">
          <ConnectionField
            id="remote-identity"
            label="Identity file"
            value={options.identityFile}
            onValueChange={identityFile => onChange({ identityFile })}
            placeholder="SSH agent or default keys"
            disabled={disabled}
          />
        </div>
        <Button
          type="button"
          variant="outline"
          disabled={disabled}
          onClick={() => void browse()}
        >
          Browse
        </Button>
      </div>
    </>
  )
}

/** SSH endpoint that Zed uses to open projects of a web address. */
export function EditorSshFields({ options, onChange, disabled }: FieldsProps) {
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">
        SSH for Open in Editor (Zed). Leave the host blank to use the server
        address.
      </p>
      <div className="grid grid-cols-[2fr_3fr_1fr] gap-3">
        <ConnectionField
          id="remote-editor-user"
          label="SSH user"
          value={options.editorUser}
          onValueChange={editorUser => onChange({ editorUser })}
          placeholder="ubuntu"
          autoComplete="off"
          disabled={disabled}
        />
        <ConnectionField
          id="remote-editor-host"
          label="SSH host"
          value={options.editorHost}
          onValueChange={editorHost => onChange({ editorHost })}
          placeholder="Server address"
          disabled={disabled}
        />
        <ConnectionField
          id="remote-editor-port"
          label="Port"
          inputMode="numeric"
          value={options.editorPort}
          onValueChange={editorPort => onChange({ editorPort })}
          placeholder="22"
          disabled={disabled}
        />
      </div>
    </div>
  )
}

export function editorSshInput(options: ConnectionOptions) {
  return {
    sshUser: options.editorUser.trim() || undefined,
    sshHost: options.editorHost.trim() || undefined,
    sshPort: readPort(options.editorPort, 'SSH port', 22),
  }
}
