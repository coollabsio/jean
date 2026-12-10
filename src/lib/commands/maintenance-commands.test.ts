import { afterEach, describe, expect, it, vi } from 'vitest'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { maintenanceCommands } from './maintenance-commands'

vi.mock('@/lib/mobile-shell', () => ({ hasLocalMachine: vi.fn(() => true) }))

describe('maintenance commands', () => {
  afterEach(() => {
    vi.mocked(hasLocalMachine).mockReturnValue(true)
  })

  it('cleans up orphaned data only on an app with a local machine', () => {
    const command = maintenanceCommands.find(
      cmd => cmd.id === 'maintenance.cleanup-orphaned-sessions'
    )
    expect(command?.isAvailable?.({} as never)).toBe(true)

    vi.mocked(hasLocalMachine).mockReturnValue(false)
    expect(command?.isAvailable?.({} as never)).toBe(false)
  })
})
