import {
  useCallback,
  useEffect,
  useEffectEvent,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { invoke } from '@/lib/transport'
import { toast } from 'sonner'
import { openMagicPromptInTerminal } from '@/lib/magic-prompt-session'
import {
  Loader2,
  MessageSquare,
  RefreshCw,
  ChevronDown,
  ChevronRight,
  Code,
  MessagesSquare,
  CheckCircle2,
  XCircle,
  MessageCircle,
  CalendarClock,
} from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Kbd, KbdGroup } from '@/components/ui/kbd'
import { ScrollArea } from '@/components/ui/scroll-area'
import { useUIStore } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import { useChatStore } from '@/store/chat-store'
import { useProjects, useWorktree } from '@/services/projects'
import { useMagicPreferences } from '@/services/magic'
import { useCreateSession, useSendMessage } from '@/services/chat'
import { resolveMcpConfigForSend } from '@/services/mcp'
import { parseServerResourceKey } from '@/lib/server-resource'
import {
  DEFAULT_MAGIC_PROMPT_MODELS,
  DEFAULT_MAGIC_PROMPT_MODES,
  DEFAULT_PARALLEL_EXECUTION_PROMPT,
  DEFAULT_REVIEW_COMMENTS_PROMPT,
  resolveMagicPromptBackend,
  resolveMagicPromptProvider,
} from '@/types/preferences'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { DesktopBackendModelPicker } from '@/components/chat/toolbar/DesktopBackendModelPicker'
import type { InvestigateOverride } from '@/components/chat/hooks/useMagicCommands'
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from '@/components/chat/message-thread-context-menu'
import { cn } from '@/lib/utils'
import type {
  GitHubReviewComment,
  GitHubComment,
  GitHubReview,
  GitHubPullRequestDetail,
} from '@/types/github'

type Phase = 'loading' | 'select'
type CommentTab = 'inline' | 'conversation'
/** Default shows only open (non-resolved, non-outdated) inline review threads. */
type InlineCommentFilter = 'open' | 'all'

function isOpenReviewComment(comment: GitHubReviewComment): boolean {
  return !comment.isOutdated && !comment.isResolved
}

/** Unified conversation item — either a PR comment or a review with body */
type ConversationItem =
  | { kind: 'comment'; data: GitHubComment }
  | { kind: 'review'; data: GitHubReview }

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  const tagName = target.tagName.toLowerCase()
  return (
    tagName === 'input' ||
    tagName === 'textarea' ||
    tagName === 'select' ||
    target.isContentEditable
  )
}

function getCreatedAt(
  obj: { created_at?: string; createdAt?: string } & Record<string, unknown>
): string {
  return (
    ((obj as Record<string, unknown>).createdAt as string) ||
    ((obj as Record<string, unknown>).created_at as string) ||
    ''
  )
}

function getDateMs(dateStr: string): number {
  const ms = new Date(dateStr).getTime()
  return Number.isFinite(ms) ? ms : 0
}

function formatCommentDate(dateStr: string): string {
  const date = new Date(dateStr)
  if (isNaN(date.getTime())) return dateStr
  return date.toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

function getConversationItemDate(item: ConversationItem): string {
  return item.kind === 'review'
    ? (item.data.submittedAt ?? '')
    : getCreatedAt(item.data as unknown as Record<string, unknown>)
}

function sortByNewestDate<T>(items: T[], getDate: (item: T) => string): T[] {
  return [...items].sort(
    (a, b) => getDateMs(getDate(b)) - getDateMs(getDate(a))
  )
}

export function previewLine(body: string): string {
  // Bots (e.g. CodeRabbit) prefix bodies with HTML comments, badges, and
  // collapsed <details> blocks; skip them so the preview shows readable text.
  let text = body.replace(/<!--[\s\S]*?-->/g, '')
  // Remove innermost <details> blocks first so nested blocks are fully removed.
  const innermostDetails = /<details\b(?:(?!<details\b)[\s\S])*?<\/details>/gi
  while (innermostDetails.test(text)) {
    text = text.replace(innermostDetails, '')
  }
  text = text.replace(/<[^>]+>/g, '')
  const firstLine =
    text
      .split('\n')
      .map(l => l.trim())
      .find(l => l.length > 0) ?? ''
  return firstLine
    .replace(/^#+\s*/, '')
    .replace(/^>+\s*/, '')
    .replace(/^[-*+]\s+/, '')
}

function renderInlineMarkdown(line: string): ReactNode[] {
  // Tokenize for **bold**, *italic* / _italic_, `code`. Emojis/text untouched.
  const pattern = /(\*\*[^*]+\*\*|\*[^*]+\*|_[^_]+_|`[^`]+`)/g
  const parts = line.split(pattern).filter(p => p !== '')
  const seen = new Map<string, number>()
  return parts.map(part => {
    const baseKey = part
    const n = seen.get(baseKey) ?? 0
    seen.set(baseKey, n + 1)
    const key = n === 0 ? baseKey : `${baseKey}#${n}`

    if (part.startsWith('**') && part.endsWith('**')) {
      return (
        <strong key={key} className="font-semibold">
          {part.slice(2, -2)}
        </strong>
      )
    }
    if (part.startsWith('*') && part.endsWith('*') && part.length > 2) {
      return (
        <em key={key} className="italic">
          {part.slice(1, -1)}
        </em>
      )
    }
    if (part.startsWith('_') && part.endsWith('_') && part.length > 2) {
      return (
        <em key={key} className="italic">
          {part.slice(1, -1)}
        </em>
      )
    }
    if (part.startsWith('`') && part.endsWith('`')) {
      return (
        <code
          key={key}
          className="rounded bg-muted px-1 py-0.5 text-[0.875em] font-mono"
        >
          {part.slice(1, -1)}
        </code>
      )
    }
    return <span key={key}>{part}</span>
  })
}

