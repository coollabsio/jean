import {
  ChevronsUpDown,
  CircleDot,
  ClipboardList,
  ExternalLink,
  FolderOpen,
  GitMerge,
  GitPullRequest,
  MessagesSquare,
  Paperclip,
  Shield,
  ShieldAlert,
  Wand2,
  Sentry,
} from '@/components/icons/reicon'
import { useCallback } from 'react'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import type {
  CliBackend,
  CodexProviderProfile,
  CustomCliProfile,
} from '@/types/preferences'
import type {
  EffortLevel,
  ExecutionMode,
  McpHealthStatus,
  McpServerInfo,
  ThinkingLevel,
} from '@/types/chat'
import type {
  AttachedSavedContext,
  LoadedIssueContext,
  LoadedPullRequestContext,
  LoadedSecurityAlertContext,
  LoadedAdvisoryContext,
  LoadedDiscussionContext,
} from '@/types/github'
import type { LoadedLinearIssueContext } from '@/types/linear'
import type { LoadedPlaneWorkItemContext } from '@/types/plane'
import { PlaneIcon } from '@/components/icons/PlaneIcon'
import type { LoadedOrbitTaskContext } from '@/types/orbit'
import { OrbitIcon } from '@/components/icons/OrbitIcon'
import type { SentryIssueContext } from '@/types/sentry'
import { LinearIcon } from '@/components/icons/LinearIcon'
import type { PrDisplayStatus } from '@/types/pr-status'
import { openExternal } from '@/lib/platform'
import { useWorktree } from '@/services/projects'
import { openWorktreePr } from '@/store/github-item-panel-store'
import {
  hostedRepoWebUrl,
  issueWebUrl,
  pullRequestWebUrl,
} from '@/lib/git-provider'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import {
  ReasoningPanel,
  resolveReasoningControl,
} from '@/components/chat/toolbar/reasoning-control'
import {
  getPrStatusDisplay,
  getProviderDisplayName,
} from '@/components/chat/toolbar/toolbar-utils'
import { cn } from '@/lib/utils'
import { DesktopBackendModelPicker } from '@/components/chat/toolbar/DesktopBackendModelPicker'
import { ExecutionModeDropdown } from '@/components/chat/toolbar/ExecutionModeDropdown'
import type { ModelReasoningCapability } from '@/services/model-catalog'

const FOOTER_BUTTON_CLASS =
  'flex h-8 items-center gap-1.5 rounded-md px-2 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground'

/** Stable default so omit/undefined doesn't allocate a new [] each render. */
const EMPTY_CODEX_PROVIDERS: CodexProviderProfile[] = []

interface DesktopToolbarControlsProps {
  activeSessionId?: string | null
  hasPendingQuestions: boolean
  selectedBackend: CliBackend
  selectedModel: string
  selectedProvider: string | null
  selectedThinkingLevel: ThinkingLevel
  selectedEffortLevel: EffortLevel
  executionMode: ExecutionMode
  useAdaptiveThinking: boolean
  hideThinkingLevel?: boolean
  hideModelPicker?: boolean
  sessionHasMessages?: boolean
  providerLocked?: boolean
  customCliProfiles: CustomCliProfile[]
  customCodexProviders?: CodexProviderProfile[]
  modelReasoning?: ModelReasoningCapability | null

  prUrl: string | undefined
  prNumber: number | undefined
  displayStatus: PrDisplayStatus | undefined
  activeWorktreePath: string | undefined
  /** Id of the worktree that owns `activeWorktreePath` */
  worktreeId: string | null

  availableMcpServers: McpServerInfo[]
  enabledMcpServers: string[]
  isHealthChecking: boolean
  mcpStatuses: Record<string, McpHealthStatus> | undefined

  loadedIssueContexts: LoadedIssueContext[]
  loadedPRContexts: LoadedPullRequestContext[]
  loadedDiscussionContexts: LoadedDiscussionContext[]
  loadedSecurityContexts: LoadedSecurityAlertContext[]
  loadedAdvisoryContexts: LoadedAdvisoryContext[]
  loadedLinearContexts: LoadedLinearIssueContext[]
  loadedPlaneContexts?: LoadedPlaneWorkItemContext[]
  loadedOrbitContexts?: LoadedOrbitTaskContext[]
  loadedSentryContexts: SentryIssueContext[]
  attachedSavedContexts: AttachedSavedContext[]

