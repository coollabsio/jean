import type { CliBackend } from '@/types/preferences'

/** Next disabled_backends list, and the default backend to switch to. */
export function toggleBackendPatch(
  backend: CliBackend,
  enable: boolean,
  disabledBackends: readonly CliBackend[],
  defaultBackend: CliBackend | undefined,
  installedBackends: readonly CliBackend[]
): { disabled_backends: CliBackend[]; default_backend?: CliBackend } {
  const next = disabledBackends.filter(id => id !== backend)
  if (enable) return { disabled_backends: next }
  next.push(backend)
  // New sessions must not start on a backend Jean refuses to run.
  const fallback = installedBackends.find(id => !next.includes(id))
  return defaultBackend === backend && fallback
    ? { disabled_backends: next, default_backend: fallback }
    : { disabled_backends: next }
}