function reviewStateLabel(state: string): string {
  switch (state.toUpperCase()) {
    case 'APPROVED':
      return 'Approved'
    case 'CHANGES_REQUESTED':
      return 'Changes Requested'
    case 'COMMENTED':
      return 'Commented'
    case 'DISMISSED':
      return 'Dismissed'
    case 'PENDING':
      return 'Pending'
    default:
      return state
  }
}

function formatInlineReviewComment(c: GitHubReviewComment): string {
  const lineInfo = c.line ? `:${c.line}` : ''
  return `### File: ${c.path}${lineInfo}
**@${c.author.login}** (${c.createdAt}):
${c.body}

\`\`\`diff
${c.diffHunk}
\`\`\``
}

function formatConversationReviewItem(item: ConversationItem): string {
  if (item.kind === 'review') {
    const r = item.data
    const date = r.submittedAt ?? ''
    return `### Review (${reviewStateLabel(r.state)})
**@${r.author.login}** — ${date}:
${r.body}`
  }

  const c = item.data
  const date = getCreatedAt(c as unknown as Record<string, unknown>)
  return `### PR Comment
**@${c.author.login}** — ${date}:
${c.body}`
}

function ReviewStateBadge({ state }: { state: string }) {
  const upper = state.toUpperCase()
  const isApproved = upper === 'APPROVED'
  const isChangesRequested = upper === 'CHANGES_REQUESTED'

  return (
    <span
      className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-2xs font-medium ${
        isApproved
          ? 'bg-success/15 text-success'
          : isChangesRequested
            ? 'bg-destructive/15 text-destructive'
            : 'bg-muted text-muted-foreground'
      }`}
    >
      {isApproved ? (
        <CheckCircle2 className="size-2.5" />
      ) : isChangesRequested ? (
        <XCircle className="size-2.5" />
      ) : (
        <MessageCircle className="size-2.5" />
      )}
      {reviewStateLabel(state)}
    </span>
  )
}

function TabButton({
  active,
  icon,
  label,
  count,
  onClick,
}: {
  active: boolean
  icon: ReactNode
  label: string
  count: number
  onClick: () => void
}) {
  return (
    <button
      type="button"
      role="tab"
      aria-selected={active}
      onClick={onClick}
      className={cn(
        'flex h-8 min-w-0 items-center justify-center gap-1.5 rounded-md px-3 text-xs font-medium transition-colors cursor-pointer',
        active
          ? 'bg-background text-foreground shadow-sm'
          : 'text-muted-foreground hover:text-foreground'
      )}
    >
      {icon}
      <span className="truncate">{label}</span>
      <span
        className={cn(
          'rounded-full px-1.5 text-2xs tabular-nums',
          active ? 'bg-muted text-foreground' : 'bg-background/60'
        )}
      >
        {count}
      </span>
    </button>
  )
}

function EmptyState({
  icon,
  title,
  description,
  children,
}: {
  icon: ReactNode
  title: string
  description: string
  children?: ReactNode
}) {
  return (
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-1 rounded-md border border-dashed px-6 py-12 text-center">
      <div className="mb-2 flex size-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
        {icon}
      </div>
      <p className="text-sm font-medium text-foreground">{title}</p>
      <p className="max-w-xs text-xs text-muted-foreground">{description}</p>
      {children}
    </div>
  )
}

export function ReviewCommentsDialog() {
  const { reviewCommentsModalOpen, setReviewCommentsModalOpen } = useUIStore()
  const selectedWorktreeId = useProjectsStore(state => state.selectedWorktreeId)
  const serverId = selectedWorktreeId
    ? parseServerResourceKey(selectedWorktreeId)?.serverId
    : undefined
  const preferences = useMagicPreferences(
    { worktreeId: selectedWorktreeId },
    serverId
  )
  const { data: projects } = useProjects()
  const { installedBackends } = useInstalledBackends({ serverId })
  const createSession = useCreateSession()
  const sendMessage = useSendMessage()
  // The worktree's own query: the canvas can list worktrees of other servers.
  const { data: worktree = null } = useWorktree(selectedWorktreeId)
  const project = projects?.find(p => p.id === worktree?.project_id)

  const prNumber = worktree?.pr_number
  const worktreePath = worktree?.path

  // Shared state
  const [phase, setPhase] = useState<Phase>('loading')
  const [error, setError] = useState<string | null>(null)
  const [isSending, setIsSending] = useState(false)
  const [tab, setTab] = useState<CommentTab>('inline')
  const [activeIndex, setActiveIndex] = useState(0)
  const activeRowRefs = useRef<Record<string, HTMLDivElement | null>>({})
  // null = use Magic Prompt settings for review comments
  const [modelOverride, setModelOverride] =
    useState<InvestigateOverride | null>(null)

  // Inline code comments state
  const [comments, setComments] = useState<GitHubReviewComment[]>([])
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [expanded, setExpanded] = useState<Set<number>>(new Set())
  const [diffExpanded, setDiffExpanded] = useState<Set<number>>(new Set())
  const [inlineFilter, setInlineFilter] = useState<InlineCommentFilter>('open')

  // Conversation comments state
  const [conversationItems, setConversationItems] = useState<
    ConversationItem[]
  >([])
  const [conversationSelected, setConversationSelected] = useState<Set<number>>(
    new Set()
  )
  const [conversationExpanded, setConversationExpanded] = useState<Set<number>>(
    new Set()
  )

  const resetTransientState = useCallback(() => {
    setPhase('loading')
    setError(null)
    setIsSending(false)
    setModelOverride(null)
    setComments([])
    setSelected(new Set())
    setExpanded(new Set())
    setDiffExpanded(new Set())
    setInlineFilter('open')
    setActiveIndex(0)
    setConversationItems([])
    setConversationSelected(new Set())
    setConversationExpanded(new Set())
  }, [])

  const fetchComments = useCallback(async () => {
    if (!worktreePath || !prNumber) return

    resetTransientState()

    try {
      const [inlineResult, prDetail] = await Promise.all([
        invoke<GitHubReviewComment[]>('get_pr_review_comments', {
          worktreeId: worktree?.id,
          projectPath: worktreePath,
          prNumber,
        }),
        invoke<GitHubPullRequestDetail>('get_github_pr', {
          worktreeId: worktree?.id,
          projectPath: worktreePath,
          prNumber,
        }),
      ])

      // Inline code comments (open + resolved/outdated; UI filters open by default)
      const sortedInlineComments = sortByNewestDate(
        inlineResult,
        comment => comment.createdAt
      )
      setComments(sortedInlineComments)
      // Pre-select only open threads — resolved/outdated stay unselected
      setSelected(
        new Set(
          sortedInlineComments.flatMap((comment, i) =>
            isOpenReviewComment(comment) ? [i] : []
          )
        )
      )

      // Build conversation items: PR comments + non-empty review bodies
      const items: ConversationItem[] = []
      for (const c of prDetail.comments ?? []) {
        items.push({ kind: 'comment', data: c })
      }
      for (const r of prDetail.reviews ?? []) {
        if (r.body?.trim()) {
          items.push({ kind: 'review', data: r })
        }
      }
      const sortedConversationItems = sortByNewestDate(
        items,
        getConversationItemDate
      )
      setConversationItems(sortedConversationItems)
      setConversationSelected(new Set(sortedConversationItems.map((_, i) => i)))

      // Default to whichever tab has content; prefer inline
      if (sortedInlineComments.length === 0 && items.length > 0) {
        setTab('conversation')
      } else {
        setTab('inline')
      }
      setActiveIndex(0)

      setPhase('select')
    } catch (err) {
      setError(String(err))
      setPhase('select')
    }
  }, [worktree?.id, worktreePath, prNumber, resetTransientState])

  // Fetch when modal opens
  useEffect(() => {
    if (reviewCommentsModalOpen && worktreePath && prNumber) {
      fetchComments()
    }
  }, [reviewCommentsModalOpen]) // eslint-disable-line react-hooks/exhaustive-deps

  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) {
        resetTransientState()
        setTab('inline')
        setActiveIndex(0)
      }
      setReviewCommentsModalOpen(open)
    },
    [resetTransientState, setReviewCommentsModalOpen]
  )

  // Inline selection helpers
  const toggleSelect = useCallback((index: number) => {
    setSelected(prev => {
      const next = new Set(prev)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }, [])

  const toggleExpand = useCallback((index: number) => {
    setExpanded(prev => {
      const next = new Set(prev)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }, [])

  const toggleDiffExpand = useCallback((index: number) => {
    setDiffExpanded(prev => {
      const next = new Set(prev)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }, [])

  // Conversation selection helper
  const toggleConversationSelect = useCallback((index: number) => {
    setConversationSelected(prev => {
      const next = new Set(prev)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }, [])

  const toggleConversationExpand = useCallback((index: number) => {
    setConversationExpanded(prev => {
      const next = new Set(prev)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }, [])

  // Filtered inline list — open by default, with optional All view
  const openInlineCount = useMemo(
    () => comments.filter(isOpenReviewComment).length,
    [comments]
  )
  const filteredInlineEntries = useMemo(() => {
    return comments.flatMap((comment, index) =>
      inlineFilter === 'all' || isOpenReviewComment(comment)
        ? [{ comment, index }]
        : []
    )
  }, [comments, inlineFilter])
  const filteredInlineIndexes = useMemo(
    () => filteredInlineEntries.map(entry => entry.index),
    [filteredInlineEntries]
  )
  const filteredInlineSelectedCount = useMemo(
    () => filteredInlineIndexes.filter(index => selected.has(index)).length,
    [filteredInlineIndexes, selected]
  )

  // Toggle all for active tab (operates on currently visible items)
  const activeItemsLength =
    tab === 'inline' ? filteredInlineEntries.length : conversationItems.length
  const activeSelectedCount =
    tab === 'inline' ? filteredInlineSelectedCount : conversationSelected.size
  const allSelected =
    activeItemsLength > 0 && activeSelectedCount === activeItemsLength

  // Clamp during render so filter/list shrinks never leave an out-of-range index
  const safeActiveIndex =
    activeItemsLength === 0 ? 0 : Math.min(activeIndex, activeItemsLength - 1)

  const focusActiveRow = useCallback(
    (index: number) => {
      const row = activeRowRefs.current[`${tab}-${index}`]
      row?.focus({ preventScroll: true })
      row?.scrollIntoView?.({ block: 'nearest' })
    },
    [tab]
  )

  // Reset selection cursor when the visible list identity changes
  const onFocusFirstRow = useEffectEvent(() => focusActiveRow(0))
  useEffect(() => {
    setActiveIndex(0)
    requestAnimationFrame(() => onFocusFirstRow())
  }, [tab, inlineFilter])

  const toggleAll = useCallback(() => {
    if (tab === 'inline') {
      const visible = filteredInlineIndexes
      const allVisibleSelected =
        visible.length > 0 && visible.every(index => selected.has(index))
      if (allVisibleSelected) {
        setSelected(prev => {
          const next = new Set(prev)
          for (const index of visible) next.delete(index)
          return next
        })
      } else {
        setSelected(prev => {
          const next = new Set(prev)
          for (const index of visible) next.add(index)
          return next
        })
      }
    } else {
      if (conversationSelected.size === conversationItems.length)
        setConversationSelected(new Set())
      else setConversationSelected(new Set(conversationItems.map((_, i) => i)))
    }
  }, [
    tab,
    filteredInlineIndexes,
    selected,
    conversationSelected.size,
    conversationItems,
  ])

  const buildPrompt = useCallback(
    (formattedComments: string) => {
      if (!prNumber) return ''

      const customPrompt = preferences?.magic_prompts?.review_comments
      const template =
        customPrompt && customPrompt.trim()
          ? customPrompt
          : DEFAULT_REVIEW_COMMENTS_PROMPT
      return template
        .replace(/\{prNumber\}/g, String(prNumber))
        .replace(/\{reviewComments\}/g, formattedComments)
    },
    [prNumber, preferences?.magic_prompts?.review_comments]
  )

  const getSelectedFormattedComments = useCallback((): string[] => {
    if (tab === 'inline') {
      // Only send currently visible + selected comments (respects Open/All filter)
      return filteredInlineEntries.flatMap(({ index, comment }) =>
        selected.has(index) ? [formatInlineReviewComment(comment)] : []
      )
    }

    return conversationItems.flatMap((item, i) =>
      conversationSelected.has(i) ? [formatConversationReviewItem(item)] : []
    )
  }, [
    tab,
    filteredInlineEntries,
    selected,
    conversationItems,
    conversationSelected,
  ])

  const reviewCommentsExecutionMode =
    preferences?.magic_prompt_modes?.review_comments_mode ??
    DEFAULT_MAGIC_PROMPT_MODES.review_comments_mode

  // Mirrors handleReviewComments resolution in useInvestigateHandlers
  const settingsModel =
    preferences?.magic_prompt_models?.review_comments_model ??
    DEFAULT_MAGIC_PROMPT_MODELS.review_comments_model
  const settingsBackend =
    resolveMagicPromptBackend(
      preferences?.magic_prompt_backends,
      'review_comments_backend',
      project?.default_backend ?? preferences?.default_backend
    ) ?? 'claude'
  const pickerBackend = modelOverride?.backend ?? settingsBackend
  const pickerModel = modelOverride?.model ?? settingsModel
  const settingsProvider = resolveMagicPromptProvider(
    preferences?.magic_prompt_providers,
    'review_comments_provider',
    preferences?.default_provider
  )
  const pickerProvider =
    pickerBackend === 'claude' &&
    settingsProvider &&
    settingsProvider !== '__anthropic__'
      ? settingsProvider
      : null

  const startSessionsInBackground = useCallback(
    async (
      worktreeId: string,
      worktreePath: string,
      prompts: string[],
      executionMode: 'plan' | 'build' | 'yolo'
    ) => {
      const backend = pickerBackend
      const model = pickerModel
      const provider = pickerProvider
      let started = 0

      // Sequential on purpose: parallel createSession calls race (see
      // sendPromptsInNewSessions in useInvestigateHandlers).
      for (const prompt of prompts.filter(p => p.trim().length > 0)) {
        try {
          // react-doctor-disable-next-line react-doctor/async-await-in-loop -- sessions must be created in order
          const terminalSession = await openMagicPromptInTerminal({
            newSessionKind: preferences?.default_new_session_kind,
            worktreeId,
            worktreePath,
            name: 'Investigate',
            prompt,
            promptBackend: backend,
            executionMode,
          })
          if (terminalSession) {
            started++
            continue
          }

          // react-doctor-disable-next-line react-doctor/async-await-in-loop -- sessions must be created in order
          const session = await createSession.mutateAsync({
            worktreeId,
            worktreePath,
          })
          const store = useChatStore.getState()
          store.registerWorktreePath(worktreeId, worktreePath)
          store.setSelectedBackend(session.id, backend)
          store.setSelectedModel(session.id, model)
          store.setSelectedProvider(session.id, provider)
          store.setExecutionMode(session.id, executionMode)
          store.setExecutingMode(session.id, executionMode)
          store.setLastSentMessage(session.id, prompt)
          store.setError(session.id, null)

          // react-doctor-disable-next-line react-doctor/async-await-in-loop -- sessions must be created in order
          const { mcpConfig, enabledServers } = await resolveMcpConfigForSend({
            worktreeId,
            worktreePath,
            backend,
            projectEnabled: project?.enabled_mcp_servers,
            globalEnabled: preferences?.default_enabled_mcp_servers,
            knownServers:
              project?.known_mcp_servers ?? preferences?.known_mcp_servers,
          })
          store.setEnabledMcpServers(session.id, enabledServers)

          sendMessage.mutate({
            sessionId: session.id,
            worktreeId,
            worktreePath,
            message: prompt,
            executionMode,
            backend,
            model,
            customProfileName: provider ?? undefined,
            effortLevel:
              preferences?.magic_prompt_efforts?.review_comments_effort ??
              undefined,
            mcpConfig,
            parallelExecutionPrompt:
              preferences?.magic_prompts?.parallel_execution ??
              DEFAULT_PARALLEL_EXECUTION_PROMPT,
            chromeEnabled: preferences?.chrome_enabled ?? false,
            aiLanguage: preferences?.ai_language,
          })
          started++
        } catch (cause) {
          console.error('[REVIEW-COMMENTS] Failed to start session:', cause)
          toast.error(`Failed to start review comments session: ${cause}`)
        }
      }

      if (started > 0) {
        toast.success(
          started === 1
            ? 'Started 1 review comments session'
            : `Started ${started} review comments sessions`
        )
      }
    },
    [
      pickerBackend,
      pickerModel,
      pickerProvider,
      preferences,
      project?.enabled_mcp_servers,
      project?.known_mcp_servers,
      createSession,
      sendMessage,
    ]
  )

  const dispatchReviewCommentsPrompts = useCallback(
    (detail: {
      prompt?: string
      prompts?: string[]
      executionMode?: 'plan' | 'build' | 'yolo'
    }) => {
      const fullDetail = { ...detail, override: modelOverride ?? undefined }
      setIsSending(false)
      setReviewCommentsModalOpen(false)

      const chatState = useChatStore.getState()
      if (chatState.activeWorktreePath) {
        window.dispatchEvent(
          new CustomEvent('magic-command', {
            detail: { command: 'review-comments', ...fullDetail },
          })
        )
        return
      }

      // Worktree list (no chat open): start the sessions in the background
      // instead of opening the worktree.
      if (selectedWorktreeId && worktree?.path) {
        void startSessionsInBackground(
          selectedWorktreeId,
          worktree.path,
          detail.prompts ?? (detail.prompt ? [detail.prompt] : []),
          detail.executionMode ?? reviewCommentsExecutionMode
        )
      }
    },
    [
      selectedWorktreeId,
      setReviewCommentsModalOpen,
      worktree?.path,
      modelOverride,
      startSessionsInBackground,
      reviewCommentsExecutionMode,
    ]
  )

  const handleSendToChat = useCallback(() => {
    if (!prNumber) return

    const formatted = getSelectedFormattedComments()
    if (formatted.length === 0) return

    setIsSending(true)
    dispatchReviewCommentsPrompts({
      prompt: buildPrompt(formatted.join('\n\n---\n\n')),
      executionMode: reviewCommentsExecutionMode,
    })
  }, [
    prNumber,
    getSelectedFormattedComments,
    dispatchReviewCommentsPrompts,
    buildPrompt,
    reviewCommentsExecutionMode,
  ])

  const handleSendSeparately = useCallback(() => {
    if (!prNumber) return

    const formatted = getSelectedFormattedComments()
    if (formatted.length === 0) return

    setIsSending(true)
    dispatchReviewCommentsPrompts({
      prompts: formatted.map(buildPrompt),
      executionMode: reviewCommentsExecutionMode,
    })
  }, [
    prNumber,
    getSelectedFormattedComments,
    dispatchReviewCommentsPrompts,
    buildPrompt,
    reviewCommentsExecutionMode,
  ])

  const handleDialogKeyDown = useCallback(
    (event: React.KeyboardEvent) => {
      if (isEditableTarget(event.target) || phase !== 'select' || error) return

      const sendShortcut =
        event.key === 'Enter' && (event.metaKey || event.ctrlKey)
      if (sendShortcut) {
        event.preventDefault()
        if (event.shiftKey) {
          handleSendToChat()
        } else {
          handleSendSeparately()
        }
        return
      }

      if (activeItemsLength === 0) return

      if (event.key === 'ArrowDown') {
        event.preventDefault()
        const next = Math.min(safeActiveIndex + 1, activeItemsLength - 1)
        setActiveIndex(next)
        requestAnimationFrame(() => focusActiveRow(next))
        return
      }

      if (event.key === 'ArrowUp') {
        event.preventDefault()
        const next = Math.max(safeActiveIndex - 1, 0)
        setActiveIndex(next)
        requestAnimationFrame(() => focusActiveRow(next))
        return
      }

      if (event.key === 'Enter') {
        event.preventDefault()
        if (tab === 'inline') {
          const originalIndex = filteredInlineEntries[safeActiveIndex]?.index
          if (originalIndex !== undefined) toggleExpand(originalIndex)
        } else {
          toggleConversationExpand(safeActiveIndex)
        }
        return
      }

      if (event.key === ' ') {
        event.preventDefault()
        if (tab === 'inline') {
          const originalIndex = filteredInlineEntries[safeActiveIndex]?.index
          if (originalIndex !== undefined) toggleSelect(originalIndex)
        } else {
          toggleConversationSelect(safeActiveIndex)
        }
      }
    },
    [
      safeActiveIndex,
      activeItemsLength,
      focusActiveRow,
      error,
      filteredInlineEntries,
      handleSendSeparately,
      handleSendToChat,
      phase,
      tab,
      toggleConversationExpand,
      toggleConversationSelect,
      toggleExpand,
      toggleSelect,
    ]
  )

  const hasAnyComments = comments.length > 0 || conversationItems.length > 0

  return (
    <Dialog open={reviewCommentsModalOpen} onOpenChange={handleOpenChange}>
      <DialogContent
        onKeyDown={handleDialogKeyDown}
        className={`!fixed !inset-0 !w-screen !h-dvh !max-w-screen !max-h-none !rounded-none flex flex-col overflow-hidden sm:!w-[calc(100vw-4rem)] sm:!h-[85vh] sm:!max-w-none sm:!rounded-lg ${MOBILE_FULLSCREEN_SAFE_AREA_CLASS}`}
      >
        <DialogHeader className="pr-10 text-left sm:pr-0">
          <DialogTitle className="flex items-baseline gap-2">
            PR Comments
            {prNumber ? (
              <span className="font-mono text-sm font-normal text-muted-foreground">
                #{prNumber}
              </span>
            ) : null}
          </DialogTitle>
        </DialogHeader>

        {phase === 'loading' && (
          <div className="flex items-center justify-center py-12">
            <Loader2 className="size-5 animate-spin text-muted-foreground" />
            <span className="ml-2 text-sm text-muted-foreground">
              Loading comments...
            </span>
          </div>
        )}

        {phase === 'select' && error && (
          <div className="flex flex-col items-center justify-center gap-3 py-12">
            <p className="text-sm text-destructive">{error}</p>
            <Button variant="outline" size="sm" onClick={fetchComments}>
              <RefreshCw className="size-3.5 mr-1.5" />
              Retry
            </Button>
          </div>
        )}

        {phase === 'select' && !error && !hasAnyComments && (
          <div className="flex flex-col items-center justify-center gap-2 py-12">
            <MessageSquare className="size-8 text-muted-foreground/40" />
            <p className="text-sm text-muted-foreground">
              No comments found on this PR
            </p>
          </div>
        )}

        {phase === 'select' && !error && hasAnyComments && (
          <>
            {/* Tab toggle */}
            <div
              role="tablist"
              className="grid shrink-0 grid-cols-2 gap-1 rounded-lg bg-muted p-1 sm:inline-grid sm:w-fit"
            >
              <TabButton
                active={tab === 'inline'}
                icon={<Code className="size-3.5" />}
                label="Code comments"
                count={
                  inlineFilter === 'open' ? openInlineCount : comments.length
                }
                onClick={() => {
                  setTab('inline')
                  setActiveIndex(0)
                }}
              />
              <TabButton
                active={tab === 'conversation'}
                icon={<MessagesSquare className="size-3.5" />}
                label="Conversation"
                count={conversationItems.length}
                onClick={() => {
                  setTab('conversation')
                  setActiveIndex(0)
                }}
              />
            </div>

            {/* Selection controls */}
            <div className="flex min-h-8 shrink-0 items-center gap-2">
              {tab === 'inline' && comments.length > 0 && (
                <div className="flex items-center gap-0.5 rounded-md border p-0.5">
                  <Button
                    variant={inlineFilter === 'open' ? 'secondary' : 'ghost'}
                    size="sm"
                    className="h-7 px-2.5 text-xs"
                    onClick={() => setInlineFilter('open')}
                    data-testid="review-filter-open"
                  >
                    Open ({openInlineCount})
                  </Button>
                  <Button
                    variant={inlineFilter === 'all' ? 'secondary' : 'ghost'}
                    size="sm"
                    className="h-7 px-2.5 text-xs"
                    onClick={() => setInlineFilter('all')}
                    data-testid="review-filter-all"
                  >
                    All ({comments.length})
                  </Button>
                </div>
              )}
              <span className="ml-auto truncate text-xs text-muted-foreground">
                {activeSelectedCount} of {activeItemsLength} selected
              </span>
              {activeItemsLength > 0 && (
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-7 shrink-0 px-2.5 text-xs"
                  onClick={toggleAll}
                >
                  {allSelected ? 'Deselect All' : 'Select All'}
                </Button>
              )}
            </div>

            {/* Inline code comments tab */}
            {tab === 'inline' && filteredInlineEntries.length > 0 && (
              <ScrollArea className="flex-1 min-h-0 border rounded-md">
                <div className="divide-y">
                  {filteredInlineEntries.map(({ comment, index }, rowIndex) => {
                    const isExpanded = expanded.has(index)
                    const isDiffExpanded = diffExpanded.has(index)
                    const lineInfo = comment.line ? `:${comment.line}` : ''
                    const date = formatCommentDate(comment.createdAt)
                    const preview = previewLine(comment.body)
                    const isActive = safeActiveIndex === rowIndex

                    return (
                      // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- pointer mirror of handleDialogKeyDown roving arrow navigation
                      <div
                        key={index}
                        ref={node => {
                          activeRowRefs.current[`inline-${rowIndex}`] = node
                        }}
                        data-active={isActive}
                        data-testid={`review-comment-row-inline-${rowIndex}`}
                        className={cn(
                          'px-3 py-2.5 outline-none transition-colors',
                          isActive && 'bg-accent/40 ring-1 ring-ring/50'
                        )}
                        onClick={() => {
                          setActiveIndex(rowIndex)
                          requestAnimationFrame(() => focusActiveRow(rowIndex))
                        }}
                      >
                        <div className="flex items-start gap-2">
                          <Checkbox
                            checked={selected.has(index)}
                            onCheckedChange={() => toggleSelect(index)}
                            className="mt-0.5"
                            onClick={e => e.stopPropagation()}
                          />
                          <div className="flex-1 min-w-0">
                            <button
                              type="button"
                              onClick={() => toggleExpand(index)}
                              className="w-full text-left cursor-pointer group"
                            >
                              <div className="flex items-center gap-2 min-w-0">
                                {isExpanded ? (
                                  <ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
                                ) : (
                                  <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
                                )}
                                <p className="text-sm text-foreground truncate min-w-0">
                                  {preview ? (
                                    renderInlineMarkdown(preview)
                                  ) : (
                                    <span className="text-muted-foreground italic">
                                      (no body)
                                    </span>
                                  )}
                                </p>
                                {comment.isResolved && (
                                  <span className="inline-flex items-center gap-1 shrink-0 rounded px-1.5 py-0.5 text-2xs font-medium bg-success/15 text-success">
                                    <CheckCircle2 className="size-2.5" />
                                    Resolved
                                  </span>
                                )}
                                {comment.isOutdated && (
                                  <span className="inline-flex items-center gap-1 shrink-0 rounded px-1.5 py-0.5 text-2xs font-medium bg-muted text-muted-foreground">
                                    Outdated
                                  </span>
                                )}
                              </div>
                              <div className="mt-1 pl-5 flex items-center gap-2 text-xs min-w-0">
                                <code className="font-mono text-muted-foreground truncate">
                                  {comment.path}
                                  {lineInfo}
                                </code>
                                <span className="text-muted-foreground/70 shrink-0">
                                  @{comment.author.login}
                                </span>
                                <span className="inline-flex items-center gap-1 text-muted-foreground shrink-0">
                                  <CalendarClock className="size-3" />
                                  {date}
                                </span>
                              </div>
                            </button>
                            {isExpanded && (
                              <div className="mt-2 pl-5">
                                <MessageThreadContextMenu
                                  messageText={comment.body}
                                  copyMessageLabel="Copy comment"
                                >
                                  <div>
                                    <Markdown compact>{comment.body}</Markdown>
                                  </div>
                                </MessageThreadContextMenu>
                                <button
                                  type="button"
                                  className="mt-2 flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors cursor-pointer"
                                  onClick={() => toggleDiffExpand(index)}
                                >
                                  {isDiffExpanded ? (
                                    <ChevronDown className="size-3" />
                                  ) : (
                                    <ChevronRight className="size-3" />
                                  )}
                                  Diff context
                                </button>
                                {isDiffExpanded && (
                                  <pre className="mt-1.5 p-2 text-xs font-mono bg-muted rounded overflow-x-auto max-h-40">
                                    {comment.diffHunk}
                                  </pre>
                                )}
                              </div>
                            )}
                          </div>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </ScrollArea>
            )}

            {/* Inline tab empty state */}
            {tab === 'inline' && filteredInlineEntries.length === 0 && (
              <EmptyState
                icon={<Code className="size-5" />}
                title={
                  comments.length === 0
                    ? 'No inline code comments'
                    : 'No open review comments'
                }
                description={
                  comments.length === 0
                    ? 'This PR has no comments on code lines.'
                    : 'Resolved and outdated comments are hidden.'
                }
              >
                {comments.length > 0 && inlineFilter === 'open' && (
                  <Button
                    variant="outline"
                    size="sm"
                    className="mt-2"
                    onClick={() => setInlineFilter('all')}
                  >
                    Show all ({comments.length})
                  </Button>
                )}
              </EmptyState>
            )}

            {/* Conversation tab */}
            {tab === 'conversation' && conversationItems.length > 0 && (
              <ScrollArea className="flex-1 min-h-0 border rounded-md">
                <div className="divide-y">
                  {conversationItems.map((item, index) => {
                    const isExpanded = conversationExpanded.has(index)
                    const body = item.data.body ?? ''
                    const preview = previewLine(body)
                    const date = formatCommentDate(
                      getConversationItemDate(item)
                    )

                    const isActive = safeActiveIndex === index
                    const conversationKey =
                      item.kind === 'comment'
                        ? `comment:${item.data.author.login}:${item.data.created_at}:${body.slice(0, 80)}`
                        : `review:${item.data.author.login}:${item.data.submittedAt ?? ''}:${item.data.state}:${body.slice(0, 80)}`

                    return (
                      // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- pointer mirror of handleDialogKeyDown roving arrow navigation
                      <div
                        key={conversationKey}
                        ref={node => {
                          activeRowRefs.current[`conversation-${index}`] = node
                        }}
                        data-active={isActive}
                        data-testid={`review-comment-row-conversation-${index}`}
                        className={cn(
                          'px-3 py-2.5 outline-none transition-colors',
                          isActive && 'bg-accent/40 ring-1 ring-ring/50'
                        )}
                        onClick={() => {
                          setActiveIndex(index)
                          requestAnimationFrame(() => focusActiveRow(index))
                        }}
                      >
                        <div className="flex items-start gap-2">
                          <Checkbox
                            checked={conversationSelected.has(index)}
                            onCheckedChange={() =>
                              toggleConversationSelect(index)
                            }
                            className="mt-0.5"
                            onClick={e => e.stopPropagation()}
                          />
                          <div className="flex-1 min-w-0">
                            <button
                              type="button"
                              onClick={() => toggleConversationExpand(index)}
                              className="w-full text-left cursor-pointer group"
                            >
                              <div className="flex items-center gap-2 min-w-0">
                                {isExpanded ? (
                                  <ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
                                ) : (
                                  <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
                                )}
                                <p className="text-sm text-foreground truncate min-w-0">
                                  {preview ? (
                                    renderInlineMarkdown(preview)
                                  ) : (
                                    <span className="text-muted-foreground italic">
                                      (no body)
                                    </span>
                                  )}
                                </p>
                              </div>
                              <div className="mt-1 pl-5 flex items-center gap-2 text-xs flex-wrap min-w-0">
                                <span className="text-muted-foreground shrink-0">
                                  @{item.data.author.login}
                                </span>
                                {item.kind === 'review' && (
                                  <ReviewStateBadge state={item.data.state} />
                                )}
                                <span className="inline-flex items-center gap-1 text-muted-foreground text-2xs">
                                  <CalendarClock className="size-3" />
                                  {date}
                                </span>
                              </div>
                            </button>
                            {isExpanded && (
                              <div className="mt-2 pl-5">
                                <MessageThreadContextMenu
                                  messageText={body}
                                  copyMessageLabel="Copy comment"
                                >
                                  <div>
                                    <Markdown compact>{body}</Markdown>
                                  </div>
                                </MessageThreadContextMenu>
                              </div>
                            )}
                          </div>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </ScrollArea>
            )}

            {/* Conversation tab empty state */}
            {tab === 'conversation' && conversationItems.length === 0 && (
              <EmptyState
                icon={<MessagesSquare className="size-5" />}
                title="No conversation comments"
                description="This PR has no general comments or reviews."
              />
            )}

            {/* Footer actions */}
            <div className="-mx-6 flex shrink-0 flex-col gap-2 border-t px-6 pt-3 pb-[env(safe-area-inset-bottom)] sm:flex-row sm:items-center">
              <div
                className="min-w-0 sm:mr-auto"
                onKeyDown={event => event.stopPropagation()}
              >
                <DesktopBackendModelPicker
                  triggerClassName="!flex max-w-full"
                  disabled={isSending}
                  selectedBackend={pickerBackend}
                  selectedModel={pickerModel}
                  selectedProvider={pickerProvider}
                  installedBackends={installedBackends}
                  customCliProfiles={preferences?.custom_cli_profiles ?? []}
                  onModelChange={model =>
                    setModelOverride({ backend: pickerBackend, model })
                  }
                  onBackendModelChange={(backend, model) =>
                    setModelOverride({ backend, model })
                  }
                />
              </div>
              <div className="grid grid-cols-2 gap-2 sm:flex">
                <Button
                  variant="outline"
                  size="sm"
                  className="h-9 sm:h-8"
                  disabled={activeSelectedCount === 0 || isSending}
                  onClick={handleSendToChat}
                >
                  {isSending ? (
                    <Loader2 className="size-3.5 mr-1.5 animate-spin" />
                  ) : (
                    <MessageSquare className="size-3.5 mr-1.5" />
                  )}
                  Send to Chat ({activeSelectedCount})
                  <KbdGroup modHint className="ml-1.5">
                    <Kbd>⇧</Kbd>
                    <Kbd>⌘↵</Kbd>
                  </KbdGroup>
                </Button>
                <Button
                  size="sm"
                  className="h-9 sm:h-8"
                  disabled={activeSelectedCount === 0 || isSending}
                  onClick={handleSendSeparately}
                >
                  {isSending ? (
                    <Loader2 className="size-3.5 mr-1.5 animate-spin" />
                  ) : (
                    <MessagesSquare className="size-3.5 mr-1.5" />
                  )}
                  Send Separately ({activeSelectedCount})
                  <KbdGroup modHint className="ml-1.5">
                    <Kbd>⌘</Kbd>
                    <Kbd>↵</Kbd>
                  </KbdGroup>
                </Button>
              </div>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