  mcpDropdownOpen: boolean
  onMcpDropdownOpenChange: (open: boolean) => void

  onOpenMagicModal?: () => void
  onOpenProjectSettings?: () => void
  onLoadContext: () => void
  onAttach: () => void
  installedBackends: CliBackend[]
  onSetExecutionMode: (mode: ExecutionMode) => void
  availableExecutionModes: ExecutionMode[]
  onToggleMcpServer: (name: string) => void

  handleModelChange: (value: string) => void
  handleBackendModelChange: (backend: CliBackend, model: string) => void
  handleProviderChange: (value: string) => void
  handleThinkingLevelChange: (value: string) => void
  handleEffortLevelChange: (value: string) => void
  handleViewIssue: (ctx: LoadedIssueContext) => void
  handleViewPR: (ctx: LoadedPullRequestContext) => void
  handleViewDiscussion: (ctx: LoadedDiscussionContext) => void
  handleViewSecurityAlert: (ctx: LoadedSecurityAlertContext) => void
  handleViewAdvisory: (ctx: LoadedAdvisoryContext) => void
  handleViewLinear: (ctx: LoadedLinearIssueContext) => void
  handleViewPlane?: (ctx: LoadedPlaneWorkItemContext) => void
  handleViewOrbit?: (ctx: LoadedOrbitTaskContext) => void
  handleViewSentry: (ctx: SentryIssueContext) => void
  handleViewSavedContext: (ctx: AttachedSavedContext) => void
}

