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

describe('StreamingStatusBar compaction', () => {
  beforeEach(() =>
    useChatStore.setState({ compactingSessions: {}, sendStartedAt: {} })
  )

  it('shows a compaction until it ends or the run fails', () => {
    const { setCompacting, failSession } = useChatStore.getState()
    render(
      <StreamingStatusBar sessionId="s1" isSending sendStartedAt={Date.now()} />
    )
    act(() => setCompacting('other', true))
    expect(screen.queryByText(/Compacting context/)).toBeNull()

    act(() => setCompacting('s1', true))
    expect(screen.getByText(/Compacting context/)).toBeTruthy()
    act(() => setCompacting('s1', false))
    expect(screen.queryByText(/Compacting context/)).toBeNull()

    act(() => setCompacting('s1', true))
    act(() => failSession('s1'))
    expect(screen.queryByText(/Compacting context/)).toBeNull()
  })
})
