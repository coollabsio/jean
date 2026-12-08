import { beforeEach, describe, expect, it, vi } from 'vitest'
import { installNativeBridge } from '@/test/native-bridge'
import { FALLBACK_APP_VERSION } from '@/lib/app-version'

const toastInfo = vi.hoisted(() => vi.fn())
vi.mock('sonner', () => ({ toast: { info: toastInfo } }))

async function showVersion(): Promise<void> {
  const { jeanCommands } = await import('./jean-commands')
  const command = jeanCommands.find(c => c.id === 'jean.show-version')
  await command?.execute({} as never)
}

describe('jean.show-version', () => {
  beforeEach(() => {
    toastInfo.mockReset()
  })

  it('shows the version of the running desktop app', async () => {
    installNativeBridge().onInvoke(command =>
      command === 'app_get_version' ? '2.3.4' : undefined
    )
    await showVersion()
    expect(toastInfo).toHaveBeenCalledWith('Jean v2.3.4', expect.anything())
  })

  it('falls back when an unpackaged build has no version', async () => {
    installNativeBridge().onInvoke(() => '')
    await showVersion()
    expect(toastInfo).toHaveBeenCalledWith(
      `Jean v${FALLBACK_APP_VERSION}`,
      expect.anything()
    )
  })
})
