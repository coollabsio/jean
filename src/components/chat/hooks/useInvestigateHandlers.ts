import { useCallback, type RefObject } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { invoke, invokeForServer } from '@/lib/transport'
import { parseServerResourceKey, scopeLikeOwner } from '@/lib/server-resource'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { toast } from 'sonner'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { chatQueryKeys } from '@/services/chat'
import { projectsQueryKeys } from '@/services/projects'
import { buildMcpConfigJson } from '@/services/mcp'
import {
  providerSupportsAdaptiveThinking,
  resolveBackend,
  resolveSendReasoning,
  targetUsesEffort,
} from '@/lib/model-utils'
import { applyYoloInvestigationFixDirective } from '@/lib/investigation-prompt'
import { routeCurrentSessionMagicPrompt } from '@/lib/magic-prompt-pty'
import { openMagicPromptInTerminal } from '@/lib/magic-prompt-session'
import {
  DEFAULT_INVESTIGATE_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_PR_PROMPT,
  DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT,
  DEFAULT_INVESTIGATE_ADVISORY_PROMPT,
  DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT,
  DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_ORBIT_TASK_PROMPT,
  DEFAULT_PARALLEL_EXECUTION_PROMPT,
  DEFAULT_MAGIC_PROMPT_MODES,
  resolveMagicPromptBackend,
  resolveMagicPromptProvider,
} from '@/types/preferences'
import type { Project, Worktree } from '@/types/projects'
import type {
  ThinkingLevel,
  EffortLevel,
  ExecutionMode,
  Session,
  McpServerInfo,
} from '@/types/chat'
import type { AppPreferences, CliBackend } from '@/types/preferences'
import type { InvestigateOverride } from './useMagicCommands'
import type {
  LoadedOrbitTaskContext,
  OrbitTaskContextContent,
} from '@/types/orbit'

// Re-export for the caller
export interface WorkflowRunDetail {
  workflowName: string
  runUrl: string
  runId: string
  branch: string
  displayTitle: string
  projectPath?: string | null
}

interface UseInvestigateHandlersParams {
  activeSessionId: string | null | undefined
  activeWorktreeId: string | null | undefined
  activeWorktreePath: string | null | undefined
  inputRef: RefObject<HTMLTextAreaElement | null>
  preferences: AppPreferences | undefined
  defaultBackend: string
  selectedModelRef: RefObject<string>
  selectedThinkingLevelRef: RefObject<ThinkingLevel>
  selectedEffortLevelRef: RefObject<EffortLevel>
  executionModeRef: RefObject<ExecutionMode>
  mcpServersDataRef: RefObject<McpServerInfo[] | undefined>
  enabledMcpServersRef: RefObject<string[]>
  activeWorktreeIdRef: RefObject<string | null | undefined>
  activeWorktreePathRef: RefObject<string | null | undefined>
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  sendMessage: { mutate: (args: any, opts?: any) => void }
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  setSessionProvider: { mutate: (args: any) => void }
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  setSessionBackend: { mutate: (args: any) => void }
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  setSessionModel: { mutate: (args: any) => void }
  createSession: {
    mutate: (
      args: { worktreeId: string; worktreePath: string },
      opts?: {
        onSuccess?: (session: { id: string }) => void
        onError?: (error: unknown) => void
      }
    ) => void
    mutateAsync: (args: {
      worktreeId: string
      worktreePath: string
    }) => Promise<Session>
  }
  resolveCustomProfile: (
    model: string,
    provider: string | null
  ) => { model: string; customProfileName: string | undefined }
  cliVersion: string | null
  worktreeProjectId: string | null | undefined
}

/**
 * Handles investigate issue/PR and investigate workflow run operations.
 * These are large async callbacks that build prompts from loaded contexts
 * and send investigation messages.
 */
