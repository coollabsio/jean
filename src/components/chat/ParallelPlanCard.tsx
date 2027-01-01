import {
  useCallback,
  useId,
  useState,
  useSyncExternalStore,
  type ComponentProps,
} from 'react'
import { notifyManager, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  ChevronDown,
  GitFork,
  MessageSquare,
  MoreHorizontal,
} from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { ButtonGroup, ButtonGroupSeparator } from '@/components/ui/button-group'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { PickerPopover } from '@/components/ui/picker-popover'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { useMagicPreferences } from '@/services/magic'
import { invoke } from '@/lib/transport'
import { cn } from '@/lib/utils'
import { parseServerResourceKey } from '@/lib/server-resource'
import { getModelImpliedBackend, resolveBackend } from '@/lib/model-utils'
import { resolveSelectedModelForBackend } from '@/lib/session-defaults'
import { chatQueryKeys } from '@/services/chat'
import { useChatStore } from '@/store/chat-store'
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
  PICK_BUTTON_CLASS,
  PICK_GROUP_CLASS,
  PICK_LIST_CLASS,
  PickPanel,
  pickRowClass,
  QuestionRows,
} from './QuestionRows'
import {
  PARALLEL_REVIEW_MODES,
  directStart,
  ownTasksMessage,
  partFiles,
  planMessage,
  splitPart,
  splitTaskIds,
  type DelegateAgent,
  type ParallelStart,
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

/** Where the tasks run */
const TASK_GROUPS = [
  {
    own: true,
    label: 'In this session',
    hint: 'Runs here',
    Icon: MessageSquare,
  },
  {
    own: false,
    label: 'In parallel',
    hint: 'One sub-agent per task',
    Icon: GitFork,
  },
]

const plural = (count: number, noun: string) =>
  `${count} ${noun}${count === 1 ? '' : 's'}`

const NO_QUESTIONS: InlineQuestion[] = []

/** False when nothing started and the main session must divide the work. */
async function startParallelTasks(
  sessionId: string,
  start: ParallelStart
): Promise<boolean> {
  try {
    const { started } = await invoke<{ started: number }>(
      'start_parallel_tasks',
      {
        sessionId,
        executionMode: useChatStore.getState().getExecutionMode(sessionId),
        ...start,
      }
    )
    return started > 0
  } catch (error) {
    // A connected server with an older Jean
    if (String(error).includes('Unknown command')) return false
    throw error
  }
}

/**
 * The open work from the recap, grouped by where it runs, and the questions of
 * the same message. One click sends the answers and starts the picked tasks: in
 * parallel (one sub-session per task, except the tasks of this session), or
 * with "Run in this session" one by one here. Jean starts the sub-sessions itself when
 * it can (`directStart`), and this session gets a message with only its own
 * tasks; otherwise this session starts them. The model and reasoning come from
 * Settings → Magic Prompts → Parallel Execution; a change here is for this
 * start only. The review of the results is off, done by this session, or done by
 * one more sub-session per part, by default on the model of this session.
 */
export function ParallelPlanCard({
  tasks,
  questions = NO_QUESTIONS,
  worktreeId,
  sessionId,
  disabled: chatDisabled,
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
  /** Labels of the folded groups */
  const [folded, setFolded] = useState<string[]>([])
  const [starting, setStarting] = useState(false)
  const disabled = chatDisabled || starting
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
  const ownCount = chosen.length - delegated.length
  const summary = [
    delegated.length > 0 && plural(delegated.length, 'sub-agent'),
    ownCount > 0 && `${ownCount} here`,
  ]
    .filter(Boolean)
    .join(' · ')
  const canStart =
    delegated.length === 0 ||
    (backends.includes(worker.backend) &&
      (!reviewsInSubSessions || backends.includes(reviewer.backend)))

  /** `here`: this session does all picked tasks, without sub-agents */
  const send = async (here = false) => {
    const work = {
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
        ? { mode: 'sub_sessions' as const, reviewer: toAgent(reviewer) }
        : {
            mode:
              reviewMode?.value === 'off'
                ? ('off' as const)
                : ('parent' as const),
          },
    }
    const direct = directStart(work)
    if (direct) {
      setStarting(true)
      try {
        if (await startParallelTasks(sessionId, direct)) {
          // Shows the recorded start, which takes this card away
          await queryClient.invalidateQueries({
            queryKey: chatQueryKeys.session(sessionId),
          })
          const ownTasks = ownTasksMessage(work)
          if (ownTasks) onSend(ownTasks)
          return
        }
      } catch (error) {
        toast.error(`Failed to start the sub-sessions: ${error}`)
        return
      } finally {
        setStarting(false)
      }
    }
    onSend(planMessage(work))
  }

  const renderTask = (index: number) => {
    const task = tasks[index]
    if (!task) return null
    const { title, detail } = splitPart(task.text)
    const { ids, name } = splitTaskIds(title)
    const isPicked = !cleared.includes(index)
    const hasPicker = isPicked && !task.own
    const ownModel = hasPicker && !!partAgents[index]
    // "Default" is beside the ids. With a mouse, it replaces them on the row in
    // use only.
    const overlaysIds = hasPicker && !ownModel
    return (
      <li
        key={`${index}-${task.text}`}
        className={cn(
          'group/part flex items-start',
          pickRowClass(isPicked),
          ownModel && 'max-md:flex-col'
        )}
      >
        <button
          type="button"
          disabled={disabled}
          aria-pressed={isPicked}
          onClick={() =>
            setCleared(
              isPicked ? [...cleared, index] : cleared.filter(i => i !== index)
            )
          }
          className={cn(PICK_BUTTON_CLASS, 'md:flex-1')}
        >
          <span className="min-w-0 flex-1 break-words">
            <span className="flex items-baseline gap-3">
              <span
                className={cn(
                  'min-w-0 flex-1',
                  isPicked ? 'text-foreground' : 'text-foreground/80'
                )}
              >
                <InlineCode text={name} />
              </span>
              <span
                className={cn(
                  'shrink-0 text-right text-xs tabular-nums text-muted-foreground',
                  overlaysIds &&
                    'max-md:mr-6 md:pointer-coarse:mr-18 md:pointer-fine:min-w-16 md:pointer-fine:group-focus-within/part:invisible md:pointer-fine:group-hover/part:invisible md:pointer-fine:group-has-data-[state=open]/part:invisible'
                )}
              >
                {[
                  ids,
                  !task.own &&
                    partFiles(task.text)?.length === 0 &&
                    'read only',
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </span>
            </span>
            {detail && (
              <span className="block text-muted-foreground">
                <InlineCode text={detail} />
              </span>
            )}
          </span>
        </button>
        {hasPicker && (
          <div
            className={cn(
              'max-w-full md:shrink-0 md:py-2 md:pr-4',
              ownModel && 'max-md:px-4 max-md:pb-2',
              overlaysIds &&
                'absolute top-0 right-0 md:pointer-fine:opacity-0 md:pointer-fine:group-focus-within/part:opacity-100 md:pointer-fine:group-hover/part:opacity-100 md:pointer-fine:has-data-[state=open]:opacity-100'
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
                    'max-md:h-9 max-md:w-10 max-md:justify-center max-md:[&>span]:hidden'
                ),
              }
            )}
          </div>
        )}
      </li>
    )
  }

  return (
    <PickPanel
      title="Next steps"
      hint={[
        questions.length > 0 && plural(questions.length, 'question'),
        plural(tasks.length, 'task'),
      ]
        .filter(Boolean)
        .join(' · ')}
    >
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
      {TASK_GROUPS.map(({ own, label, hint, Icon }) => {
        const indexes = tasks.flatMap((task, i) =>
          task.own === own ? [i] : []
        )
        if (indexes.length === 0) return null
        const pickedCount = indexes.filter(i => !cleared.includes(i)).length
        const isFolded = folded.includes(label)
        const toggleAll = pickedCount > 0 ? 'Clear all' : 'Select all'
        return (
          <div key={label} className={PICK_GROUP_CLASS}>
            <div
              className={cn(
                'flex items-center gap-3 px-4 pt-3',
                isFolded ? 'pb-3' : 'pb-2'
              )}
            >
              <button
                type="button"
                aria-expanded={!isFolded}
                aria-controls={`${listId}-${own}`}
                onClick={() =>
                  setFolded(
                    isFolded
                      ? folded.filter(other => other !== label)
                      : [...folded, label]
                  )
                }
                className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-sm text-left focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              >
                <Icon className="size-4 shrink-0 text-muted-foreground" />
                <span className="shrink-0 text-foreground">{label}</span>
                <span className="truncate text-xs text-muted-foreground">
                  {isFolded ? `${pickedCount} of ${indexes.length}` : hint}
                </span>
                <ChevronDown
                  className={cn(
                    'size-3.5 shrink-0 text-muted-foreground transition-transform',
                    isFolded && '-rotate-90'
                  )}
                />
              </button>
              {indexes.length > 1 && (
                <button
                  type="button"
                  disabled={disabled}
                  aria-label={`${toggleAll}: ${label}`}
                  onClick={() =>
                    setCleared([
                      ...cleared.filter(i => !indexes.includes(i)),
                      ...(pickedCount > 0 ? indexes : []),
                    ])
                  }
                  className="shrink-0 rounded-sm text-xs text-muted-foreground transition-colors enabled:cursor-pointer enabled:hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:opacity-60"
                >
                  {toggleAll}
                </button>
              )}
            </div>
            <ol
              id={`${listId}-${own}`}
              hidden={isFolded}
              className={PICK_LIST_CLASS}
            >
              {indexes.map(renderTask)}
            </ol>
          </div>
        )
      })}
      <div className="flex items-center gap-1 px-4 py-2.5">
        <span className="mr-auto min-w-0 truncate text-xs text-muted-foreground">
          {summary}
        </span>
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
        <ButtonGroup>
          <Button
            size="sm"
            disabled={
              disabled || !canStart || (chosen.length === 0 && !answered)
            }
            onClick={() => send()}
          >
            {chosen.length === 0
              ? 'Send answer'
              : `Start ${plural(chosen.length, 'task')}`}
          </Button>
          {delegated.length > 0 && (
            <>
              <ButtonGroupSeparator className="bg-background" />
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    size="sm"
                    aria-label="More ways to start"
                    className="px-1.5"
                    disabled={disabled}
                  >
                    <ChevronDown className="size-4" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onSelect={() => send(true)}>
                    Run in this session
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </>
          )}
        </ButtonGroup>
      </div>
    </PickPanel>
  )
}
