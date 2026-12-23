import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { invoke } from '@/lib/transport'
import { useChatStore } from '@/store/chat-store'
import { useUIStore, type InvestigationOverride } from '@/store/ui-store'
import {
  loadPreferencesForServer,
  preferencesQueryKeys,
  usePreferences,
} from '@/services/preferences'
import { chatQueryKeys } from '@/services/chat'
import { getMagicPreferences } from '@/services/magic'
import {
  providerSupportsAdaptiveThinking,
  resolveBackend,
} from '@/lib/model-utils'
import { applyYoloInvestigationFixDirective } from '@/lib/investigation-prompt'
import {
  DEFAULT_INVESTIGATE_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_PR_PROMPT,
  DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT,
  DEFAULT_INVESTIGATE_ADVISORY_PROMPT,
  DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_ORBIT_TASK_PROMPT,
  DEFAULT_PARALLEL_EXECUTION_PROMPT,
  DEFAULT_MAGIC_PROMPT_MODES,
  resolveMagicPromptProvider,
} from '@/types/preferences'
import { logger } from '@/lib/logger'
import { useQueryClient } from '@tanstack/react-query'
import { projectsQueryKeys } from '@/services/projects'
import type { Worktree } from '@/types/projects'
import { parseServerResourceKey } from '@/lib/server-resource'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import type {
  LoadedOrbitTaskContext,
  OrbitTaskContextContent,
} from '@/types/orbit'

export type InvestigationType =
  | 'issue'
  | 'pr'
  | 'security-alert'
  | 'advisory'
  | 'linear-issue'
  | 'sentry-issue'
  | 'orbit-task'

/**
 * Headless hook for starting investigations on auto-investigate worktrees.
 *
 * Owns the entire auto-investigate path for both CMD+Click background creates
 * and foreground creates that open a session modal. Always queues the prompt
 * through `start_background_investigation` so the backend starts it even when
 * the worktree becomes active or opens in a modal.
 *
 * Must be mounted at App level.
 */
