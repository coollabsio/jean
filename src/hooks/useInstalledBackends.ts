import { useCallback, useLayoutEffect, useMemo, useRef } from 'react'
import { useClaudeCliStatus, useClaudeCliAuth } from '@/services/claude-cli'
import { useCodexCliStatus, useCodexCliAuth } from '@/services/codex-cli'
import {
  useOpencodeCliStatus,
  useOpencodeCliAuth,
} from '@/services/opencode-cli'
import { useCursorCliStatus, useCursorCliAuth } from '@/services/cursor-cli'
import { usePiCliStatus, usePiCliAuth } from '@/services/pi-cli'
import {
  useCommandCodeCliStatus,
  useCommandCodeCliAuth,
} from '@/services/commandcode-cli'
import { useGrokCliStatus, useGrokCliAuth } from '@/services/grok-cli'
import { useKimiCliStatus, useKimiCliAuth } from '@/services/kimi-cli'
import {
  useAntigravityCliStatus,
  useAntigravityCliAuth,
} from '@/services/antigravity-cli'
import { useMuseCliStatus, useMuseCliAuth } from '@/services/muse-cli'
import { useDevinCliStatus, useDevinCliAuth } from '@/services/devin-cli'
import { useKiroCliStatus, useKiroCliAuth } from '@/services/kiro-cli'
import { useCopilotCliStatus, useCopilotCliAuth } from '@/services/copilot-cli'
import { usePreferences } from '@/services/preferences'
import type { CliBackend } from '@/types/preferences'

/**
 * Backend is usable for chat/sends when installed and not known-unauthenticated.
 * While auth is still loading (`authenticated` undefined), treat as usable so the
 * picker/send path doesn't flash empty or false blocks; once auth resolves to
 * false, exclude it from "usable" lists.
 */
export function isBackendUsable(
  installed: boolean | undefined,
  authenticated: boolean | undefined
): boolean {
  if (!installed) return false
  // Auth not resolved yet — keep usable so picker doesn't flash empty
  if (authenticated === undefined) return true
  return authenticated
}

/** Timeout is unknown, not signed-out — don't collapse it into `false`. */
function resolvedAuth(
  installed: boolean | undefined,
  auth:
    | { authenticated?: boolean; timedOut?: boolean; timed_out?: boolean }
    | undefined
): boolean | undefined {
  if (!installed) return undefined
  if (auth?.timedOut || auth?.timed_out) return undefined
  return auth?.authenticated
}

/**
 * Backends the user turned off in Settings → Backends (`disabled_backends`).
 * They are left out of every picker, and Jean does not probe or run them.
 */
export function useDisabledBackends(
  serverId?: string
): ReadonlySet<CliBackend> {
  const { data: preferences } = usePreferences(serverId)
  const disabled = preferences?.disabled_backends
  return useMemo(() => new Set(disabled ?? []), [disabled])
}

/**
 * Returns backends whose CLIs are currently installed and not
 * disabled in Settings.
 *
 * Use this to filter backend/model selection UI so users can pick any installed
 * backend (including ones that still need login). Auth is checked at send time
 * and shown in backend settings — hiding unauthenticated backends made defaults
 * and model pickers look broken when auth probes false-negative (issue #627/#649).
 */
export function useInstalledBackends(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const enabled = options?.enabled ?? true
  const serverId = options?.serverId
  const disabledBackends = useDisabledBackends(serverId)
  const isOn = (backend: CliBackend) =>
    enabled && !disabledBackends.has(backend)
  const claude = useClaudeCliStatus({
    enabled: isOn('claude'),
    serverId,
  })
  const codex = useCodexCliStatus({
    enabled: isOn('codex'),
    serverId,
  })
  const opencode = useOpencodeCliStatus({
    enabled: isOn('opencode'),
    serverId,
  })
  const cursor = useCursorCliStatus({
    enabled: isOn('cursor'),
    serverId,
  })
  const pi = usePiCliStatus({
    enabled: isOn('pi'),
    serverId,
  })
  const commandcode = useCommandCodeCliStatus({
    enabled: isOn('commandcode'),
    serverId,
  })
  const grok = useGrokCliStatus({
    enabled: isOn('grok'),
    serverId,
  })
  const kimi = useKimiCliStatus({
    enabled: isOn('kimi'),
    serverId,
  })
  const antigravity = useAntigravityCliStatus({
    enabled: isOn('antigravity'),
    serverId,
  })
  const muse = useMuseCliStatus({
    enabled: isOn('muse'),
    serverId,
  })
  const devin = useDevinCliStatus({
    enabled: isOn('devin'),
    serverId,
  })
  const kiro = useKiroCliStatus({
    enabled: isOn('kiro'),
    serverId,
  })
  const copilot = useCopilotCliStatus({
    enabled: isOn('copilot'),
    serverId,
  })

  const installedBackends = useMemo(() => {
    const backends: CliBackend[] = []
    if (claude.data?.installed) backends.push('claude')
    if (codex.data?.installed) backends.push('codex')
    if (opencode.data?.installed) backends.push('opencode')
    if (cursor.data?.installed) backends.push('cursor')
    if (pi.data?.installed) backends.push('pi')
    if (commandcode.data?.installed) backends.push('commandcode')
    if (grok.data?.installed) backends.push('grok')
    if (kimi.data?.installed) backends.push('kimi')
    if (devin.data?.installed) backends.push('devin')
    if (antigravity.data?.installed) backends.push('antigravity')
    if (muse.data?.installed) backends.push('muse')
    if (kiro.data?.installed) backends.push('kiro')
    if (copilot.data?.installed) backends.push('copilot')
    return backends.filter(backend => !disabledBackends.has(backend))
  }, [
    disabledBackends,
    claude.data?.installed,
    codex.data?.installed,
    opencode.data?.installed,
    cursor.data?.installed,
    pi.data?.installed,
    commandcode.data?.installed,
    grok.data?.installed,
    kimi.data?.installed,
    devin.data?.installed,
    antigravity.data?.installed,
    muse.data?.installed,
    kiro.data?.installed,
    copilot.data?.installed,
  ])

  const isLoading =
    claude.isLoading ||
    codex.isLoading ||
    opencode.isLoading ||
    cursor.isLoading ||
    pi.isLoading ||
    commandcode.isLoading ||
    grok.isLoading ||
    kimi.isLoading ||
    antigravity.isLoading ||
    muse.isLoading ||
    devin.isLoading ||
    kiro.isLoading ||
    copilot.isLoading

  return {
    installedBackends,
    isLoading,
  }
}

