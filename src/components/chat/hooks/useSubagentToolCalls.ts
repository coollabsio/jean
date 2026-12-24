import { useContext, useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'
import type { ToolCall } from '@/types/chat'
import { ToolOutputSessionContext } from '../ToolOutputText'

/**
 * The tool calls of an open Task/Agent row. A history load holds back most
 * calls of a subagent (`sub_tool_count`), because one turn can hold thousands
 * of them; they load when the row opens. `messageCalls` are the calls the
 * message has: the ones that are never held back, and the ones streamed since.
 */
export function useSubagentToolCalls(
  agentId: string,
  subToolCount: number | undefined,
  messageCalls: ToolCall[]
): { subToolCalls: ToolCall[]; isLoading: boolean; isError: boolean } {
  const sessionId = useContext(ToolOutputSessionContext)
  const { data, isLoading, isError } = useQuery({
    // A newer snapshot has a new count, so the calls load again.
    queryKey: ['subagent-tool-calls', sessionId, agentId, subToolCount],
    queryFn: () =>
      invoke<ToolCall[]>('get_subagent_tool_calls', {
        sessionId,
        toolCallId: agentId,
      }),
    enabled: !!sessionId && !!subToolCount,
    staleTime: Infinity,
    placeholderData: previous => previous,
  })

  const subToolCalls = useMemo(() => {
    if (!data || !subToolCount) return messageCalls
    const newer = new Map(messageCalls.map(call => [call.id, call]))
    const loaded = data.map(call => {
      const live = newer.get(call.id)
      newer.delete(call.id)
      return live ?? call
    })
    return [...loaded, ...newer.values()]
  }, [data, subToolCount, messageCalls])

  return { subToolCalls, isLoading, isError }
}