export function useBackgroundInvestigation(): void {
  const { data: preferences } = usePreferences()
  const queryClient = useQueryClient()
  // Lazy init so we don't allocate a new Set on every render.
  const processingRef = useRef<Set<string> | null>(null)
  if (processingRef.current === null) {
    processingRef.current = new Set()
  }
  const processing = processingRef.current
  const [retryTick, setRetryTick] = useState(0)
  // Separate timer state so the setTimeout lives in its own effect with a
  // direct cleanup path (avoids nested-callback timer ownership issues).
  const [retryScheduled, setRetryScheduled] = useState(false)

  const preferencesRef = useRef(preferences)
  useLayoutEffect(() => {
    preferencesRef.current = preferences
  })

  // Subscribe to auto-investigate flags — re-run effect when they change
  const hasAutoInvestigate = useUIStore(
    state =>
      state.autoInvestigateWorktreeIds.size > 0 ||
      state.autoInvestigatePRWorktreeIds.size > 0 ||
      state.autoInvestigateSecurityAlertWorktreeIds.size > 0 ||
      state.autoInvestigateAdvisoryWorktreeIds.size > 0 ||
      state.autoInvestigateLinearIssueWorktreeIds.size > 0 ||
      state.autoInvestigateSentryIssueWorktreeIds.size > 0 ||
      state.autoInvestigateOrbitTaskWorktreeIds.size > 0
  )

  // A ready worktree can replace its pending TanStack Query entry without
  // changing any Zustand state. Subscribe while work is pending so the
  // investigation starts immediately instead of waiting for navigation or the
  // fallback timer to cause an unrelated render.
  const [worktreeCacheTick, setWorktreeCacheTick] = useState(0)
  useEffect(() => {
    if (!hasAutoInvestigate) return
    return queryClient.getQueryCache().subscribe(event => {
      // Only new data matters; fetch-status transitions (fetch/pending/
      // invalidate) would just re-render App without a ready worktree.
      if (event.type !== 'updated' || event.action.type !== 'success') return
      const key = event.query.queryKey
      if (
        key[0] === projectsQueryKeys.all[0] &&
        (key[1] === 'worktree' || key[1] === 'worktrees')
      ) {
        setWorktreeCacheTick(tick => tick + 1)
      }
    })
  }, [hasAutoInvestigate, queryClient])

  // Re-trigger effect when new worktree paths are registered.
  // Without this, the effect runs when the flag is set (before the worktree is ready),
  // skips because worktreePaths[id] is undefined, and never re-runs.
  const worktreePathCount = useChatStore(
    state => Object.keys(state.worktreePaths).length
  )

  // Owns the 2s retry timer exclusively — cleanup is always clearTimeout(id).
  useEffect(() => {
    if (!retryScheduled) return
    const id = setTimeout(() => {
      setRetryScheduled(false)
      setRetryTick(t => t + 1)
    }, 2000)
    return () => {
      clearTimeout(id)
    }
  }, [retryScheduled])

  useEffect(() => {
    let disposed = false

    const scheduleRetry = () => {
      if (!disposed) setRetryScheduled(true)
    }

    if (hasAutoInvestigate) {
      const {
        autoInvestigateWorktreeIds,
        autoInvestigatePRWorktreeIds,
        autoInvestigateSecurityAlertWorktreeIds,
        autoInvestigateAdvisoryWorktreeIds,
        autoInvestigateLinearIssueWorktreeIds,
        autoInvestigateSentryIssueWorktreeIds,
        autoInvestigateOrbitTaskWorktreeIds,
        autoInvestigateOverrides,
      } = useUIStore.getState()

      const { worktreePaths } = useChatStore.getState()

      // Client-only `status` is set by worktree event handlers. Backend
      // get_worktree/list_worktrees never include it, so remote/web refetches
      // wipe `status: 'ready'` back to undefined. Treat anything other than an
      // explicit in-flight status as ready once we know about the worktree.
      const isWorktreeReady = (worktreeId: string): boolean => {
        const cached = queryClient.getQueryData<Worktree>([
          ...projectsQueryKeys.all,
          'worktree',
          worktreeId,
        ])
        if (
          cached?.status === 'pending' ||
          cached?.status === 'error' ||
          cached?.status === 'deleting'
        ) {
          return false
        }
        if (cached) return true

        // Recovery path: list cache may already have the server-backed worktree
        // after a missed worktree:created event, while the single-worktree entry
        // was never promoted off pending / never written.
        const listQueries = queryClient.getQueriesData<Worktree[]>({
          queryKey: projectsQueryKeys.all,
        })
        for (const [, list] of listQueries) {
          if (!Array.isArray(list)) continue
          const found = list.find(w => w.id === worktreeId)
          if (
            found &&
            found.status !== 'pending' &&
            found.status !== 'error' &&
            found.status !== 'deleting'
          ) {
            queryClient.setQueryData<Worktree>(
              [...projectsQueryKeys.all, 'worktree', worktreeId],
              { ...found, status: 'ready' }
            )
            if (found.path) {
              useChatStore
                .getState()
                .registerWorktreePath(worktreeId, found.path)
            }
            return true
          }
        }
        return false
      }

      // Collect all worktree IDs that need background investigation
      const candidates: { worktreeId: string; type: InvestigationType }[] = []
      let skippedWaiting = 0

      // Always handle auto-investigate headlessly — do not skip active or
      // auto-opening worktrees. ChatWindow used to own those cases, but remote
      // Jean clients can open the worktree without reliably sending the prompt.
      const resolveWorktreePath = (worktreeId: string): string | undefined => {
        if (worktreePaths[worktreeId]) return worktreePaths[worktreeId]

        // List/single caches often already know the path after a recovery
        // refetch even when worktreePaths was never registered (missed
        // worktree:created on remote).
        const cached =
          queryClient.getQueryData<Worktree>([
            ...projectsQueryKeys.all,
            'worktree',
            worktreeId,
          ]) ??
          queryClient
            .getQueriesData<Worktree[]>({ queryKey: projectsQueryKeys.all })
            .flatMap(([, list]) => (Array.isArray(list) ? list : []))
            .find(w => w.id === worktreeId)
        if (!cached?.path) return undefined

        useChatStore.getState().registerWorktreePath(worktreeId, cached.path)
        return cached.path
      }

      const checkCandidate = (worktreeId: string): boolean => {
        // Missing path and not-ready both need retries. Previously only the
        // not-ready branch scheduled a timer; a missing path with no later
        // worktreePathCount bump (e.g. missed worktree:created on remote) left
        // the investigation flag stuck forever.
        if (!resolveWorktreePath(worktreeId)) {
          skippedWaiting++
          return false
        }
        if (!isWorktreeReady(worktreeId)) {
          skippedWaiting++
          return false
        }
        if (processing.has(worktreeId)) return false
        return true
      }

      const sources: { ids: Set<string>; type: InvestigationType }[] = [
        { ids: autoInvestigateWorktreeIds, type: 'issue' },
        { ids: autoInvestigatePRWorktreeIds, type: 'pr' },
        {
          ids: autoInvestigateSecurityAlertWorktreeIds,
          type: 'security-alert',
        },
        { ids: autoInvestigateAdvisoryWorktreeIds, type: 'advisory' },
        { ids: autoInvestigateLinearIssueWorktreeIds, type: 'linear-issue' },
        { ids: autoInvestigateSentryIssueWorktreeIds, type: 'sentry-issue' },
        { ids: autoInvestigateOrbitTaskWorktreeIds, type: 'orbit-task' },
      ]

      const queuedWorktreeIds = new Set<string>()
      for (const { ids, type } of sources) {
        for (const worktreeId of ids) {
          if (
            queuedWorktreeIds.has(worktreeId) ||
            !checkCandidate(worktreeId)
          ) {
            continue
          }
          queuedWorktreeIds.add(worktreeId)
          candidates.push({ worktreeId, type })
        }
      }

      // If worktrees are flagged but path/status aren't ready yet, retry after 2s.
      // The effect has no dependency that changes when worktree status goes
      // from pending → ready (and path registration can be missed on remote),
      // so without this retry the effect would never re-fire for those worktrees.
      if (skippedWaiting > 0) {
        scheduleRetry()
      }

      // Process each candidate
      for (const { worktreeId, type } of candidates) {
        processing.add(worktreeId)

        // Keep the flag until the backend has durably accepted the prompt. If
        // prompt construction or the start command fails, the retry below can
        // try again instead of silently leaving an empty session behind.
        const uiStore = useUIStore.getState()
        const consumeByType = {
          issue: uiStore.consumeAutoInvestigate,
          pr: uiStore.consumeAutoInvestigatePR,
          'security-alert': uiStore.consumeAutoInvestigateSecurityAlert,
          advisory: uiStore.consumeAutoInvestigateAdvisory,
          'linear-issue': uiStore.consumeAutoInvestigateLinearIssue,
          'sentry-issue': uiStore.consumeAutoInvestigateSentryIssue,
          'orbit-task': uiStore.consumeAutoInvestigateOrbitTask,
        } satisfies Record<InvestigationType, (worktreeId: string) => void>

        processBackgroundInvestigation(
          worktreeId,
          type,
          preferencesRef.current,
          null,
          queryClient,
          autoInvestigateOverrides[worktreeId]
        )
          .then(() => {
            // A worktree cache update can re-run this effect while the backend
            // is accepting the investigation. The accepted prompt is durable,
            // so consume its flag even when that effect instance was cleaned
            // up. Leaving it set makes a later cache update start it again.
            consumeByType[type](worktreeId)
          })
          .catch(err => {
            logger.error('Background investigation failed', { worktreeId, err })
            if (disposed) return
            scheduleRetry()
          })
          .finally(() => {
            processing.delete(worktreeId)
          })
      }
    }

    return () => {
      disposed = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    hasAutoInvestigate,
    worktreePathCount,
    worktreeCacheTick,
    queryClient,
    retryTick,
  ])
}

/**
 * Build the investigation prompt for a given type and worktree.
 */
async function buildPrompt(
  worktreeId: string,
  type: InvestigationType,
  preferences: ReturnType<typeof usePreferences>['data'],
  projectId?: string
): Promise<string> {
  if (type === 'issue') {
    const contexts = await invoke<{ number: number }[]>(
      'list_loaded_issue_contexts',
      { sessionId: worktreeId, worktreeId }
    )
    const refs = (contexts ?? []).map(c => `#${c.number}`).join(', ')
    const word = (contexts ?? []).length === 1 ? 'issue' : 'issues'
    const customPrompt = preferences?.magic_prompts?.investigate_issue
    const template =
      customPrompt && customPrompt.trim()
        ? customPrompt
        : DEFAULT_INVESTIGATE_ISSUE_PROMPT
    return template
      .replace(/\{issueWord\}/g, word)
      .replace(/\{issueRefs\}/g, refs)
  }

  if (type === 'pr') {
    const contexts = await invoke<{ number: number }[]>(
      'list_loaded_pr_contexts',
      // create_worktree stores refs under worktree_id; pass both so remote
      // servers resolve context whether queried by session or worktree key.
      { sessionId: worktreeId, worktreeId }
    )
    const refs = (contexts ?? []).map(c => `#${c.number}`).join(', ')
    const word = (contexts ?? []).length === 1 ? 'PR' : 'PRs'
    const customPrompt = preferences?.magic_prompts?.investigate_pr
    const template =
      customPrompt && customPrompt.trim()
        ? customPrompt
        : DEFAULT_INVESTIGATE_PR_PROMPT
    return template.replace(/\{prWord\}/g, word).replace(/\{prRefs\}/g, refs)
  }

  if (type === 'security-alert') {
    const contexts = await invoke<
      { number: number; packageName: string; severity: string }[]
    >('list_loaded_security_contexts', { sessionId: worktreeId })
    const refs = (contexts ?? [])
      .map(c => `#${c.number} ${c.packageName} (${c.severity})`)
      .join(', ')
    const word = (contexts ?? []).length === 1 ? 'alert' : 'alerts'
    const customPrompt = preferences?.magic_prompts?.investigate_security_alert
    const template =
      customPrompt && customPrompt.trim()
        ? customPrompt
        : DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT
    return template
      .replace(/\{alertWord\}/g, word)
      .replace(/\{alertRefs\}/g, refs)
  }

  if (type === 'linear-issue') {
    const pid = projectId ?? ''
    const [contexts, contentItems] = await Promise.all([
      invoke<
        {
          identifier: string
          title: string
          commentCount: number
          projectName: string
        }[]
      >('list_loaded_linear_issue_contexts', {
        sessionId: worktreeId,
        worktreeId,
        projectId: pid,
      }),
      invoke<{ identifier: string; title: string; content: string }[]>(
        'get_linear_issue_context_contents',
        { sessionId: worktreeId, worktreeId, projectId: pid }
      ),
    ])
    const refs = (contexts ?? []).map(c => c.identifier).join(', ')
    const word = (contexts ?? []).length === 1 ? 'issue' : 'issues'
    const linearContext = (contentItems ?? [])
      .map(c => c.content)
      .join('\n\n---\n\n')
    const customPrompt = preferences?.magic_prompts?.investigate_linear_issue
    const template =
      customPrompt && customPrompt.trim()
        ? customPrompt
        : DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT
    return template
      .replace(/\{linearWord\}/g, word)
      .replace(/\{linearRefs\}/g, refs)
      .replace(/\{linearContext\}/g, linearContext)
  }

  if (type === 'sentry-issue') {
    const contexts = await invoke<
      {
        id: string
        shortId: string
        title: string
        permalink: string
        content: string
      }[]
    >('get_sentry_issue_context_contents', {
      sessionId: worktreeId,
      worktreeId,
      projectId: projectId ?? '',
    })
    const refs = contexts.map(context => context.shortId).join(', ')
    const word = contexts.length === 1 ? 'issue' : 'issues'
    const sentryContext = contexts
      .map(context => context.content)
      .join('\n\n---\n\n')
    const customPrompt = preferences?.magic_prompts?.investigate_sentry_issue
    const template =
      customPrompt && customPrompt.trim()
        ? customPrompt
        : DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT
    return template
      .replace(/\{sentryWord\}/g, word)
      .replace(/\{sentryRefs\}/g, refs)
      .replace(/\{sentryContext\}/g, sentryContext)
  }

  if (type === 'orbit-task') {
    const args = {
      sessionId: worktreeId,
      worktreeId,
      projectId: projectId ?? '',
    }
    const [contexts, contentItems] = await Promise.all([
      invoke<LoadedOrbitTaskContext[]>('list_loaded_orbit_task_contexts', args),
      invoke<OrbitTaskContextContent[]>(
        'get_orbit_task_context_contents',
        args
      ),
    ])
    // Context writing can fail during worktree creation. Throw so the caller
    // keeps the flag and retries instead of sending a prompt with no task.
    if (!contexts?.length || !contentItems?.length) {
      throw new Error(`Orbit task context not loaded for ${worktreeId}`)
    }
    const refs = contexts.map(c => c.identifier).join(', ')
    const word = contexts.length === 1 ? 'task' : 'tasks'
    const orbitContext = contentItems.map(c => c.content).join('\n\n---\n\n')
    const customPrompt = preferences?.magic_prompts?.investigate_orbit_task
    const template =
      customPrompt && customPrompt.trim()
        ? customPrompt
        : DEFAULT_INVESTIGATE_ORBIT_TASK_PROMPT
    return template
      .replace(/\{orbitWord\}/g, word)
      .replace(/\{orbitRefs\}/g, refs)
      .replace(/\{orbitContext\}/g, () => orbitContext)
  }

  // advisory
  const contexts = await invoke<
    { ghsaId: string; severity: string; summary: string }[]
  >('list_loaded_advisory_contexts', { sessionId: worktreeId })
  const refs = (contexts ?? [])
    .map(c => `${c.ghsaId} (${c.severity})`)
    .join(', ')
  const word = (contexts ?? []).length === 1 ? 'advisory' : 'advisories'
  const customPrompt = preferences?.magic_prompts?.investigate_advisory
  const template =
    customPrompt && customPrompt.trim()
      ? customPrompt
      : DEFAULT_INVESTIGATE_ADVISORY_PROMPT
  return template
    .replace(/\{advisoryWord\}/g, word)
    .replace(/\{advisoryRefs\}/g, refs)
}

const investigationConfig = {
  issue: {
    modelKey: 'investigate_issue_model',
    providerKey: 'investigate_issue_provider',
    effortKey: 'investigate_issue_effort',
    modeKey: 'investigate_issue_mode',
  },
  pr: {
    modelKey: 'investigate_pr_model',
    providerKey: 'investigate_pr_provider',
    effortKey: 'investigate_pr_effort',
    modeKey: 'investigate_pr_mode',
  },
  'security-alert': {
    modelKey: 'investigate_security_alert_model',
    providerKey: 'investigate_security_alert_provider',
    effortKey: 'investigate_security_alert_effort',
    modeKey: 'investigate_security_alert_mode',
  },
  advisory: {
    modelKey: 'investigate_advisory_model',
    providerKey: 'investigate_advisory_provider',
    effortKey: 'investigate_advisory_effort',
    modeKey: 'investigate_advisory_mode',
  },
  'linear-issue': {
    modelKey: 'investigate_linear_issue_model',
    providerKey: 'investigate_linear_issue_provider',
    effortKey: 'investigate_linear_issue_effort',
    modeKey: 'investigate_linear_issue_mode',
  },
  'sentry-issue': {
    modelKey: 'investigate_sentry_issue_model',
    providerKey: 'investigate_sentry_issue_provider',
    effortKey: 'investigate_sentry_issue_effort',
    modeKey: 'investigate_sentry_issue_mode',
  },
  'orbit-task': {
    modelKey: 'investigate_orbit_task_model',
    providerKey: 'investigate_orbit_task_provider',
    effortKey: 'investigate_orbit_task_effort',
    modeKey: 'investigate_orbit_task_mode',
  },
} as const satisfies Record<
  InvestigationType,
  {
    modelKey: keyof NonNullable<
      ReturnType<typeof usePreferences>['data']
    >['magic_prompt_models']
    providerKey: keyof NonNullable<
      ReturnType<typeof usePreferences>['data']
    >['magic_prompt_providers']
    effortKey: keyof NonNullable<
      ReturnType<typeof usePreferences>['data']
    >['magic_prompt_efforts']
    modeKey: keyof NonNullable<
      ReturnType<typeof usePreferences>['data']
    >['magic_prompt_modes']
  }
>

/** Model, backend, and execution mode that an investigation runs with. */
export function resolveInvestigationTarget(
  type: InvestigationType,
  preferences: ReturnType<typeof usePreferences>['data'],
  override?: Pick<InvestigationOverride, 'model' | 'backend'>
) {
  const { modelKey, modeKey } = investigationConfig[type]
  const selectedModel =
    override?.model ??
    preferences?.magic_prompt_models?.[modelKey] ??
    preferences?.selected_model ??
    'sonnet'
  const backend = override?.backend ?? resolveBackend(selectedModel)
  const executionMode =
    preferences?.magic_prompt_modes?.[modeKey] ??
    DEFAULT_MAGIC_PROMPT_MODES[modeKey]
  return { selectedModel, backend, executionMode }
}

/**
 * Process a single background investigation: build prompt, then ask the backend
 * to reuse the same active/first session selection and send flow as Jean MCP.
 */
export async function processBackgroundInvestigation(
  worktreeId: string,
  type: InvestigationType,
  localPreferences: ReturnType<typeof usePreferences>['data'],
  cliVersion: string | null,
  queryClient: ReturnType<typeof useQueryClient>,
  override?: InvestigationOverride
): Promise<void> {
  const serverId =
    parseServerResourceKey(worktreeId)?.serverId ?? LOCAL_SERVER_ID
  const serverPreferences =
    serverId === LOCAL_SERVER_ID
      ? localPreferences
      : await queryClient.fetchQuery({
          queryKey: preferencesQueryKeys.preferences(serverId),
          queryFn: () => loadPreferencesForServer(serverId),
          staleTime: 1000 * 60 * 5,
        })
  // Magic prompt settings with this worktree's project overrides.
  const preferences = serverPreferences
    ? await getMagicPreferences(queryClient, { worktreeId }, serverPreferences)
    : serverPreferences
  const worktreePath = useChatStore.getState().worktreePaths[worktreeId]
  if (!worktreePath) {
    // Throw so the caller keeps the auto-investigate flag and retries instead
    // of treating a missing path as success and consuming the flag.
    throw new Error(`Worktree path not registered for ${worktreeId}`)
  }

  logger.info('Starting background investigation', { worktreeId, type })

  // Resolve projectId for Linear issue investigations
  const cachedWorktree = queryClient.getQueryData<Worktree>([
    ...projectsQueryKeys.all,
    'worktree',
    worktreeId,
  ])
  const projectId = cachedWorktree?.project_id

  // Resolve model, provider, backend
  const { providerKey, effortKey } = investigationConfig[type]

  const { selectedModel, backend, executionMode } = resolveInvestigationTarget(
    type,
    preferences,
    override
  )
  const provider =
    backend !== 'claude'
      ? null
      : override?.provider !== undefined
        ? override.provider
        : resolveMagicPromptProvider(
            preferences?.magic_prompt_providers,
            providerKey,
            preferences?.default_provider
          )

  // Resolve custom profile name
  let customProfileName: string | undefined
  if (provider && provider !== '__anthropic__') {
    const profile = preferences?.custom_cli_profiles?.find(
      p => p.name === provider
    )
    customProfileName = profile?.name
  }

  // Determine adaptive thinking
  const useAdaptive = providerSupportsAdaptiveThinking(
    selectedModel,
    provider,
    preferences?.custom_cli_profiles,
    cliVersion
  )
  const effortLevel =
    preferences?.magic_prompt_efforts?.[effortKey] ??
    (useAdaptive ? 'high' : undefined)

  // Build the investigation prompt (append fix directive when mode is yolo)
  const prompt = applyYoloInvestigationFixDirective(
    override?.prompt ??
      (await buildPrompt(worktreeId, type, preferences, projectId)),
    executionMode
  )

  const result = await invoke<{
    sessionId: string
    worktreeId: string
    status: string
  }>('start_background_investigation', {
    worktreeId,
    worktreePath,
    message: prompt,
    model: selectedModel,
    backend,
    provider,
    effortLevel,
    customProfileName,
    parallelExecutionPrompt:
      preferences?.magic_prompts?.parallel_execution ??
      DEFAULT_PARALLEL_EXECUTION_PROMPT,
    chromeEnabled: preferences?.chrome_enabled ?? false,
    aiLanguage: preferences?.ai_language,
    executionMode,
    forceNewSession: override?.forceNewSession,
    sessionId: override?.sessionId,
    issueContext: override?.issueContext,
  })

  const sessionId = result.sessionId

  // Register session-worktree mapping so streaming events can find the worktree
  const {
    setActiveSession,
    setSelectedModel,
    setSelectedProvider,
    setSelectedBackend,
    setExecutionMode,
    setExecutingMode,
    clearStreamingContent,
    clearToolCalls,
    clearStreamingContentBlocks,
    setLastSentMessage,
    setError,
    setSessionReviewing,
  } = useChatStore.getState()

  // `openSession: false` starts the run in the background: keep the user on
  // the session they are viewing.
  if (override?.openSession !== false) {
    setActiveSession(worktreeId, sessionId)
  }

  if (override?.openSession) {
    window.dispatchEvent(
      new CustomEvent('open-session-modal', {
        detail: { sessionId, worktreeId, worktreePath },
      })
    )
  }

  // Invalidate sessions query so ProjectCanvasView picks up the session
  queryClient.invalidateQueries({
    queryKey: chatQueryKeys.sessions(worktreeId),
  })

  // Mirror local pre-send state while backend owns session selection/config + send.
  setSelectedModel(sessionId, selectedModel)
  setSelectedProvider(sessionId, provider)
  setSelectedBackend(sessionId, backend)
  setExecutionMode(sessionId, executionMode)
  setExecutingMode(sessionId, executionMode)
  clearStreamingContent(sessionId)
  clearToolCalls(sessionId)
  clearStreamingContentBlocks(sessionId)
  setLastSentMessage(sessionId, prompt)
  setError(sessionId, null)
  setSessionReviewing(sessionId, false)

  logger.info('Background investigation started', {
    worktreeId,
    sessionId,
    type,
    model: selectedModel,
  })
}
