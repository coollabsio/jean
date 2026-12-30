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
  inlineQuestionsAnswer,
  togglePick,
  type InlineQuestion,
} from './inline-question-utils'
import { InlineQuestionOptions } from './InlineQuestionOptions'
import {
  ANSWER_CARD_CLASS,
  ANSWER_ROW_CLASS,
  PickMark,
  QuestionRows,
} from './QuestionRows'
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

const NO_QUESTIONS: InlineQuestion[] = []

/**
 * Open work from the recap that can run in parallel, and the questions of the
 * same message. One click sends the answers and starts one sub-session per
 * picked part. The parts are folded into one row below a question. The model and reasoning come from
 * Settings → Magic Prompts → Parallel Execution; a change here is for this
 * start only. The review of the results is off, done by this session, or done by
 * one more sub-session per part, by default on the model of this session.
 */
export function ParallelPlanCard({
  parts,
  questions = NO_QUESTIONS,
  worktreeId,
  sessionId,
  disabled,
  onSend,
}: {
  parts: string[]
  questions?: InlineQuestion[]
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
  const [open, setOpen] = useState(questions.length === 0)
  const [picks, setPicks] = useState<number[][]>([])
  /** Indexes of the parts that do not start */
  const [dropped, setDropped] = useState<number[]>([])
  const [picked, setPicked] = useState<AgentChoice | null>(null)
  const [partAgents, setPartAgents] = useState<Record<number, AgentChoice>>({})
  const [pickedMode, setPickedMode] = useState<ParallelReviewMode | null>(null)
  const [pickedReviewer, setPickedReviewer] = useState<AgentChoice | null>(null)

  if (!preferences) {
    return questions.length > 0 ? (
      <InlineQuestionOptions
        questions={questions}
        disabled={disabled}
        onSend={onSend}
      />
    ) : null
  }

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

  const allMark =
    dropped.length === 0 ? true : dropped.length < parts.length && 'mixed'
  const chosen = parts.flatMap((part, index) =>
    dropped.includes(index)
      ? []
      : [{ part, agent: toAgent(partAgents[index] ?? worker) }]
  )
  const answered = picks.some(selected => selected.length > 0)
  const count = `${chosen.length} sub-agent${chosen.length === 1 ? '' : 's'}`
  const canStart =
    backends.includes(worker.backend) &&
    (!reviewsInSubSessions || backends.includes(reviewer.backend))

  const send = () => {
    const answer = answered ? inlineQuestionsAnswer(questions, picks) : ''
    onSend(
      chosen.length === 0
        ? answer
        : parallelPlanMessage(
            chosen.map(({ part }) => part),
            chosen.map(({ agent }) => agent),
            reviewsInSubSessions
              ? { mode: 'sub_sessions', reviewer: toAgent(reviewer) }
              : { mode: reviewMode?.value === 'off' ? 'off' : 'parent' },
            answer
          )
    )
  }

  return (
    <section
      aria-label="Run in parallel"
      className="mt-3 flex w-full flex-col items-start gap-2.5"
    >
      <div className={ANSWER_CARD_CLASS}>
        <QuestionRows
          questions={questions}
          picks={picks}
          disabled={disabled}
          onPick={(questionIndex, optionIndex) =>
            setPicks(current =>
              togglePick(questions, current, questionIndex, optionIndex)
            )
          }
        />
        <div className={cn('flex items-start', questions.length > 0 && 'mt-3')}>
          <button
            type="button"
            disabled={disabled}
            aria-label="Run in parallel"
            aria-pressed={allMark}
            onClick={() =>
              setDropped(chosen.length > 0 ? parts.map((_, i) => i) : [])
            }
            className={cn(ANSWER_ROW_CLASS, 'w-auto pr-2.5')}
          >
            <PickMark picked={allMark} />
          </button>
          <button
            type="button"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
            className={cn(ANSWER_ROW_CLASS, 'flex-1 pl-0')}
          >
            <span className="min-w-0 flex-1 truncate">
              Run {chosen.length === parts.length ? '' : `${chosen.length} of `}
              {parts.length} parts in parallel
              {!open && (
                <span className="ml-2 text-muted-foreground">
                  {parts
                    .filter((_, index) => !dropped.includes(index))
                    .map(part => splitPart(part).title.replaceAll('`', ''))
                    .join(', ')}
                </span>
              )}
            </span>
            <ChevronDown
              className={cn(
                'mt-0.5 size-3.5 shrink-0 text-muted-foreground transition-transform',
                open && 'rotate-180'
              )}
            />
          </button>
        </div>
        {open && (
          <ol className="pl-6.5">
            {parts.map((part, index) => {
              const { title, detail } = splitPart(part)
              const picked = !dropped.includes(index)
              return (
                <li
                  key={`${index}-${part}`}
                  className="group/part flex flex-col items-start md:flex-row"
                >
                  <button
                    type="button"
                    disabled={disabled}
                    aria-pressed={picked}
                    onClick={() =>
                      setDropped(
                        picked
                          ? [...dropped, index]
                          : dropped.filter(i => i !== index)
                      )
                    }
                    className={cn(ANSWER_ROW_CLASS, 'md:flex-1')}
                  >
                    <PickMark picked={picked} />
                    <span
                      className={cn(
                        'min-w-0 flex-1 break-words',
                        !picked && 'opacity-50'
                      )}
                    >
                      <InlineCode text={title} />
                      {detail && (
                        <span className="text-muted-foreground max-md:block md:ml-2">
                          <InlineCode text={detail} />
                        </span>
                      )}
                    </span>
                  </button>
                  {picked && (
                    <div
                      className={cn(
                        'max-w-full pb-1.5 max-md:pl-10 md:shrink-0 md:py-1.5 md:pr-3.5 md:pl-2',
                        // With a mouse, "Default" shows only on the row in use
                        !partAgents[index] &&
                          'md:opacity-0 md:group-focus-within/part:opacity-100 md:group-hover/part:opacity-100 md:has-data-[state=open]:opacity-100 md:pointer-coarse:opacity-100'
                      )}
                    >
                      {agentPicker(
                        partAgents[index] ?? {
                          backend: worker.backend,
                          model: DEFAULT_MODEL.value,
                        },
                        next => setPartAgent(index, next),
                        {
                          defaultModelOption: DEFAULT_MODEL,
                          triggerClassName: 'h-5',
                        }
                      )}
                    </div>
                  )}
                </li>
              )
            })}
          </ol>
        )}
      </div>
      <div className="flex max-w-full flex-wrap items-center gap-x-4 gap-y-1">
        <Button
          size="sm"
          disabled={disabled || (chosen.length > 0 ? !canStart : !answered)}
          onClick={send}
        >
          {chosen.length === 0
            ? 'Send answer'
            : answered
              ? `Send and start ${count}`
              : `Start ${count}`}
        </Button>
        {chosen.length > 0 && (
          <>
            {agentPicker(worker, setPicked)}
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <button
                  type="button"
                  disabled={disabled}
                  className="flex h-8 shrink-0 items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
                >
                  {reviewMode?.summary}
                  <ChevronDown className="size-3.5 opacity-50" />
                </button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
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
          </>
        )}
      </div>
    </section>
  )
}