export function useInvestigateHandlers({
  activeSessionId,
  activeWorktreeId,
  activeWorktreePath,
  inputRef,
  preferences,
  defaultBackend,
  selectedModelRef,
  selectedThinkingLevelRef,
  selectedEffortLevelRef,
  mcpServersDataRef,
  enabledMcpServersRef,
  activeWorktreeIdRef,
  activeWorktreePathRef,
  sendMessage,
  setSessionProvider,
  setSessionBackend,
  setSessionModel,
  createSession,
  resolveCustomProfile,
  cliVersion,
  worktreeProjectId,
}: UseInvestigateHandlersParams) {
  const queryClient = useQueryClient()

  const primeSessionSelection = useCallback(
    (
      sessionId: string,
      backend: Session['backend'],
      model: string,
      provider: string | null
    ) => {
      const now = Math.floor(Date.now() / 1000)

      queryClient.setQueryData(
        chatQueryKeys.session(sessionId),
        (old: Session | null | undefined) =>
          old
            ? {
                ...old,
                backend,
                selected_model: model,
                selected_provider: provider,
              }
            : {
                id: sessionId,
                name: '',
                order: 0,
                created_at: now,
                updated_at: now,
                messages: [],
                backend,
                selected_model: model,
                selected_provider: provider,
              }
      )
    },
    [queryClient]
  )

  /**
   * Create one new session per prompt in the worktree and send the prompt
   * there. Each session opens as soon as it is created and runs in parallel
   * with the others. `prepare` runs before the send (e.g. to scope a context).
   */
  const sendPromptsInNewSessions = useCallback(
    async ({
      worktreeId,
      worktreePath,
      prompts,
      backend,
      model,
      provider,
      customProfileName,
      executionMode,
      thinkingLevel,
      effortLevel,
    }: {
      worktreeId: string
      worktreePath: string
      prompts: {
        prompt: string
        prepare?: (sessionId: string) => Promise<void>
      }[]
      backend: CliBackend
      model: string
      provider: string | null
      customProfileName: string | undefined
      executionMode: ExecutionMode
      thinkingLevel: ThinkingLevel | undefined
      effortLevel: EffortLevel | null | undefined
    }) => {
      const sendInSession = (sessionId: string, prompt: string) => {
        const {
          addSendingSession,
          setLastSentMessage,
          setError,
          setExecutionMode,
          setExecutingMode,
          setEffortLevel,
        } = useChatStore.getState()

        setLastSentMessage(sessionId, prompt)
        setError(sessionId, null)
        addSendingSession(sessionId)
        setExecutionMode(sessionId, executionMode)
        setExecutingMode(sessionId, executionMode)
        if (effortLevel) setEffortLevel(sessionId, effortLevel)

        setSessionProvider.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          provider,
        })
        setSessionBackend.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          backend,
        })
        setSessionModel.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          model,
        })

        sendMessage.mutate(
          {
            sessionId,
            worktreeId,
            worktreePath,
            message: prompt,
            model,
            executionMode,
            thinkingLevel,
            effortLevel,
            mcpConfig: buildMcpConfigJson(
              mcpServersDataRef.current ?? [],
              enabledMcpServersRef.current,
              backend
            ),
            customProfileName,
            parallelExecutionPrompt:
              preferences?.magic_prompts?.parallel_execution ??
              DEFAULT_PARALLEL_EXECUTION_PROMPT,
            chromeEnabled: preferences?.chrome_enabled ?? false,
            aiLanguage: preferences?.ai_language,
            backend,
          },
          { onSettled: () => inputRef.current?.focus() }
        )
      }

      // Sequential on purpose: each session must fully create + send before
      // the next. TanStack Query only guarantees per-call callbacks for the
      // latest consecutive mutate observer; parallel createSession races
      // leave earlier sessions empty. Do not Promise.all.
      const baseSessionId = useChatStore.getState().activeSessionIds[worktreeId]
      for (const { prompt, prepare } of prompts) {
        try {
          // react-doctor-disable-next-line react-doctor/async-await-in-loop -- sessions must be created in order; see comment above
          const terminalSession = await openMagicPromptInTerminal({
            newSessionKind: preferences?.default_new_session_kind,
            worktreeId,
            worktreePath,
            name: 'Investigate',
            prompt,
            promptBackend: backend,
            executionMode,
            prepare,
          })
          if (terminalSession) continue
        } catch (error) {
          console.error(
            '[NEW-SESSIONS] Failed to open terminal session:',
            error
          )
          continue
        }

        let session: Session
        try {
          // react-doctor-disable-next-line react-doctor/async-await-in-loop -- sessions must be created in order; see comment above
          session = await createSession.mutateAsync({
            worktreeId,
            worktreePath,
          })
        } catch (error) {
          console.error('[NEW-SESSIONS] Failed to create session:', error)
          continue
        }

        if (prepare) {
          try {
            // react-doctor-disable-next-line react-doctor/async-await-in-loop -- context must be scoped before this session's send
            await prepare(session.id)
          } catch (error) {
            console.error('[NEW-SESSIONS] Failed to prepare session:', error)
          }
        }

        const {
          setActiveSession,
          copySessionSettings,
          setSelectedBackend,
          setSelectedModel,
          setSelectedProvider,
        } = useChatStore.getState()
        if (baseSessionId) {
          copySessionSettings(baseSessionId, session.id)
        }
        setSelectedBackend(session.id, backend)
        setSelectedModel(session.id, model)
        setSelectedProvider(session.id, provider)
        primeSessionSelection(session.id, backend, model, provider)
        setActiveSession(worktreeId, session.id)
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
        sendInSession(session.id, prompt)
      }
    },
    [
      sendMessage,
      createSession,
      queryClient,
      preferences?.default_new_session_kind,
      preferences?.magic_prompts?.parallel_execution,
      preferences?.chrome_enabled,
      preferences?.ai_language,
      setSessionProvider,
      setSessionBackend,
      setSessionModel,
      inputRef,
      mcpServersDataRef,
      enabledMcpServersRef,
      primeSessionSelection,
    ]
  )

  const handleInvestigate = useCallback(
    async (
      type:
        | 'issue'
        | 'pr'
        | 'security-alert'
        | 'advisory'
        | 'linear-issue'
        | 'sentry-issue'
        | 'orbit-task',
      override?: InvestigateOverride,
      options?: { separate?: boolean }
    ) => {
      if (!activeSessionId || !activeWorktreeId || !activeWorktreePath) return

      const modelKey =
        type === 'issue'
          ? 'investigate_issue_model'
          : type === 'pr'
            ? 'investigate_pr_model'
            : type === 'security-alert'
              ? 'investigate_security_alert_model'
              : type === 'linear-issue'
                ? 'investigate_linear_issue_model'
                : type === 'sentry-issue'
                  ? 'investigate_sentry_issue_model'
                  : type === 'orbit-task'
                    ? 'investigate_orbit_task_model'
                    : ('investigate_advisory_model' as const)
      const providerKey =
        type === 'issue'
          ? 'investigate_issue_provider'
          : type === 'pr'
            ? 'investigate_pr_provider'
            : type === 'security-alert'
              ? 'investigate_security_alert_provider'
              : type === 'linear-issue'
                ? 'investigate_linear_issue_provider'
                : type === 'sentry-issue'
                  ? 'investigate_sentry_issue_provider'
                  : type === 'orbit-task'
                    ? 'investigate_orbit_task_provider'
                    : ('investigate_advisory_provider' as const)
      const backendKey =
        type === 'issue'
          ? 'investigate_issue_backend'
          : type === 'pr'
            ? 'investigate_pr_backend'
            : type === 'security-alert'
              ? 'investigate_security_alert_backend'
              : type === 'linear-issue'
                ? 'investigate_linear_issue_backend'
                : type === 'sentry-issue'
                  ? 'investigate_sentry_issue_backend'
                  : type === 'orbit-task'
                    ? 'investigate_orbit_task_backend'
                    : ('investigate_advisory_backend' as const)
      const modeKey =
        type === 'issue'
          ? 'investigate_issue_mode'
          : type === 'pr'
            ? 'investigate_pr_mode'
            : type === 'security-alert'
              ? 'investigate_security_alert_mode'
              : type === 'linear-issue'
                ? 'investigate_linear_issue_mode'
                : type === 'sentry-issue'
                  ? 'investigate_sentry_issue_mode'
                  : type === 'orbit-task'
                    ? 'investigate_orbit_task_mode'
                    : ('investigate_advisory_mode' as const)
      const effortKey =
        type === 'issue'
          ? 'investigate_issue_effort'
          : type === 'pr'
            ? 'investigate_pr_effort'
            : type === 'security-alert'
              ? 'investigate_security_alert_effort'
              : type === 'linear-issue'
                ? 'investigate_linear_issue_effort'
                : type === 'sentry-issue'
                  ? 'investigate_sentry_issue_effort'
                  : type === 'orbit-task'
                    ? 'investigate_orbit_task_effort'
                    : ('investigate_advisory_effort' as const)
      const investigateMode =
        preferences?.magic_prompt_modes?.[modeKey] ??
        DEFAULT_MAGIC_PROMPT_MODES[modeKey]
      const investigateModel =
        override?.model ??
        preferences?.magic_prompt_models?.[modelKey] ??
        selectedModelRef.current
      const resolvedInvestigateProvider = resolveMagicPromptProvider(
        preferences?.magic_prompt_providers,
        providerKey,
        preferences?.default_provider
      )
      const investigateProvider =
        override?.backend && override.backend !== 'claude'
          ? null
          : resolvedInvestigateProvider
      const { customProfileName: resolvedInvestigateProfile } =
        resolveCustomProfile(investigateModel, investigateProvider)

      let prompt: string
      // One prompt per loaded issue/PR when investigating separately.
      let separateTargets:
        | { kind: 'issue' | 'pr'; number: number; prompt: string }[]
        | null = null

      if (type === 'issue') {
        const contexts = await queryClient.fetchQuery({
          queryKey: [
            'investigate-contexts',
            'issue',
            activeSessionId,
            activeWorktreeId,
          ],
          queryFn: () =>
            invoke<{ number: number }[]>('list_loaded_issue_contexts', {
              sessionId: activeSessionId,
              worktreeId: activeWorktreeId,
            }),
          staleTime: 0,
        })
        if ((contexts ?? []).length === 0) {
          toast.error('No issue context loaded for this session or worktree')
          return
        }
        const customPrompt = preferences?.magic_prompts?.investigate_issue
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_ISSUE_PROMPT
        const render = (numbers: number[]) =>
          template
            .replace(
              /\{issueWord\}/g,
              numbers.length === 1 ? 'issue' : 'issues'
            )
            .replace(/\{issueRefs\}/g, numbers.map(n => `#${n}`).join(', '))
        const numbers = (contexts ?? []).map(c => c.number)
        prompt = render(numbers)
        if (options?.separate && numbers.length > 1) {
          separateTargets = numbers.map(number => ({
            kind: 'issue',
            number,
            prompt: render([number]),
          }))
        }
      } else if (type === 'pr') {
        const contexts = await queryClient.fetchQuery({
          queryKey: [
            'investigate-contexts',
            'pr',
            activeSessionId,
            activeWorktreeId,
          ],
          queryFn: () =>
            invoke<{ number: number }[]>('list_loaded_pr_contexts', {
              sessionId: activeSessionId,
              worktreeId: activeWorktreeId,
            }),
          staleTime: 0,
        })
        if ((contexts ?? []).length === 0) {
          toast.error('No PR context loaded for this session or worktree')
          return
        }
        const customPrompt = preferences?.magic_prompts?.investigate_pr
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_PR_PROMPT
        const render = (numbers: number[]) =>
          template
            .replace(/\{prWord\}/g, numbers.length === 1 ? 'PR' : 'PRs')
            .replace(/\{prRefs\}/g, numbers.map(n => `#${n}`).join(', '))
        const numbers = (contexts ?? []).map(c => c.number)
        prompt = render(numbers)
        if (options?.separate && numbers.length > 1) {
          separateTargets = numbers.map(number => ({
            kind: 'pr',
            number,
            prompt: render([number]),
          }))
        }
      } else if (type === 'security-alert') {
        const contexts = await queryClient.fetchQuery({
          queryKey: [
            'investigate-contexts',
            'security-alert',
            activeWorktreeId,
          ],
          queryFn: () =>
            invoke<{ number: number; packageName: string; severity: string }[]>(
              'list_loaded_security_contexts',
              { sessionId: activeWorktreeId }
            ),
          staleTime: 0,
        })
        const refs = (contexts ?? [])
          .map(c => `#${c.number} ${c.packageName} (${c.severity})`)
          .join(', ')
        const word = (contexts ?? []).length === 1 ? 'alert' : 'alerts'
        const customPrompt =
          preferences?.magic_prompts?.investigate_security_alert
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT
        prompt = template
          .replace(/\{alertWord\}/g, word)
          .replace(/\{alertRefs\}/g, refs)
      } else if (type === 'linear-issue') {
        const projectId = worktreeProjectId ?? ''
        const [contexts, contentItems] = await Promise.all([
          queryClient.fetchQuery({
            queryKey: [
              'investigate-contexts',
              'linear-issue',
              activeWorktreeId,
            ],
            queryFn: () =>
              invoke<
                {
                  identifier: string
                  title: string
                  commentCount: number
                  projectName: string
                }[]
              >('list_loaded_linear_issue_contexts', {
                sessionId: activeWorktreeId,
                worktreeId: activeWorktreeId,
                projectId,
              }),
            staleTime: 0,
          }),
          invoke<{ identifier: string; title: string; content: string }[]>(
            'get_linear_issue_context_contents',
            {
              sessionId: activeWorktreeId,
              worktreeId: activeWorktreeId,
              projectId,
            }
          ),
        ])
        const refs = (contexts ?? []).map(c => c.identifier).join(', ')
        const word = (contexts ?? []).length === 1 ? 'issue' : 'issues'
        const linearContext = (contentItems ?? [])
          .map(c => c.content)
          .join('\n\n---\n\n')
        const customPrompt =
          preferences?.magic_prompts?.investigate_linear_issue
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT
        prompt = template
          .replace(/\{linearWord\}/g, word)
          .replace(/\{linearRefs\}/g, refs)
          .replace(/\{linearContext\}/g, linearContext)
      } else if (type === 'sentry-issue') {
        const contexts = await invoke<
          {
            id: string
            shortId: string
            title: string
            permalink: string
            content: string
          }[]
        >('get_sentry_issue_context_contents', {
          sessionId: activeSessionId ?? activeWorktreeId,
          worktreeId: activeWorktreeId,
          projectId: worktreeProjectId ?? '',
        })
        if (contexts.length === 0) {
          toast.error('No Sentry issue context loaded for this worktree')
          return
        }
        const refs = contexts.map(context => context.shortId).join(', ')
        const word = contexts.length === 1 ? 'issue' : 'issues'
        const content = contexts
          .map(context => context.content)
          .join('\n\n---\n\n')
        const customPrompt =
          preferences?.magic_prompts?.investigate_sentry_issue
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT
        prompt = template
          .replace(/\{sentryWord\}/g, word)
          .replace(/\{sentryRefs\}/g, refs)
          .replace(/\{sentryContext\}/g, content)
      } else if (type === 'orbit-task') {
        const args = {
          sessionId: activeSessionId,
          worktreeId: activeWorktreeId,
          projectId: worktreeProjectId ?? '',
        }
        const [contexts, contentItems] = await Promise.all([
          invoke<LoadedOrbitTaskContext[]>(
            'list_loaded_orbit_task_contexts',
            args
          ),
          invoke<OrbitTaskContextContent[]>(
            'get_orbit_task_context_contents',
            args
          ),
        ])
        if ((contexts ?? []).length === 0) {
          toast.error('No Orbit task context loaded for this worktree')
          return
        }
        const refs = contexts.map(c => c.identifier).join(', ')
        const word = contexts.length === 1 ? 'task' : 'tasks'
        const orbitContext = (contentItems ?? [])
          .map(c => c.content)
          .join('\n\n---\n\n')
        const customPrompt = preferences?.magic_prompts?.investigate_orbit_task
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_ORBIT_TASK_PROMPT
        prompt = template
          .replace(/\{orbitWord\}/g, word)
          .replace(/\{orbitRefs\}/g, refs)
          .replace(/\{orbitContext\}/g, () => orbitContext)
      } else {
        const contexts = await queryClient.fetchQuery({
          queryKey: ['investigate-contexts', 'advisory', activeWorktreeId],
          queryFn: () =>
            invoke<{ ghsaId: string; severity: string; summary: string }[]>(
              'list_loaded_advisory_contexts',
              { sessionId: activeWorktreeId }
            ),
          staleTime: 0,
        })
        const refs = (contexts ?? [])
          .map(c => `${c.ghsaId} (${c.severity})`)
          .join(', ')
        const word = (contexts ?? []).length === 1 ? 'advisory' : 'advisories'
        const customPrompt = preferences?.magic_prompts?.investigate_advisory
        const template =
          customPrompt && customPrompt.trim()
            ? customPrompt
            : DEFAULT_INVESTIGATE_ADVISORY_PROMPT
        prompt = template
          .replace(/\{advisoryWord\}/g, word)
          .replace(/\{advisoryRefs\}/g, refs)
      }

      // When magic-prompt mode is yolo, append an unconditional fix directive
      // and strip any anti-fix wording from the template/custom prompt.
      prompt = applyYoloInvestigationFixDirective(prompt, investigateMode)

      const investigateUseAdaptive = providerSupportsAdaptiveThinking(
        investigateModel,
        investigateProvider,
        preferences?.custom_cli_profiles,
        cliVersion
      )

      const investigateBackend =
        override?.backend ??
        resolveMagicPromptBackend(
          preferences?.magic_prompt_backends,
          backendKey,
          defaultBackend
        ) ??
        resolveBackend(investigateModel)

      // Prefer Magic Prompt effort override; fall back to session effort only for
      // Claude adaptive thinking. Effort-based backends (Grok/Codex/Pi/OpenCode)
      // must not inherit Claude thinking levels like "think".
      const investigateEffort =
        (preferences?.magic_prompt_efforts?.[effortKey] as
          | EffortLevel
          | null
          | undefined) ??
        (investigateUseAdaptive ? selectedEffortLevelRef.current : undefined)
      const usesEffortBackend = targetUsesEffort({
        backend: investigateBackend,
        model: investigateModel,
        provider: investigateProvider,
        customCliProfiles: preferences?.custom_cli_profiles,
        cliVersion,
      })
      const investigateThinkingLevel = usesEffortBackend
        ? undefined
        : selectedThinkingLevelRef.current

      if (separateTargets) {
        const worktreePath = activeWorktreePath
        await sendPromptsInNewSessions({
          worktreeId: activeWorktreeId,
          worktreePath,
          prompts: separateTargets.map(target => ({
            prompt: applyYoloInvestigationFixDirective(
              target.prompt,
              investigateMode
            ),
            // Scope the session to its own issue/PR instead of every
            // worktree-level context.
            prepare: sessionId =>
              invoke('attach_loaded_context_to_session', {
                sessionId,
                kind: target.kind,
                number: target.number,
                projectPath: worktreePath,
              }),
          })),
          backend: investigateBackend,
          model: investigateModel,
          provider: investigateProvider,
          customProfileName: resolvedInvestigateProfile,
          executionMode: investigateMode,
          thinkingLevel: investigateThinkingLevel,
          effortLevel: investigateEffort,
        })
        return
      }

      // Native CLI sessions have no chat composer. The prompt is already
      // rendered the same way; write it into the open PTY instead of sendMessage.
      if (routeCurrentSessionMagicPrompt(activeSessionId, prompt) !== 'chat') {
        return
      }

      const {
        addSendingSession,
        setLastSentMessage,
        setError,
        setSelectedModel,
        setSelectedProvider,
        setExecutingMode,
      } = useChatStore.getState()

      setLastSentMessage(activeSessionId, prompt)
      setError(activeSessionId, null)
      addSendingSession(activeSessionId)
      setSelectedModel(activeSessionId, investigateModel)
      setSelectedProvider(activeSessionId, investigateProvider)
      setExecutingMode(activeSessionId, investigateMode)

      setSessionProvider.mutate({
        sessionId: activeSessionId,
        worktreeId: activeWorktreeId,
        worktreePath: activeWorktreePath,
        provider: investigateProvider,
      })

      setSessionBackend.mutate({
        sessionId: activeSessionId,
        worktreeId: activeWorktreeId,
        worktreePath: activeWorktreePath,
        backend: investigateBackend,
      })
      setSessionModel.mutate({
        sessionId: activeSessionId,
        worktreeId: activeWorktreeId,
        worktreePath: activeWorktreePath,
        model: investigateModel,
      })

      {
        const {
          setSelectedBackend: setZustandBackend,
          setSelectedModel: setZustandModel,
          setEffortLevel,
        } = useChatStore.getState()
        setZustandBackend(activeSessionId, investigateBackend)
        setZustandModel(activeSessionId, investigateModel)
        if (investigateEffort) {
          setEffortLevel(activeSessionId, investigateEffort)
        }
      }
      primeSessionSelection(
        activeSessionId,
        investigateBackend,
        investigateModel,
        investigateProvider
      )

      sendMessage.mutate(
        {
          sessionId: activeSessionId,
          worktreeId: activeWorktreeId,
          worktreePath: activeWorktreePath,
          message: prompt,
          model: investigateModel,
          executionMode: investigateMode,
          thinkingLevel: investigateThinkingLevel,
          effortLevel: investigateEffort,
          mcpConfig: buildMcpConfigJson(
            mcpServersDataRef.current ?? [],
            enabledMcpServersRef.current,
            investigateBackend
          ),
          customProfileName: resolvedInvestigateProfile,
          parallelExecutionPrompt:
            preferences?.magic_prompts?.parallel_execution ??
            DEFAULT_PARALLEL_EXECUTION_PROMPT,
          chromeEnabled: preferences?.chrome_enabled ?? false,
          aiLanguage: preferences?.ai_language,
          backend: investigateBackend,
        },
        { onSettled: () => inputRef.current?.focus() }
      )
    },
    [
      activeSessionId,
      activeWorktreeId,
      activeWorktreePath,
      sendMessage,
      queryClient,
      preferences?.magic_prompts?.investigate_issue,
      preferences?.magic_prompts?.investigate_pr,
      preferences?.magic_prompts?.investigate_security_alert,
      preferences?.magic_prompts?.investigate_advisory,
      preferences?.magic_prompts?.investigate_linear_issue,
      preferences?.magic_prompts?.investigate_sentry_issue,
      preferences?.magic_prompts?.investigate_orbit_task,
      preferences?.default_provider,
      preferences?.magic_prompts?.parallel_execution,
      preferences?.magic_prompt_models,
      preferences?.magic_prompt_providers,
      preferences?.magic_prompt_backends,
      preferences?.magic_prompt_modes,
      preferences?.magic_prompt_efforts,
      preferences?.custom_cli_profiles,
      preferences?.chrome_enabled,
      preferences?.ai_language,
      setSessionProvider,
      setSessionBackend,
      setSessionModel,
      resolveCustomProfile,
      cliVersion,
      inputRef,
      selectedModelRef,
      selectedThinkingLevelRef,
      selectedEffortLevelRef,
      mcpServersDataRef,
      enabledMcpServersRef,
      worktreeProjectId,
      defaultBackend,
      primeSessionSelection,
      sendPromptsInNewSessions,
    ]
  )

  const handleInvestigateWorkflowRun = useCallback(
    async (detail: WorkflowRunDetail) => {
      const customPrompt = preferences?.magic_prompts?.investigate_workflow_run
      const template =
        customPrompt && customPrompt.trim()
          ? customPrompt
          : DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT

      const investigateModel =
        preferences?.magic_prompt_models?.investigate_workflow_run_model ??
        selectedModelRef.current
      const investigateMode =
        preferences?.magic_prompt_modes?.investigate_workflow_run_mode ??
        DEFAULT_MAGIC_PROMPT_MODES.investigate_workflow_run_mode
      const prompt = applyYoloInvestigationFixDirective(
        template
          .replace(/\{workflowName\}/g, detail.workflowName)
          .replace(/\{runUrl\}/g, detail.runUrl)
          .replace(/\{runId\}/g, detail.runId)
          .replace(/\{branch\}/g, detail.branch)
          .replace(/\{displayTitle\}/g, detail.displayTitle),
        investigateMode
      )
      const investigateProvider = resolveMagicPromptProvider(
        preferences?.magic_prompt_providers,
        'investigate_workflow_run_provider',
        preferences?.default_provider
      )
      const { customProfileName: resolvedInvestigateProfile } =
        resolveCustomProfile(investigateModel, investigateProvider)

      // Find the right worktree for this branch
      let targetWorktreeId: string | null = null
      let targetWorktreePath: string | null = null

      // The run's project lives on the active worktree's server; remote
      // project ids are scoped like that worktree's id.
      let workflowProject: Project | undefined
      if (detail.projectPath) {
        const ownerKey = activeWorktreeIdRef.current ?? ''
        const serverId =
          parseServerResourceKey(ownerKey)?.serverId ?? LOCAL_SERVER_ID
        const projects =
          serverId === LOCAL_SERVER_ID
            ? await queryClient.fetchQuery({
                queryKey: projectsQueryKeys.list(),
                queryFn: () => invoke<Project[]>('list_projects'),
                staleTime: 1000 * 60,
              })
            : (await invokeForServer<Project[]>(serverId, 'list_projects')).map(
                p => ({ ...p, id: scopeLikeOwner(ownerKey, p.id) })
              )
        const project = projects?.find(p => p.path === detail.projectPath)
        workflowProject = project

        if (project) {
          let worktrees: Worktree[] = []
          try {
            worktrees = await queryClient.fetchQuery({
              queryKey: projectsQueryKeys.worktrees(project.id),
              queryFn: () =>
                invoke<Worktree[]>('list_worktrees', {
                  projectId: project.id,
                }),
              staleTime: 1000 * 60,
            })
          } catch (err) {
            console.error('[INVESTIGATE-WF] Failed to fetch worktrees:', err)
          }

          const isUsable = (w: Worktree) => !w.status || w.status === 'ready'

          if (worktrees.length > 0) {
            const matching = worktrees.find(
              w => w.branch === detail.branch && isUsable(w)
            )
            if (matching) {
              targetWorktreeId = matching.id
              targetWorktreePath = matching.path
            } else {
              const base = worktrees.find(w => isUsable(w))
              if (base) {
                targetWorktreeId = base.id
                targetWorktreePath = base.path
              }
            }
          }

          if (!targetWorktreeId) {
            try {
              const baseSession = await invoke<Worktree>(
                'create_base_session',
                { projectId: project.id }
              )
              queryClient.invalidateQueries({
                queryKey: projectsQueryKeys.worktrees(project.id),
              })
              targetWorktreeId = baseSession.id
              targetWorktreePath = baseSession.path
            } catch (error) {
              console.error(
                '[INVESTIGATE-WF] Failed to create base session:',
                error
              )
              toast.error(`Failed to open base session: ${error}`)
              return
            }
          }
        }
      }

      // Final fallback: use active worktree
      if (!targetWorktreeId || !targetWorktreePath) {
        targetWorktreeId = activeWorktreeIdRef.current ?? null
        targetWorktreePath = activeWorktreePathRef.current ?? null
      }

      if (!targetWorktreeId || !targetWorktreePath) {
        console.error('[INVESTIGATE-WF] No worktree found at all, aborting')
        toast.error('No worktree found for this branch')
        return
      }

      const worktreeId = targetWorktreeId
      const worktreePath = targetWorktreePath

      const projectForBackend = workflowProject

      const investigateUseAdaptive = providerSupportsAdaptiveThinking(
        investigateModel,
        investigateProvider,
        preferences?.custom_cli_profiles,
        cliVersion
      )

      const investigateBackend =
        resolveMagicPromptBackend(
          preferences?.magic_prompt_backends,
          'investigate_workflow_run_backend',
          projectForBackend?.default_backend ?? defaultBackend
        ) ?? resolveBackend(investigateModel)

      // Prefer Magic Prompt effort override (e.g. Medium for Grok). Never fall
      // through to Claude thinking levels for effort-based backends.
      const investigateEffort =
        (preferences?.magic_prompt_efforts?.investigate_workflow_run_effort as
          | EffortLevel
          | null
          | undefined) ??
        (investigateUseAdaptive ? selectedEffortLevelRef.current : undefined)
      const usesEffortBackend = targetUsesEffort({
        backend: investigateBackend,
        model: investigateModel,
        provider: investigateProvider,
        customCliProfiles: preferences?.custom_cli_profiles,
        cliVersion,
      })
      const investigateThinkingLevel = usesEffortBackend
        ? undefined
        : selectedThinkingLevelRef.current

      const sendInvestigateMessage = (targetSessionId: string) => {
        const {
          addSendingSession,
          setLastSentMessage,
          setError,
          setSelectedModel,
          setSelectedProvider,
          setExecutingMode,
          setEffortLevel,
        } = useChatStore.getState()

        setLastSentMessage(targetSessionId, prompt)
        setError(targetSessionId, null)
        addSendingSession(targetSessionId)
        setSelectedModel(targetSessionId, investigateModel)
        setSelectedProvider(targetSessionId, investigateProvider)
        setExecutingMode(targetSessionId, investigateMode)
        if (investigateEffort) {
          setEffortLevel(targetSessionId, investigateEffort)
        }

        setSessionBackend.mutate({
          sessionId: targetSessionId,
          worktreeId,
          worktreePath,
          backend: investigateBackend,
        })
        setSessionModel.mutate({
          sessionId: targetSessionId,
          worktreeId,
          worktreePath,
          model: investigateModel,
        })
        setSessionProvider.mutate({
          sessionId: targetSessionId,
          worktreeId,
          worktreePath,
          provider: investigateProvider,
        })
        {
          const {
            setSelectedBackend: setZustandBackend,
            setSelectedModel: setZustandModel,
          } = useChatStore.getState()
          setZustandBackend(targetSessionId, investigateBackend)
          setZustandModel(targetSessionId, investigateModel)
        }
        primeSessionSelection(
          targetSessionId,
          investigateBackend,
          investigateModel,
          investigateProvider
        )

        sendMessage.mutate(
          {
            sessionId: targetSessionId,
            worktreeId,
            worktreePath,
            message: prompt,
            model: investigateModel,
            executionMode: investigateMode,
            thinkingLevel: investigateThinkingLevel,
            effortLevel: investigateEffort,
            mcpConfig: buildMcpConfigJson(
              mcpServersDataRef.current ?? [],
              enabledMcpServersRef.current,
              investigateBackend
            ),
            customProfileName: resolvedInvestigateProfile,
            parallelExecutionPrompt:
              preferences?.magic_prompts?.parallel_execution ??
              DEFAULT_PARALLEL_EXECUTION_PROMPT,
            chromeEnabled: preferences?.chrome_enabled ?? false,
            aiLanguage: preferences?.ai_language,
            backend: investigateBackend,
          },
          { onSettled: () => inputRef.current?.focus() }
        )
      }

      // Switch to the target worktree, create a new session, then send the prompt
      const { setActiveWorktree, setActiveSession } = useChatStore.getState()
      const { selectWorktree, expandProject } = useProjectsStore.getState()
      setActiveWorktree(worktreeId, worktreePath)
      selectWorktree(worktreeId)

      if (workflowProject) expandProject(workflowProject.id)

      try {
        const terminalSession = await openMagicPromptInTerminal({
          newSessionKind: preferences?.default_new_session_kind,
          worktreeId,
          worktreePath,
          name: `Investigate: ${detail.workflowName}`,
          prompt,
          promptBackend: investigateBackend,
          executionMode: investigateMode,
        })
        if (terminalSession) return
      } catch (error) {
        console.error(
          '[INVESTIGATE-WF] Failed to open terminal session:',
          error
        )
        toast.error(`Failed to create session: ${error}`)
        return
      }

      createSession.mutate(
        { worktreeId, worktreePath },
        {
          onSuccess: session => {
            useChatStore
              .getState()
              .setSelectedBackend(session.id, investigateBackend)
            useChatStore
              .getState()
              .setSelectedModel(session.id, investigateModel)
            useChatStore
              .getState()
              .setSelectedProvider(session.id, investigateProvider)
            primeSessionSelection(
              session.id,
              investigateBackend,
              investigateModel,
              investigateProvider
            )
            setActiveSession(worktreeId, session.id)
            sendInvestigateMessage(session.id)
          },
          onError: error => {
            console.error('[INVESTIGATE-WF] Failed to create session:', error)
            toast.error(`Failed to create session: ${error}`)
          },
        }
      )
    },
    [
      sendMessage,
      createSession,
      queryClient,
      preferences?.magic_prompts?.investigate_workflow_run,
      preferences?.magic_prompt_models?.investigate_workflow_run_model,
      preferences?.default_new_session_kind,
      preferences?.default_provider,
      preferences?.magic_prompts?.parallel_execution,
      preferences?.magic_prompt_providers,
      preferences?.magic_prompt_backends,
      preferences?.magic_prompt_modes,
      preferences?.magic_prompt_efforts,
      preferences?.custom_cli_profiles,
      preferences?.chrome_enabled,
      preferences?.ai_language,
      setSessionProvider,
      setSessionBackend,
      setSessionModel,
      resolveCustomProfile,
      cliVersion,
      inputRef,
      activeWorktreeIdRef,
      activeWorktreePathRef,
      selectedModelRef,
      selectedThinkingLevelRef,
      selectedEffortLevelRef,
      mcpServersDataRef,
      enabledMcpServersRef,
      defaultBackend,
      primeSessionSelection,
    ]
  )

  const handleReviewComments = useCallback(
    async (
      promptOrPrompts: string | string[],
      options?: {
        executionMode?: ExecutionMode
        override?: InvestigateOverride
      }
    ) => {
      const worktreeId = activeWorktreeIdRef.current
      const worktreePath = activeWorktreePathRef.current
      if (!worktreeId || !worktreePath) return

      const override = options?.override
      const reviewCommentsModel =
        override?.model ??
        preferences?.magic_prompt_models?.review_comments_model ??
        selectedModelRef.current
      const reviewCommentsProvider =
        override?.backend && override.backend !== 'claude'
          ? null
          : resolveMagicPromptProvider(
              preferences?.magic_prompt_providers,
              'review_comments_provider',
              preferences?.default_provider
            )
      const { customProfileName: resolvedProfile } = resolveCustomProfile(
        reviewCommentsModel,
        reviewCommentsProvider
      )

      const reviewCommentsBackend =
        override?.backend ??
        resolveMagicPromptBackend(
          preferences?.magic_prompt_backends,
          'review_comments_backend',
          defaultBackend
        ) ??
        resolveBackend(reviewCommentsModel)

      const prompts = Array.isArray(promptOrPrompts)
        ? promptOrPrompts.filter(prompt => prompt.trim().length > 0)
        : [promptOrPrompts].filter(prompt => prompt.trim().length > 0)
      if (prompts.length === 0) return

      const requestedExecutionMode =
        options?.executionMode ??
        preferences?.magic_prompt_modes?.review_comments_mode ??
        DEFAULT_MAGIC_PROMPT_MODES.review_comments_mode

      const reasoning = resolveSendReasoning(
        targetUsesEffort({
          backend: reviewCommentsBackend,
          model: reviewCommentsModel,
          provider: reviewCommentsProvider,
          customCliProfiles: preferences?.custom_cli_profiles,
          cliVersion,
        }),
        selectedThinkingLevelRef.current,
        selectedEffortLevelRef.current
      )

      await sendPromptsInNewSessions({
        worktreeId,
        worktreePath,
        prompts: prompts.map(prompt => ({ prompt })),
        backend: reviewCommentsBackend,
        model: reviewCommentsModel,
        provider: reviewCommentsProvider,
        customProfileName: resolvedProfile,
        executionMode: requestedExecutionMode,
        thinkingLevel: reasoning.thinkingLevel,
        effortLevel: reasoning.effortLevel,
      })
    },
    [
      sendPromptsInNewSessions,
      preferences?.default_provider,
      preferences?.magic_prompt_models?.review_comments_model,
      preferences?.magic_prompt_providers,
      preferences?.magic_prompt_backends,
      preferences?.magic_prompt_modes,
      preferences?.custom_cli_profiles,
      resolveCustomProfile,
      cliVersion,
      activeWorktreeIdRef,
      activeWorktreePathRef,
      selectedModelRef,
      selectedThinkingLevelRef,
      selectedEffortLevelRef,
      defaultBackend,
    ]
  )

  return {
    handleInvestigate,
    handleInvestigateWorkflowRun,
    handleReviewComments,
  }
}
