import { createContext, useContext, type ReactNode } from 'react'
import { LOCAL_SERVER_ID, type ServerId } from '@/types/server-resource'

const SettingsTargetContext = createContext<ServerId>(LOCAL_SERVER_ID)

export function SettingsTargetProvider({
  serverId,
  children,
}: {
  serverId: ServerId
  children?: ReactNode
}) {
  return (
    <SettingsTargetContext.Provider value={serverId}>
      {children}
    </SettingsTargetContext.Provider>
  )
}

export function useSettingsTargetServerId(): ServerId {
  return useContext(SettingsTargetContext)
}

/** Server id for commands that otherwise use the local Jean instance. */
export function useOptionalSettingsTargetServerId(): ServerId | undefined {
  const serverId = useSettingsTargetServerId()
  return serverId === LOCAL_SERVER_ID ? undefined : serverId
}

/**
 * Server whose settings the Settings dialog edits. Keeps a saved choice that
 * still exists. Without a local machine (the phone app) "Local" is only the
 * phone core, which has no CLIs or projects, so fall back to the first remote.
 */
export function resolveSettingsTarget(
  saved: string | null,
  remoteIds: readonly string[],
  hasLocal: boolean
): ServerId {
  if (saved && remoteIds.includes(saved)) return saved
  return hasLocal ? LOCAL_SERVER_ID : (remoteIds[0] ?? LOCAL_SERVER_ID)
}
