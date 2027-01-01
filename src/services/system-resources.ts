import { useQuery } from '@tanstack/react-query'
import { invokeForOptionalServer } from '@/lib/transport'

/** Load of the whole machine a Jean server runs on. */
export interface SystemResources {
  /** 0-100 over all cores */
  cpuPercent: number
  memoryUsed: number
  memoryTotal: number
}

const POLL_INTERVAL_MS = 3000

/**
 * Live CPU and memory of a Jean server. It polls while the calling component is
 * mounted, so mount it only in a view that the user has open.
 */
export function useSystemResources(serverId: string | undefined) {
  return useQuery({
    queryKey: ['system-resources', serverId ?? null],
    queryFn: () =>
      invokeForOptionalServer<SystemResources>(
        serverId,
        'get_system_resources'
      ),
    // Older servers do not have the command: ask once, then stop.
    retry: false,
    refetchInterval: query =>
      query.state.status === 'error' ? false : POLL_INTERVAL_MS,
    staleTime: 0,
    // Do not show an old sample when the view opens again.
    gcTime: 0,
  })
}
