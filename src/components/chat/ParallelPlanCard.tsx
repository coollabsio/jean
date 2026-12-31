import {
  useCallback,
  useId,
  useState,
  useSyncExternalStore,
  type ComponentProps,
} from 'react'
import { notifyManager, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, MoreHorizontal } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { ButtonGroup, ButtonGroupSeparator } from '@/components/ui/button-group'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { PickerPopover } from '@/components/ui/picker-popover'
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
  planMessage,
  splitPart,
  type DelegateAgent,
  type PlanTask,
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

/** Values of the "…" menu. On mobile, they fill the row for the thumb. */
const OPTION_TRIGGER_CLASS =
  'justify-self-end max-md:h-12 max-md:w-full max-md:justify-end max-md:text-base'

const NO_QUESTIONS: InlineQuestion[] = []

/**
 * The open work from the recap as one task list, and the questions of the same
 * message. One click sends the answers and starts the picked tasks: in
 * parallel (one sub-session per task, except the tasks of this session), or
 * with "Run in this session" one by one here. The model and reasoning come from
 * Settings → Magic Prompts → Parallel Execution; a change here is for this
 * start only. The review of the results is off, done by this session, or done by
 * one more sub-session per part, by default on the model of this session.
 */
export function ParallelPlanCard({
  tasks,
  questions = NO_QUESTIONS,
  worktreeId,
  sessionId,
  disabled,
  onSend,
}: {
  tasks: PlanTask[]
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
  const listId = useId()
  const [picks, setPicks] = useState<number[][]>([])
  /** Indexes of the tasks that do not start */
  const [cleared, setCleared] = useState<number[]>(() =>
    tasks.flatMap(({ picked }, index) => (picked ? [] : [index]))
  )
  const [picked, setPicked] = useState<AgentChoice | null>(null)
  const [partAgents, setPartAgents] = useState<Record<number, AgentChoice>>({})
  const [expanded, setExpanded] = useState(true)
  const [optionsOpen, setOptionsOpen] = useState(false)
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
    cleared.length === 0 ? true : cleared.length < tasks.length && 'mixed'
  const chosen = tasks.flatMap((task, index) =>
    cleared.includes(index)
      ? []
      : [
          {
            task: task.text,
            agent: toAgent(partAgents[index] ?? worker),
            delegated: !task.own,
          },
        ]
  )
  const delegated = chosen.filter(task => task.delegated)
  const answered = picks.some(selected => selected.length > 0)
  // Tasks of this session do not count: their rows say "this session"
  const started = delegated.length || chosen.length
  const count = `${started} ${delegated.length > 0 ? 'sub-agent' : 'task'}${started === 1 ? '' : 's'}`
  const canStart =
    delegated.length === 0 ||
    (backends.includes(worker.backend) &&
      (!reviewsInSubSessions || backends.includes(reviewer.backend)))

  /** `here`: this session does all picked tasks, without sub-agents */
  const send = (here = false) =>
    onSend(
      planMessage({
        answer: answered ? inlineQuestionsAnswer(questions, picks) : '',
        unanswered: questions.length > 0 && !answered,
        parallel: here ? [] : delegated,
        own: chosen
          .filter(task => here || !task.delegated)
          .map(({ task }) => task),
        cleared: tasks
          .filter((_, index) => cleared.includes(index))
          .map(({ text }) => text),
        review: reviewsInSubSessions
          ? { mode: 'sub_sessions', reviewer: toAgent(reviewer) }
          : { mode: reviewMode?.value === 'off' ? 'off' : 'parent' },
      })
    )

  return (
    <section
      aria-label="Next steps"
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
        <div className={cn('flex', questions.length > 0 && 'mt-3')}>
          <button
            type="button"
            disabled={disabled}
            aria-label="All next steps"
            aria-pressed={allMark}
            onClick={() =>
              setCleared(chosen.length > 0 ? tasks.map((_, i) => i) : [])
            }
            className={cn(ANSWER_ROW_CLASS, 'w-auto shrink-0 pr-2.5')}
          >
            <PickMark picked={allMark} />
          </button>
          <button
            type="button"
            aria-expanded={expanded}
            aria-controls={listId}
            onClick={() => setExpanded(!expanded)}
            className={cn(
              ANSWER_ROW_CLASS,
              'flex-1 items-center gap-1.5 pl-0 text-base font-semibold'
            )}
          >
            Next steps
            {!expanded && (
              <span className="font-normal text-muted-foreground">
                ({tasks.length})
              </span>
            )}
            <ChevronDown
              className={cn(
                'size-4 text-muted-foreground transition-transform',
                !expanded && '-rotate-90'
              )}
            />
          </button>
        </div>
        <ol id={listId} hidden={!expanded}>
          {tasks.map(({ text, own }, index) => {
            const { title, detail } = splitPart(text)
            const picked = !cleared.includes(index)
            // On mobile, a row on the default model has only the arrow
            const ownModel = !!partAgents[index]
            return (
              <li
                key={`${index}-${text}`}
                className={cn(
                  'group/part flex items-start',
                  (own || ownModel) && 'max-md:flex-col'
                )}
              >
                <button
                  type="button"
                  disabled={disabled}
                  aria-pressed={picked}
                  onClick={() =>
                    setCleared(
                      picked
                        ? [...cleared, index]
                        : cleared.filter(i => i !== index)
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
                {picked && own && (
                  <span className="pb-1.5 text-xs text-muted-foreground max-md:pl-10 md:py-2 md:pr-3.5 md:pl-2">
                    this session
                  </span>
                )}
                {picked && !own && (
                  <div
                    className={cn(
                      'max-w-full md:shrink-0 md:py-1.5 md:pr-3.5 md:pl-2',
                      ownModel ? 'max-md:pb-1.5 max-md:pl-10' : 'shrink-0',
                      // With a mouse, "Default" shows only on the row in use
                      !ownModel &&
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
                        triggerClassName: cn(
                          'h-5',
                          !ownModel &&
                            'max-md:h-8 max-md:w-10 max-md:justify-center max-md:[&>span]:hidden'
                        ),
                      }
                    )}
                  </div>
                )}
              </li>
            )
          })}
        </ol>
      </div>
      <div className="flex max-w-full flex-wrap items-center gap-1 max-[379px]:gap-x-0">
        <ButtonGroup>
          <Button
            size="sm"
            className="max-[379px]:px-2"
            disabled={
              disabled || !canStart || (chosen.length === 0 && !answered)
            }
            onClick={() => send()}
          >
            {chosen.length === 0 ? 'Send answer' : `Start ${count}`}
          </Button>
          {delegated.length > 0 && (
            <>
              <ButtonGroupSeparator className="bg-background" />
              <Button
                size="sm"
                className="max-[379px]:px-2"
                disabled={disabled}
                onClick={() => send(true)}
              >
                Run in this session
              </Button>
            </>
          )}
        </ButtonGroup>
        {delegated.length > 0 && (
          <PickerPopover
            open={optionsOpen}
            onOpenChange={setOptionsOpen}
            title="Sub-agent options"
            description="Model of the sub-agents and review of the results."
            fullHeight={false}
            align="end"
            className="w-auto max-w-[calc(100vw-1rem)] px-3.5 py-2"
            trigger={
              <Button
                variant="ghost"
                size="icon"
                aria-label="Sub-agent options"
                className="h-8 w-7 text-muted-foreground"
                disabled={disabled}
              >
                <MoreHorizontal />
              </Button>
            }
          >
            <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-6 gap-y-1 text-sm max-md:gap-y-0 max-md:px-4 max-md:pt-1 max-md:text-base">
              <span className="text-muted-foreground">Sub-agents</span>
              {agentPicker(worker, setPicked, {
                triggerClassName: OPTION_TRIGGER_CLASS,
              })}
              <span className="text-muted-foreground">Review</span>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <button
                    type="button"
                    disabled={disabled}
                    className={cn(
                      'flex h-8 items-center gap-1.5 text-sm font-medium disabled:pointer-events-none disabled:opacity-50',
                      OPTION_TRIGGER_CLASS
                    )}
                  >
                    {reviewMode?.label}
                    <ChevronDown className="size-3.5 opacity-50" />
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
              {reviewsInSubSessions && (
                <>
                  <span className="text-muted-foreground">Reviewers</span>
                  {agentPicker(reviewer, setPickedReviewer, {
                    triggerClassName: OPTION_TRIGGER_CLASS,
                  })}
                </>
              )}
            </div>
          </PickerPopover>
        )}
      </div>
    </section>
  )
}
