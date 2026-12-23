import { beforeEach, describe, expect, it } from 'vitest'
import { useChatStore } from '@/store/chat-store'
import type { Session } from '@/types/chat'
import { applyLiveRequests, clearLiveRequests } from './live-requests'

const afterTurn = { tool_name: 'Bash', tool_use_id: 'after', tool_input: {} }
const live = (rpc_id: number) => ({
  tool_name: 'Edit',
  tool_use_id: `live-${rpc_id}`,
  tool_input: {},
  rpc_id,
})

describe('live requests', () => {
  beforeEach(() => {
    useChatStore.setState({
      pendingPermissionDenials: { s1: [afterTurn, live(1)] },
      pendingCodexCommandApprovalRequests: {
        s1: [{ rpc_id: 5 } as never],
      },
      pendingOpencodePermissionRequests: {},
    })
  })

  it('shows the requests the server holds, and keeps after-turn denials', () => {
    applyLiveRequests('s1', {
      id: 's1',
      pending_permission_denials: [afterTurn, live(2)],
      pending_codex_command_approval_requests: [],
      pending_opencode_permission_requests: [{ request_id: 'per_1' } as never],
    } as unknown as Session)

    const state = useChatStore.getState()
    // live(1) was answered in the gap, live(2) was sent in it.
    expect(state.pendingPermissionDenials.s1).toEqual([afterTurn, live(2)])
    expect(state.pendingCodexCommandApprovalRequests.s1).toEqual([])
    expect(state.pendingOpencodePermissionRequests.s1).toEqual([
      { request_id: 'per_1' },
    ])
  })

  it('drops the live requests when the run ends', () => {
    clearLiveRequests('s1')

    const state = useChatStore.getState()
    expect(state.pendingPermissionDenials.s1).toEqual([afterTurn])
    expect(state.pendingCodexCommandApprovalRequests.s1).toEqual([])
  })
})
