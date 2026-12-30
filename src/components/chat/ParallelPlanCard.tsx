import {
  useCallback,
  useState,
  useSyncExternalStore,
  type ComponentProps,
} from 'react'
import { notifyManager, useQueryClient } from '@tanstack/react-query'
import { ChevronDown } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { useMagicPreferences } from '@/services/magic'
import { cn } from '@/lib/utils'
import { parseServerResourceKey } from '@/lib/server-resource'
import { getModelImpliedBackend, resolveBackend } from '@/lib/model-utils'
import { resolveSelectedModelForBackend } from '@/lib/session-defaults'
import { chatQueryKeys } from '@/services/chat'
import type { Session } from '@/types/chat'
import {
  DEFAULT_MAGIC_PROMPT_MODELS,
  type CliBackend,
  type ParallelReviewMode,
} from '@/types/preferences'
import {
  AgentPicker,
  resolveAgentReasoning,
  type AgentChoice,
} from './AgentPicker'
import { DELEGATE_BACKENDS, delegateModelId } from './model-mention'
import {
  PARALLEL_REVIEW_MODES,
  parallelPlanMessage,
  splitPart,
  type DelegateAgent,
} from './parallel-plan-utils'

/** A part without its own model runs on the "Sub-agents" one. */
const DEFAULT_MODEL = { value: 'default', label: 'Default' }