export function DesktopToolbarControls({
  activeSessionId,
  hasPendingQuestions,
  selectedBackend,
  selectedModel,
  selectedProvider,
  selectedThinkingLevel,
  selectedEffortLevel,
  executionMode,
  useAdaptiveThinking,
  hideThinkingLevel,
  hideModelPicker = false,
  sessionHasMessages,
  providerLocked,
  customCliProfiles,
  customCodexProviders = EMPTY_CODEX_PROVIDERS,
  modelReasoning,
  prUrl,
  prNumber,
  displayStatus,
  activeWorktreePath,
  worktreeId,
  availableMcpServers: _availableMcpServers,
  enabledMcpServers: _enabledMcpServers,
  isHealthChecking: _isHealthChecking,
  mcpStatuses: _mcpStatuses,
  loadedIssueContexts,
  loadedPRContexts,
  loadedDiscussionContexts,
  loadedSecurityContexts,
  loadedAdvisoryContexts,
  loadedLinearContexts,
  loadedPlaneContexts = [],
  loadedOrbitContexts = [],
  loadedSentryContexts,
  attachedSavedContexts,
  mcpDropdownOpen: _mcpDropdownOpen,
  onMcpDropdownOpenChange: _onMcpDropdownOpenChange,
  onOpenMagicModal,
  onOpenProjectSettings: _onOpenProjectSettings,
  onLoadContext,
  onAttach,
  installedBackends,
  onSetExecutionMode,
  availableExecutionModes,
  onToggleMcpServer: _onToggleMcpServer,
  handleModelChange,
  handleBackendModelChange,
  handleProviderChange,
  handleThinkingLevelChange,
  handleEffortLevelChange,
  handleViewIssue,
  handleViewPR,
  handleViewDiscussion,
  handleViewSecurityAlert,
  handleViewAdvisory,
  handleViewLinear,
  handleViewPlane,
  handleViewOrbit,
  handleViewSentry,
  handleViewSavedContext,
}: DesktopToolbarControlsProps) {
  const { data: worktree } = useWorktree(worktreeId)
  const { data: gitProviderInfo } = useProjectGitProvider(activeWorktreePath, {
    worktreeId,
  })
  const gitProvider = gitProviderInfo?.provider ?? 'github'
  const forgeLabels = providerLabels(gitProvider)
  const forgeHost = gitProviderInfo?.host ?? forgeLabels.defaultHost
  const forgeRepoUrl = (owner: string, repo: string) =>
    hostedRepoWebUrl(forgeHost, owner, repo)

  // Prevent Radix from restoring focus to the trigger button;
  // redirect focus to the chat input instead.
  const focusChatInput = useCallback((e: Event) => {
    e.preventDefault()
    window.dispatchEvent(new CustomEvent('focus-chat-input'))
  }, [])

  const loadedIssueCount = loadedIssueContexts.length
  const loadedPRCount = loadedPRContexts.length
  const loadedDiscussionCount = loadedDiscussionContexts.length
  const loadedSecurityCount =
    loadedSecurityContexts.length + loadedAdvisoryContexts.length
  const loadedLinearCount = loadedLinearContexts.length
  const loadedPlaneCount = loadedPlaneContexts.length
  const loadedOrbitCount = loadedOrbitContexts.length
  const loadedSentryCount = loadedSentryContexts.length
  const loadedContextCount = attachedSavedContexts.length
  const providerDisplayName = getProviderDisplayName(
    selectedProvider,
    selectedBackend
  )
  const showClaudeProviders =
    customCliProfiles.length > 0 && selectedBackend === 'claude'
  const showCodexProviders =
    customCodexProviders.length > 0 && selectedBackend === 'codex'
  const showProviderDropdown = showClaudeProviders || showCodexProviders
  // Non-modal: a modal menu turns off pointer events on the picker popover,
  // so clicks fall through to the chat input and close the whole picker.
  const providerMenu = showProviderDropdown ? (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`Provider: ${providerDisplayName}`}
          className={FOOTER_BUTTON_CLASS}
        >
          <span>{providerDisplayName}</span>
          <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 opacity-50" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="min-w-40">
        <DropdownMenuRadioGroup
          value={
            selectedProvider ??
            (showClaudeProviders ? '__anthropic__' : '__default__')
          }
          onValueChange={handleProviderChange}
        >
          <DropdownMenuRadioItem
            value={showClaudeProviders ? '__anthropic__' : '__default__'}
          >
            {showClaudeProviders ? 'Anthropic' : 'OpenAI'}
          </DropdownMenuRadioItem>
          <DropdownMenuSeparator />
          <DropdownMenuLabel className="text-xs text-muted-foreground flex items-center gap-1.5">
            Custom Providers
            <span className="rounded bg-muted px-1 py-0.5 text-2xs font-medium leading-none">
              {showClaudeProviders ? 'cc' : 'cx'}
            </span>
          </DropdownMenuLabel>
          {(showClaudeProviders ? customCliProfiles : customCodexProviders).map(
            profile => (
              <DropdownMenuRadioItem key={profile.name} value={profile.name}>
                {profile.name}
              </DropdownMenuRadioItem>
            )
          )}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  ) : null

  const reasoning = resolveReasoningControl({
    backend: selectedBackend,
    model: selectedModel,
    modelReasoning,
    effortLevel: selectedEffortLevel,
    thinkingLevel: selectedThinkingLevel,
    useAdaptiveThinking,
    hideThinkingLevel,
  })
  const reasoningPanel = (
    <ReasoningPanel
      reasoning={reasoning}
      onEffortLevelChange={handleEffortLevelChange}
      onThinkingLevelChange={handleThinkingLevelChange}
    />
  )
  const reasoningLabel = reasoning.label

  const executionModeControl = (
    <ExecutionModeDropdown
      backend={selectedBackend}
      sessionId={activeSessionId}
      executionMode={executionMode}
      availableModes={availableExecutionModes}
      disabled={false}
      onSetExecutionMode={onSetExecutionMode}
      className={hideModelPicker ? 'hidden @xl:flex' : 'ml-auto'}
      align="end"
      onCloseAutoFocus={hideModelPicker ? focusChatInput : undefined}
      modal={hideModelPicker}
    />
  )

  return (
    <>
      {onOpenMagicModal && (
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              aria-label="Magic"
              className="hidden @xl:flex h-8 items-center gap-1 px-2 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
              onClick={onOpenMagicModal}
            >
              <Wand2 className="h-3.5 w-3.5" />
            </button>
          </TooltipTrigger>
          <TooltipContent>Magic (⌘M)</TooltipContent>
        </Tooltip>
      )}

      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            aria-label="Attachments"
            disabled={hasPendingQuestions}
            className="hidden @xl:flex h-8 items-center gap-1 px-2 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
            onClick={onAttach}
          >
            <Paperclip className="h-3.5 w-3.5" />
          </button>
        </TooltipTrigger>
        <TooltipContent>Attachments</TooltipContent>
      </Tooltip>

      {(loadedIssueCount > 0 ||
        loadedPRCount > 0 ||
        loadedDiscussionCount > 0 ||
        loadedSecurityCount > 0 ||
        loadedLinearCount > 0 ||
        loadedPlaneCount > 0 ||
        loadedOrbitCount > 0 ||
        loadedSentryCount > 0 ||
        loadedContextCount > 0) && (
        <>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button
                type="button"
                aria-label="Loaded contexts"
                className="hidden @xl:flex h-8 items-center gap-1.5 px-3 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground"
              >
                <CircleDot className="h-3.5 w-3.5" />
                <span>
                  {[
                    loadedIssueCount > 0 && `${loadedIssueCount}`,
                    loadedPRCount > 0 && `${loadedPRCount}`,
                    loadedDiscussionCount > 0 && `${loadedDiscussionCount}`,
                    loadedSecurityCount > 0 && `${loadedSecurityCount}`,
                    loadedLinearCount > 0 && `${loadedLinearCount}`,
                    loadedPlaneCount > 0 && `${loadedPlaneCount}`,
                    loadedOrbitCount > 0 && `${loadedOrbitCount}`,
                    loadedSentryCount > 0 && `${loadedSentryCount}`,
                    loadedContextCount > 0 && `${loadedContextCount}`,
                  ]
                    .filter(Boolean)
                    .join(', ')}
                </span>
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="w-64">
              {loadedIssueContexts.length > 0 && (
                <>
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Issues
                  </DropdownMenuLabel>
                  {loadedIssueContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.number}
                      onClick={() => handleViewIssue(ctx)}
                    >
                      <CircleDot className="h-4 w-4 text-success" />
                      <span className="truncate">
                        #{ctx.number} {ctx.title}
                      </span>
                      <button
                        type="button"
                        aria-label="Open external link"
                        className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                        onClick={e => {
                          e.stopPropagation()
                          openExternal(
                            issueWebUrl(
                              forgeRepoUrl(ctx.repoOwner, ctx.repoName),
                              ctx.number,
                              gitProvider
                            )
                          )
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                      </button>
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedPRContexts.length > 0 && (
                <>
                  {loadedIssueContexts.length > 0 && <DropdownMenuSeparator />}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    {forgeLabels.pullRequest}s
                  </DropdownMenuLabel>
                  {loadedPRContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.number}
                      onClick={() => handleViewPR(ctx)}
                    >
                      <GitPullRequest className="h-4 w-4 text-success" />
                      <span className="truncate">
                        #{ctx.number} {ctx.title}
                      </span>
                      <button
                        type="button"
                        aria-label="Open external link"
                        className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                        onClick={e => {
                          e.stopPropagation()
                          openExternal(
                            pullRequestWebUrl(
                              forgeRepoUrl(ctx.repoOwner, ctx.repoName),
                              ctx.number,
                              gitProvider
                            )
                          )
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                      </button>
                    </DropdownMenuItem>
                  ))}
                </>
              )}
              {loadedDiscussionContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0) && <DropdownMenuSeparator />}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Discussions
                  </DropdownMenuLabel>
                  {loadedDiscussionContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.number}
                      onClick={() => handleViewDiscussion(ctx)}
                    >
                      <MessagesSquare className="h-4 w-4 text-success" />
                      <span className="truncate">
                        #{ctx.number} {ctx.title}
                      </span>
                      <button
                        type="button"
                        aria-label="Open external link"
                        className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                        onClick={e => {
                          e.stopPropagation()
                          openExternal(
                            `https://github.com/${ctx.repoOwner}/${ctx.repoName}/discussions/${ctx.number}`
                          )
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                      </button>
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedSecurityContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Security Alerts
                  </DropdownMenuLabel>
                  {loadedSecurityContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.number}
                      onClick={() => handleViewSecurityAlert(ctx)}
                    >
                      <Shield className="h-4 w-4 text-warning" />
                      <span className="truncate">
                        #{ctx.number} {ctx.packageName} ({ctx.severity})
                      </span>
                      <button
                        type="button"
                        aria-label="Open external link"
                        className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                        onClick={e => {
                          e.stopPropagation()
                          openExternal(
                            `https://github.com/${ctx.repoOwner}/${ctx.repoName}/security/dependabot/${ctx.number}`
                          )
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                      </button>
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedAdvisoryContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0 ||
                    loadedSecurityContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Advisories
                  </DropdownMenuLabel>
                  {loadedAdvisoryContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.ghsaId}
                      onClick={() => handleViewAdvisory(ctx)}
                    >
                      <ShieldAlert className="h-4 w-4 text-warning" />
                      <span className="truncate">
                        {ctx.ghsaId} — {ctx.summary}
                      </span>
                      <button
                        type="button"
                        aria-label="Open external link"
                        className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                        onClick={e => {
                          e.stopPropagation()
                          openExternal(
                            `https://github.com/${ctx.repoOwner}/${ctx.repoName}/security/advisories/${ctx.ghsaId}`
                          )
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                      </button>
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedLinearContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0 ||
                    loadedSecurityContexts.length > 0 ||
                    loadedAdvisoryContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Linear Issues
                  </DropdownMenuLabel>
                  {loadedLinearContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.identifier}
                      onClick={() => handleViewLinear(ctx)}
                    >
                      <LinearIcon className="h-4 w-4 text-merged" />
                      <span className="truncate">
                        {ctx.identifier} {ctx.title}
                      </span>
                      {ctx.url && (
                        <button
                          type="button"
                          aria-label="Open external link"
                          className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                          onClick={e => {
                            e.stopPropagation()
                            if (ctx.url) openExternal(ctx.url)
                          }}
                        >
                          <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                        </button>
                      )}
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedPlaneContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0 ||
                    loadedSecurityContexts.length > 0 ||
                    loadedAdvisoryContexts.length > 0 ||
                    loadedLinearContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Plane Work Items
                  </DropdownMenuLabel>
                  {loadedPlaneContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.identifier}
                      onClick={() => handleViewPlane?.(ctx)}
                    >
                      <PlaneIcon className="h-4 w-4 text-info" />
                      <span className="truncate">
                        {ctx.identifier} {ctx.title}
                      </span>
                      {ctx.url && (
                        <button
                          type="button"
                          aria-label="Open external link"
                          className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                          onClick={e => {
                            e.stopPropagation()
                            if (ctx.url) openExternal(ctx.url)
                          }}
                        >
                          <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                        </button>
                      )}
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedOrbitContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0 ||
                    loadedSecurityContexts.length > 0 ||
                    loadedAdvisoryContexts.length > 0 ||
                    loadedLinearContexts.length > 0 ||
                    loadedPlaneContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Orbit Tasks
                  </DropdownMenuLabel>
                  {loadedOrbitContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.taskId}
                      onClick={() => handleViewOrbit?.(ctx)}
                    >
                      <OrbitIcon className="h-4 w-4 text-info" />
                      <span className="truncate">
                        {ctx.identifier} {ctx.title}
                      </span>
                      {ctx.url && (
                        <button
                          type="button"
                          aria-label="Open external link"
                          className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                          onClick={e => {
                            e.stopPropagation()
                            if (ctx.url) openExternal(ctx.url)
                          }}
                        >
                          <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                        </button>
                      )}
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {loadedSentryContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0 ||
                    loadedSecurityContexts.length > 0 ||
                    loadedAdvisoryContexts.length > 0 ||
                    loadedLinearContexts.length > 0 ||
                    loadedPlaneContexts.length > 0 ||
                    loadedOrbitContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Sentry Issues
                  </DropdownMenuLabel>
                  {loadedSentryContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.id}
                      onClick={() => handleViewSentry(ctx)}
                    >
                      <Sentry className="h-4 w-4 text-warning" />
                      <span className="truncate">
                        {ctx.shortId} {ctx.title}
                      </span>
                      {ctx.permalink && (
                        <button
                          type="button"
                          aria-label="Open external link"
                          className="ml-auto shrink-0 rounded p-0.5 hover:bg-accent"
                          onClick={event => {
                            event.stopPropagation()
                            openExternal(ctx.permalink)
                          }}
                        >
                          <ExternalLink className="h-3.5 w-3.5 opacity-60" />
                        </button>
                      )}
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              {attachedSavedContexts.length > 0 && (
                <>
                  {(loadedIssueContexts.length > 0 ||
                    loadedPRContexts.length > 0 ||
                    loadedDiscussionContexts.length > 0 ||
                    loadedSecurityContexts.length > 0 ||
                    loadedAdvisoryContexts.length > 0 ||
                    loadedLinearContexts.length > 0 ||
                    loadedPlaneContexts.length > 0 ||
                    loadedOrbitContexts.length > 0 ||
                    loadedSentryContexts.length > 0) && (
                    <DropdownMenuSeparator />
                  )}
                  <DropdownMenuLabel className="text-xs text-muted-foreground">
                    Contexts
                  </DropdownMenuLabel>
                  {attachedSavedContexts.map(ctx => (
                    <DropdownMenuItem
                      key={ctx.slug}
                      onClick={() => handleViewSavedContext(ctx)}
                    >
                      <FolderOpen className="h-4 w-4 text-info" />
                      <span className="truncate">{ctx.name || ctx.slug}</span>
                    </DropdownMenuItem>
                  ))}
                </>
              )}

              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={onLoadContext}>
                <FolderOpen className="h-4 w-4" />
                Manage Contexts...
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </>
      )}

      {prUrl && prNumber && (
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={() =>
                worktree ? openWorktreePr(worktree) : void openExternal(prUrl)
              }
              className={cn(
                'hidden @xl:flex h-8 items-center gap-1.5 px-3 text-xs font-medium transition-colors select-none hover:bg-muted/80 hover:text-foreground',
                displayStatus
                  ? getPrStatusDisplay(displayStatus).className
                  : 'text-muted-foreground'
              )}
            >
              {displayStatus === 'merged' ? (
                <GitMerge className="h-3.5 w-3.5" />
              ) : (
                <GitPullRequest className="h-3.5 w-3.5" />
              )}
              <span>#{prNumber}</span>
            </button>
          </TooltipTrigger>
          <TooltipContent>
            {displayStatus
              ? `${getPrStatusDisplay(displayStatus).label} · PR #${prNumber}`
              : `PR #${prNumber}`}
          </TooltipContent>
        </Tooltip>
      )}

      {hideModelPicker ? (
        executionModeControl
      ) : (
        <DesktopBackendModelPicker
          disabled={false}
          sessionHasMessages={sessionHasMessages}
          providerLocked={providerLocked}
          triggerClassName="rounded-none border-0 bg-transparent px-3"
          selectedBackend={selectedBackend}
          selectedModel={selectedModel}
          selectedProvider={selectedProvider}
          installedBackends={installedBackends}
          customCliProfiles={customCliProfiles}
          onModelChange={handleModelChange}
          onBackendModelChange={handleBackendModelChange}
          triggerSuffix={
            <>
              {reasoningLabel && (
                <span className="shrink-0 text-muted-foreground/80">
                  · {reasoningLabel}
                </span>
              )}
              {executionMode === 'plan' && (
                <span className="flex shrink-0 items-center gap-1 text-info">
                  <ClipboardList className="h-3.5 w-3.5" />
                  Plan
                </span>
              )}
            </>
          }
          sidePanel={reasoningPanel}
          closeOnSelect={false}
          footer={
            <>
              {providerMenu}
              {executionModeControl}
            </>
          }
        />
      )}
    </>
  )
}
