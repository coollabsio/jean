export interface MagicPromptCapability {
  id: string
  label: string
  defaultPrompt: string
}

export interface ServerCapabilitiesEnvelope {
  schemaVersion: number
  appVersion: string
  apiProtocol?: number
  apiProtocolMin?: number
  capabilities?: Record<string, number>
  magicPrompts: MagicPromptCapability[]
  /** JEAN_SERVER_NAME or the hostname of the server's machine. */
  machineName?: string
}

export type ServerCapability = Record<string, number>

export interface ServerCompatibility {
  apiProtocol: number
  apiProtocolMin: number
  capabilities: ServerCapability
}
