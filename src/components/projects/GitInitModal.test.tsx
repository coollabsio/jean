import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@/test/test-utils'
import type * as TransportModule from '@/lib/transport'
import { GitInitModal } from './GitInitModal'
import { useProjectsStore } from '@/store/projects-store'
import { installNativeBridge } from '@/test/native-bridge'

const calls: { serverId: string | undefined; cmd: string }[] = []

function answer(cmd: string) {
  if (cmd === 'check_git_identity') {
    return Promise.resolve({ name: null, email: null })
  }
  if (cmd === 'add_project') {
    return Promise.resolve({ id: 'p1', name: 'repo', path: '/srv/repo' })
  }
  return Promise.resolve('/srv/repo')
}

vi.mock('@/lib/transport', async importOriginal => {
  const actual = await importOriginal<typeof TransportModule>()
  return {
    ...actual,
    invokeForServer: (serverId: string, cmd: string) => {
      calls.push({ serverId, cmd })
      return answer(cmd)
    },
    invokeForOptionalServer: (serverId: string | undefined, cmd: string) => {
      calls.push({ serverId, cmd })
      return answer(cmd)
    },
  }
})

describe('GitInitModal', () => {
  beforeEach(() => {
    calls.length = 0
    installNativeBridge()
    useProjectsStore.setState({ addProjectParentFolderId: null })
    useProjectsStore.getState().openGitInitModal('/srv/repo', 'remote-1')
  })

  it('sends every command to the server that owns the folder', async () => {
    render(<GitInitModal />)

    await userEvent.type(await screen.findByLabelText(/name/i), 'Ada')
    await userEvent.type(screen.getByLabelText(/email/i), 'ada@example.com')
    await userEvent.click(screen.getByRole('button', { name: /initialize/i }))

    await waitFor(() =>
      expect(calls.map(call => call.cmd)).toContain('add_project')
    )
    expect(calls).toEqual([
      { serverId: 'remote-1', cmd: 'check_git_identity' },
      { serverId: 'remote-1', cmd: 'set_git_identity' },
      { serverId: 'remote-1', cmd: 'init_git_in_folder' },
      { serverId: 'remote-1', cmd: 'add_project' },
    ])
  })
})