/**
 * Auth status per installed backend. `undefined` means still loading / not probed.
 * Prefer this (plus `isBackendUsable`) when you need login-aware send gates.
 */
export function useBackendAuthStatuses(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const enabled = options?.enabled ?? true
  const serverId = options?.serverId
  const disabledBackends = useDisabledBackends(serverId)
  const isOn = (backend: CliBackend) =>
    enabled && !disabledBackends.has(backend)
  const claude = useClaudeCliStatus({
    enabled: isOn('claude'),
    serverId,
  })
  const codex = useCodexCliStatus({
    enabled: isOn('codex'),
    serverId,
  })
  const opencode = useOpencodeCliStatus({
    enabled: isOn('opencode'),
    serverId,
  })
  const cursor = useCursorCliStatus({
    enabled: isOn('cursor'),
    serverId,
  })
  const pi = usePiCliStatus({
    enabled: isOn('pi'),
    serverId,
  })
  const commandcode = useCommandCodeCliStatus({
    enabled: isOn('commandcode'),
    serverId,
  })
  const grok = useGrokCliStatus({
    enabled: isOn('grok'),
    serverId,
  })
  const kimi = useKimiCliStatus({
    enabled: isOn('kimi'),
    serverId,
  })
  const devin = useDevinCliStatus({
    enabled: isOn('devin'),
    serverId,
  })
  const antigravity = useAntigravityCliStatus({
    enabled: isOn('antigravity'),
    serverId,
  })
  const muse = useMuseCliStatus({
    enabled: isOn('muse'),
    serverId,
  })
  const kiro = useKiroCliStatus({
    enabled: isOn('kiro'),
    serverId,
  })
  const copilot = useCopilotCliStatus({
    enabled: isOn('copilot'),
    serverId,
  })

  const claudeAuth = useClaudeCliAuth({
    enabled: isOn('claude') && !!claude.data?.installed,
    serverId,
  })
  const codexAuth = useCodexCliAuth({
    enabled: isOn('codex') && !!codex.data?.installed,
    serverId,
  })
  const opencodeAuth = useOpencodeCliAuth({
    enabled: isOn('opencode') && !!opencode.data?.installed,
    serverId,
  })
  const cursorAuth = useCursorCliAuth({
    enabled: isOn('cursor') && !!cursor.data?.installed,
    serverId,
  })
  const piAuth = usePiCliAuth({
    enabled: isOn('pi') && !!pi.data?.installed,
    serverId,
  })
  const commandcodeAuth = useCommandCodeCliAuth({
    enabled: isOn('commandcode') && !!commandcode.data?.installed,
    serverId,
  })
  const grokAuth = useGrokCliAuth({
    enabled: isOn('grok') && !!grok.data?.installed,
    serverId,
  })
  const kimiAuth = useKimiCliAuth({
    enabled: isOn('kimi') && !!kimi.data?.installed,
    serverId,
  })
  const devinAuth = useDevinCliAuth({
    enabled: isOn('devin') && !!devin.data?.installed,
    serverId,
  })
  const antigravityAuth = useAntigravityCliAuth({
    enabled: isOn('antigravity') && !!antigravity.data?.installed,
    serverId,
  })
  const museAuth = useMuseCliAuth({
    enabled: isOn('muse') && !!muse.data?.installed,
    serverId,
  })
  const kiroAuth = useKiroCliAuth({
    enabled: isOn('kiro') && !!kiro.data?.installed,
    serverId,
  })
  const copilotAuth = useCopilotCliAuth({
    enabled: isOn('copilot') && !!copilot.data?.installed,
    serverId,
  })

  const authByBackend = useMemo(() => {
    const map: Partial<Record<CliBackend, boolean | undefined>> = {
      claude: resolvedAuth(claude.data?.installed, claudeAuth.data),
      codex: resolvedAuth(codex.data?.installed, codexAuth.data),
      opencode: resolvedAuth(opencode.data?.installed, opencodeAuth.data),
      cursor: resolvedAuth(cursor.data?.installed, cursorAuth.data),
      pi: resolvedAuth(pi.data?.installed, piAuth.data),
      commandcode: resolvedAuth(
        commandcode.data?.installed,
        commandcodeAuth.data
      ),
      grok: resolvedAuth(grok.data?.installed, grokAuth.data),
      kimi: resolvedAuth(kimi.data?.installed, kimiAuth.data),
      antigravity: resolvedAuth(
        antigravity.data?.installed,
        antigravityAuth.data
      ),
      muse: resolvedAuth(muse.data?.installed, museAuth.data),
      devin: resolvedAuth(devin.data?.installed, devinAuth.data),
      kiro: resolvedAuth(kiro.data?.installed, kiroAuth.data),
      copilot: resolvedAuth(copilot.data?.installed, copilotAuth.data),
    }
    for (const backend of disabledBackends) map[backend] = undefined
    return map
  }, [
    disabledBackends,
    claude.data?.installed,
    claudeAuth.data,
    codex.data?.installed,
    codexAuth.data,
    opencode.data?.installed,
    opencodeAuth.data,
    cursor.data?.installed,
    cursorAuth.data,
    pi.data?.installed,
    piAuth.data,
    commandcode.data?.installed,
    commandcodeAuth.data,
    grok.data?.installed,
    grokAuth.data,
    kimi.data?.installed,
    kimiAuth.data,
    antigravity.data?.installed,
    antigravityAuth.data,
    muse.data?.installed,
    museAuth.data,
    devin.data?.installed,
    devinAuth.data,
    kiro.data?.installed,
    kiroAuth.data,
    copilot.data?.installed,
    copilotAuth.data,
  ])

  const isStatusLoading =
    claude.isLoading ||
    codex.isLoading ||
    opencode.isLoading ||
    cursor.isLoading ||
    pi.isLoading ||
    commandcode.isLoading ||
    grok.isLoading ||
    kimi.isLoading ||
    antigravity.isLoading ||
    muse.isLoading ||
    devin.isLoading ||
    kiro.isLoading ||
    copilot.isLoading

  const isAuthLoading =
    (!!claude.data?.installed && claudeAuth.isLoading) ||
    (!!codex.data?.installed && codexAuth.isLoading) ||
    (!!opencode.data?.installed && opencodeAuth.isLoading) ||
    (!!cursor.data?.installed && cursorAuth.isLoading) ||
    (!!pi.data?.installed && piAuth.isLoading) ||
    (!!commandcode.data?.installed && commandcodeAuth.isLoading) ||
    (!!grok.data?.installed && grokAuth.isLoading) ||
    (!!kimi.data?.installed && kimiAuth.isLoading) ||
    (!!antigravity.data?.installed && antigravityAuth.isLoading) ||
    (!!muse.data?.installed && museAuth.isLoading) ||
    (!!devin.data?.installed && devinAuth.isLoading) ||
    (!!kiro.data?.installed && kiroAuth.isLoading) ||
    (!!copilot.data?.installed && copilotAuth.isLoading)

  const authQueries = {
    claude: [claude, claudeAuth],
    codex: [codex, codexAuth],
    opencode: [opencode, opencodeAuth],
    cursor: [cursor, cursorAuth],
    pi: [pi, piAuth],
    commandcode: [commandcode, commandcodeAuth],
    grok: [grok, grokAuth],
    kimi: [kimi, kimiAuth],
    antigravity: [antigravity, antigravityAuth],
    muse: [muse, museAuth],
    devin: [devin, devinAuth],
    kiro: [kiro, kiroAuth],
    copilot: [copilot, copilotAuth],
  } as const
  const authQueriesRef = useRef(authQueries)
  // Latest-ref sync: intentionally runs after every render (authQueries is rebuilt each render).
  useLayoutEffect(() => {
    authQueriesRef.current = authQueries
  })

  /**
   * Re-probe one backend's auth, bypassing the cached result. A cached `false`
   * can be stale (expired cache entry, failed probe, login in another window),
   * so callers re-check before blocking the user.
   */
  const refetchAuth = useCallback(
    async (backend: CliBackend): Promise<boolean | undefined> => {
      const [status, auth] = authQueriesRef.current[backend]
      const { data } = await auth.refetch()
      return resolvedAuth(status.data?.installed, data)
    },
    []
  )

  return {
    authByBackend,
    refetchAuth,
    isLoading: isStatusLoading || isAuthLoading,
  }
}
