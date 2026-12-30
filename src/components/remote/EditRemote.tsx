import { useState, type FormEvent } from 'react'
import { InlineError, errorSummary } from '@/components/onboarding/InlineError'
import { Button } from '@/components/ui/button'
import { DialogFooter } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { formatSshAddress, parseRemoteAddress } from '@/lib/remote-address'
import {
  isSshConnection,
  updateRemoteConnection,
  updateSshRemoteConnection,
  type RemoteConnection,
} from '@/lib/remote-connections'
import { AdvancedOptions } from './AdvancedOptions'
import {
  ConnectionField,
  EMPTY_OPTIONS,
  EditorSshFields,
  NameField,
  SshOptionFields,
  TokenField,
  editorSshInput,
  readPort,
  type ConnectionOptions,
} from './ConnectionFields'
import type { SshConnectRequest } from './use-ssh-connect'

const portText = (port: number | undefined) => (port ? String(port) : '')

function initialOptions(connection: RemoteConnection): ConnectionOptions {
  const { name } = connection
  if (isSshConnection(connection)) {
    const { port, remotePort, identityFile } = connection.sshTunnel
    return {
      ...EMPTY_OPTIONS,
      name,
      sshPort: portText(port),
      jeanPort: portText(remotePort),
      identityFile: identityFile ?? '',
    }
  }
  return {
    ...EMPTY_OPTIONS,
    name,
    token: connection.token,
    editorUser: connection.sshUser ?? '',
    editorHost: connection.sshHost ?? '',
    editorPort: portText(connection.sshPort),
  }
}

export function EditRemote({
  connection,
  sshBusy,
  sshError,
  onSshConnect,
  onDone,
}: {
  connection: RemoteConnection
  sshBusy: boolean
  sshError: string | null
  onSshConnect: (request: SshConnectRequest) => void
  onDone: () => void
}) {
  const ssh = isSshConnection(connection) ? connection.sshTunnel : null
  const [address, setAddress] = useState(
    ssh ? formatSshAddress({ user: ssh.user, host: ssh.host }) : connection.url
  )
  const [options, setOptions] = useState(() => initialOptions(connection))
  const [formError, setFormError] = useState<string | null>(null)
  const error = formError ?? sshError
  const fields = {
    options,
    onChange: (patch: Partial<ConnectionOptions>) =>
      setOptions(current => ({ ...current, ...patch })),
    disabled: sshBusy,
  }

  const save = () => {
    if (!ssh) {
      updateRemoteConnection(connection.id, {
        name: options.name,
        url: address,
        token: options.token,
        ...editorSshInput(options),
      })
      onDone()
      return
    }
    const target = parseRemoteAddress(address)
    if (target?.kind !== 'ssh') {
      throw new Error('Enter the address as user@host.')
    }
    const next = {
      name: options.name.trim(),
      user: target.user,
      host: target.host,
      sshPort: target.port ?? readPort(options.sshPort, 'SSH port', 22),
      identityFile: options.identityFile.trim(),
    }
    const jeanPort = readPort(options.jeanPort, 'Jean port', 3456)
    const token = options.token.trim()
    const sameEndpoint =
      !token &&
      next.user === ssh.user &&
      next.host === ssh.host &&
      next.sshPort === (ssh.port ?? 22) &&
      jeanPort === (ssh.remotePort ?? 3456) &&
      next.identityFile === (ssh.identityFile ?? '')
    if (sameEndpoint) {
      // Only the name changed: keep the tunnel and the trusted host key.
      updateSshRemoteConnection(connection.id, {
        ...ssh,
        sshPort: ssh.port,
        name: next.name,
      })
      onDone()
      return
    }
    onSshConnect({
      ...next,
      profileId: connection.id,
      isNew: false,
      jeanPort,
      token,
    })
  }

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault()
    setFormError(null)
    try {
      save()
    } catch (saveError) {
      setFormError(
        saveError instanceof Error ? saveError.message : String(saveError)
      )
    }
  }

  return (
    <form className="space-y-4" onSubmit={handleSubmit}>
      <NameField {...fields} />
      <ConnectionField
        id="remote-address"
        label="Server address"
        value={address}
        onValueChange={setAddress}
        placeholder={ssh ? 'user@host' : 'https://jean.example.com'}
        autoCapitalize="none"
        spellCheck={false}
        required
        disabled={sshBusy}
      />
      <TokenField
        {...fields}
        placeholder={
          ssh
            ? 'Leave blank to keep the stored token'
            : 'Token of the Jean server'
        }
      />
      <AdvancedOptions hint={ssh ? 'ports, identity file' : 'SSH for editor'}>
        {ssh ? (
          <SshOptionFields {...fields} />
        ) : (
          <EditorSshFields {...fields} />
        )}
      </AdvancedOptions>
      {error && <InlineError message={errorSummary(error)} details={error} />}
      <DialogFooter>
        <Button type="button" variant="outline" size="sm" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" size="sm" disabled={sshBusy}>
          {sshBusy && <Spinner className="size-3.5" />}
          Save
        </Button>
      </DialogFooter>
    </form>
  )
}