/** Text with `code` spans, as the model writes file names. */
function InlineCode({ text }: { text: string }) {
  return text.split(/(`[^`]+`)/).map((piece, index) =>
    index % 2 ? (
      <code key={index} className="text-xs wrap-anywhere text-muted-foreground">
        {piece.slice(1, -1)}
      </code>
    ) : (
      piece
    )
  )
}

/**
 * Open work from the recap that can run in parallel. One click sends a message
 * that starts one sub-session per part. The model and reasoning come from
 * Settings → Magic Prompts → Parallel Execution; a change here is for this
 * start only. The review of the results is off, done by this session, or done by
 * one more sub-session per part, by default on the model of this session.
 */
export function ParallelPlanCard({
  parts,
  worktreeId,
  sessionId,
  disabled,
  onSend,
}: {
  parts: string[]
  worktreeId?: string | null
  sessionId: string
  disabled: boolean
  onSend: (text: string) => void
}) {
  const serverId = parseServerResourceKey(worktreeId ?? sessionId)?.serverId
  const preferences = useMagicPreferences({ worktreeId }, serverId)
  const { installedBackends } = useInstalledBackends({ serverId })
  const catalog = useReasoningCatalog({
    enabled: installedBackends.includes('opencode'),
  })
  const queryClient = useQueryClient()
  // The cached session, without a fetch of its own.
  const session = useSyncExternalStore(
    useCallback(
      onChange =>
        queryClient
          .getQueryCache()
          .subscribe(notifyManager.batchCalls(onChange)),
      [queryClient]
    ),
    () => queryClient.getQueryData<Session>(chatQueryKeys.session(sessionId))
  )
  const [picked, setPicked] = useState<AgentChoice | null>(null)
  const [partAgents, setPartAgents] = useState<Record<number, AgentChoice>>({})
  const [pickedMode, setPickedMode] = useState<ParallelReviewMode | null>(null)
  const [pickedReviewer, setPickedReviewer] = useState<AgentChoice | null>(null)

  if (!preferences) return null

  const defaultModel =
    preferences.magic_prompt_models?.parallel_execution_model ??
    DEFAULT_MAGIC_PROMPT_MODELS.parallel_execution_model
  const worker: AgentChoice = picked ?? {
    model: defaultModel,
    backend:
      (preferences.magic_prompt_backends
        ?.parallel_execution_backend as CliBackend | null) ??
      resolveBackend(defaultModel),
    level: preferences.magic_prompt_efforts?.parallel_execution_effort,
  }
  const backends = installedBackends.filter(b => DELEGATE_BACKENDS.has(b))

  const toAgent = (choice: AgentChoice): DelegateAgent => ({
    model: delegateModelId(choice.backend, choice.model),
    reasoning: resolveAgentReasoning(catalog, choice),
  })

  /** The model and level this session uses now. */
  const sessionChoice = (): AgentChoice => {
    const backend = (getModelImpliedBackend(session?.selected_model) ??
      session?.backend ??
      preferences.default_backend ??
      'claude') as CliBackend
    const choice = {
      backend,
      model: resolveSelectedModelForBackend(
        backend,
        session?.selected_model,
        preferences
      ),
    }
    return {
      ...choice,
      level:
        resolveAgentReasoning(catalog, choice)?.type === 'thinking'
          ? session?.selected_thinking_level
          : session?.selected_effort_level,
    }
  }

  const savedReviewModel = preferences.parallel_review_model
  const reviewer: AgentChoice =
    pickedReviewer ??
    (savedReviewModel
      ? {
          backend:
            (preferences.parallel_review_backend as CliBackend | null) ??
            resolveBackend(savedReviewModel),
          model: savedReviewModel,
          level: preferences.parallel_review_effort_level,
        }
      : sessionChoice())
  const reviewMode =
    PARALLEL_REVIEW_MODES.find(
      ({ value }) => value === (pickedMode ?? preferences.parallel_review_mode)
    ) ?? PARALLEL_REVIEW_MODES[1]
  const reviewsInSubSessions = reviewMode?.value === 'sub_sessions'

  const setPartAgent = (index: number, next: AgentChoice) =>
    setPartAgents(({ [index]: _, ...others }) =>
      next.model === DEFAULT_MODEL.value ? others : { ...others, [index]: next }
    )

  const agentPicker = (
    choice: AgentChoice,
    onChange: (next: AgentChoice) => void,
    options?: Pick<
      ComponentProps<typeof AgentPicker>,
      'triggerClassName' | 'defaultModelOption'
    >
  ) => (
    <AgentPicker
      {...options}
      plainTrigger
      disabled={disabled}
      choice={choice}
      onChange={onChange}
      catalog={catalog}
      backends={backends}
      profiles={preferences.custom_cli_profiles}
    />
  )

  return (
    <section
      aria-label="Run in parallel"
      className="mt-3 flex w-full flex-col items-start gap-2.5"
    >
      <h3 className="text-xs font-medium text-muted-foreground">
        Run in parallel
      </h3>
      <div className="w-full divide-y rounded-md bg-muted/60 text-sm">
        <ol className="flex flex-col gap-3 px-3.5 py-3 md:grid md:grid-cols-[fit-content(40%)_minmax(0,1fr)] md:gap-x-4 md:gap-y-2.5">
          {parts.map((part, index) => {
            const { title, detail } = splitPart(part)
            return (
              <li
                key={`${index}-${part}`}
                className="flex flex-col gap-0.5 md:contents"
              >
                {detail && (
                  <span className="break-words text-muted-foreground">
                    <InlineCode text={title} />
                  </span>
                )}
                <div
                  className={cn(
                    'flex min-w-0 flex-col items-start gap-x-4 gap-y-1 md:flex-row md:justify-between',
                    !detail && 'md:col-span-2'
                  )}
                >
                  <span className="min-w-0 max-w-full break-words">
                    <InlineCode text={detail || title} />
                  </span>
                  {agentPicker(
                    partAgents[index] ?? {
                      backend: worker.backend,
                      model: DEFAULT_MODEL.value,
                    },
                    next => setPartAgent(index, next),
                    {
                      defaultModelOption: DEFAULT_MODEL,
                      triggerClassName: 'h-5 md:shrink-0',
                    }
                  )}
                </div>
              </li>
            )
          })}
        </ol>
        <div className="flex h-10 items-center justify-between gap-4 px-3.5">
          <span className="shrink-0 text-muted-foreground">Sub-agents</span>
          {agentPicker(worker, setPicked)}
        </div>
        <div className="flex h-10 items-center justify-between gap-4 px-3.5">
          <span className="shrink-0 text-muted-foreground">Review</span>
          <div className="flex min-w-0 items-center gap-4">
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <button
                  type="button"
                  disabled={disabled}
                  aria-label={`Review: ${reviewMode?.label}`}
                  className="flex h-8 shrink-0 items-center gap-1.5 font-medium text-foreground disabled:pointer-events-none disabled:opacity-50"
                >
                  {reviewMode?.label}
                  <ChevronDown className="size-3.5 text-muted-foreground opacity-50" />
                </button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuRadioGroup
                  value={reviewMode?.value}
                  onValueChange={value =>
                    setPickedMode(value as ParallelReviewMode)
                  }
                >
                  {PARALLEL_REVIEW_MODES.map(
                    ({ value, label, description }) => (
                      <DropdownMenuRadioItem key={value} value={value}>
                        {label}
                        <span className="ml-auto pl-4 text-xs text-muted-foreground">
                          {description}
                        </span>
                      </DropdownMenuRadioItem>
                    )
                  )}
                </DropdownMenuRadioGroup>
              </DropdownMenuContent>
            </DropdownMenu>
            {reviewsInSubSessions && agentPicker(reviewer, setPickedReviewer)}
          </div>
        </div>
      </div>
      <Button
        size="sm"
        disabled={
          disabled ||
          !backends.includes(worker.backend) ||
          (reviewsInSubSessions && !backends.includes(reviewer.backend))
        }
        onClick={() =>
          onSend(
            parallelPlanMessage(
              parts,
              parts.map((_, index) => toAgent(partAgents[index] ?? worker)),
              reviewsInSubSessions
                ? { mode: 'sub_sessions', reviewer: toAgent(reviewer) }
                : { mode: reviewMode?.value === 'off' ? 'off' : 'parent' }
            )
          )
        }
      >
        Start {parts.length} sub-agents
      </Button>
    </section>
  )
}
