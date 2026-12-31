import { act, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { useChatStore } from '@/store/chat-store'
import type { RunState } from '@/types/chat'
import { StreamingStatusBar } from './StreamingStatusBar'

const running: RunState = {
  sessionId: 's1',
  worktreeId: 'w1',
  status: 'running',
  statusVersion: 1,
  activelyManaged: true,
  waitingForInput: false,
}

describe('StreamingStatusBar monitor wait', () => {
  beforeEach(() => useChatStore.setState({ monitorWaits: {} }))

  it('follows the event and the run-state snapshot', () => {
    const { setMonitorWait, applyRunStateSnapshot } = useChatStore.getState()
    render(
      <StreamingStatusBar sessionId="s1" isSending sendStartedAt={Date.now()} />
    )
    expect(screen.queryByText(/Waiting for monitor/)).toBeNull()

    act(() => setMonitorWait('s1', 'CI'))
    expect(screen.getByText(/Waiting for monitor: CI/)).toBeTruthy()
    act(() => setMonitorWait('s1', ''))
    expect(screen.queryByText(/Waiting for monitor/)).toBeNull()

    // A reloaded client gets it from the snapshot, and loses it there too.
    act(() => {
      applyRunStateSnapshot([{ ...running, waitingForMonitor: 'CI' }], {
        requestedAt: Date.now(),
      })
    })
    expect(screen.getByText(/Waiting for monitor: CI/)).toBeTruthy()
    act(() => {
      applyRunStateSnapshot([running], { requestedAt: Date.now() })
    })
    expect(screen.queryByText(/Waiting for monitor/)).toBeNull()
  })
})
