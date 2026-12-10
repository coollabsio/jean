import { useQuery } from '@tanstack/react-query'
import { invokeForOptionalServer } from '@/lib/transport'
import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import type {
  ServerCapabilitiesEnvelope,
  ServerCompatibility,
} from '@/types/server-capabilities'

export const serverCapabilitiesQueryKey = ['server-capabilities'] as const

export function normalizeServerCompatibility(
  envelope: ServerCapabilitiesEnvelope
): ServerCompatibility {
  return {
    apiProtocol: envelope.apiProtocol ?? 1,
    apiProtocolMin: envelope.apiProtocolMin ?? 1,
    capabilities: envelope.capabilities ?? {},
  }
}

export function isCoreProtocolCompatible(
  compatibility: Pick<ServerCompatibility, 'apiProtocol' | 'apiProtocolMin'>,
  clientProtocol = 1
): boolean {
  return (
    clientProtocol >= compatibility.apiProtocolMin &&
    clientProtocol <= compatibility.apiProtocol
  )
}

export function useServerCapabilities() {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...serverCapabilitiesQueryKey, serverId ?? 'local'],
    queryFn: () =>
      invokeForOptionalServer<ServerCapabilitiesEnvelope>(
        serverId,
        'get_server_capabilities'
      ),
    enabled: hasBackendTransport(),
    staleTime: Number.POSITIVE_INFINITY,
    retry: false,
  })
}
