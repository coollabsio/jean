import { useEffect, useMemo, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  Check,
  ChevronsUpDown,
  GitBranch,
  Loader2,
  Paperclip,
} from '@/components/icons/reicon'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { Kbd } from '@/components/ui/kbd'
import { Textarea } from '@/components/ui/textarea'
import { DesktopBackendModelPicker } from '@/components/chat/toolbar/DesktopBackendModelPicker'
import { ExecutionModeDropdown } from '@/components/chat/toolbar/ExecutionModeDropdown'
import {
  ReasoningPanel,
  resolveReasoningControl,
} from '@/components/chat/toolbar/reasoning-control'
import { RunOnSelect } from '@/components/projects/RunOnSelect'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { hasBlockingOpenOverlay } from '@/hooks/useMainWindowEventListeners'
import { invoke } from '@/lib/transport'
import { cn } from '@/lib/utils'
import { parseServerResourceKey } from '@/lib/server-resource'
import { useServerConnectionSnapshots } from '@/lib/server-connections'
import { SettingsTargetProvider } from '@/lib/settings-target'
import {
  resolveDefaultEffortLevel,
  resolveDefaultModelForBackend,
} from '@/lib/session-defaults'
import { providerSupportsAdaptiveThinking } from '@/lib/model-utils'
import { useClaudeCliStatus } from '@/services/claude-cli'
import {
  getCatalogModelReasoning,
  supportedReasoningLevel,
} from '@/services/model-catalog'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { DEFAULT_THINKING_LEVEL, useChatStore } from '@/store/chat-store'
import { worktreeBaseBranchOption } from '@/lib/remote-worktree-sources'
import { usePreferences } from '@/services/preferences'
import {
  projectsQueryKeys,
  useProjects,
  useWorktreeBranches,
} from '@/services/projects'
import {
  CROSS_SERVER_CAPABILITY,
  resolveDefaultTargetProjectId,
  useProjectServerTargets,
} from '@/services/project-server-targets'
import { useUIStore } from '@/store/ui-store'
import { formatShortcutDisplay, isModKeyEvent } from '@/types/keybindings'
import type { CliBackend } from '@/types/preferences'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { openStartedWorktree } from './open-worktree-draft'
import { FilePreview } from './FilePreview'
import { ImagePreview } from './ImagePreview'
import { TextFilePreview } from './TextFilePreview'
import { useDraftAttachments } from './useDraftAttachments'
import {
  DRAFT_EXECUTION_MODES,
  canServerStartDraftPrompt,
  draftBaseBranchOptions,
  resolveDraftBackend,
  resolveDraftExecutionMode,
  type DraftExecutionMode,
} from './worktree-draft'

const EMPTY_PROFILES: never[] = []
const DRAFT_MODE_VALUES = DRAFT_EXECUTION_MODES.map(option => option.value)

/**
 * Embedded in the new-session modal: the modal owns the "Run on" choice
 * (shown here, in the strip under the composer), Esc, and closing.
 */
export interface EmbeddedDraftOptions {
  targetProjectId: string
  onTargetChange: (projectId: string) => void
  onDone: () => void
}

/** Draft screen that starts a new worktree from its first prompt (native only). */
export function NewWorktreeDraftView({
  sourceProjectId,
  embedded,
}: {
  sourceProjectId: string
  embedded?: EmbeddedDraftOptions
}) {
  const queryClient = useQueryClient()
  const { data: projects, isSuccess: projectsLoaded } = useProjects()
  const sourceProject = projects?.find(p => p.id === sourceProjectId)

  // Servers (Servers tab) and folders have no worktrees.
  const unsupported =
    projectsLoaded && (!sourceProject || !!sourceProject.server)
  useEffect(() => {
    if (unsupported && !embedded) useUIStore.getState().closeWorktreeDraft()
  }, [unsupported, embedded])

  const { targets, repoKey } = useProjectServerTargets(sourceProjectId)
  const [chosenTargetId, setChosenTargetId] = useState<string | null>(null)
  const targetProjectId =
    embedded?.targetProjectId ??
    chosenTargetId ??
    resolveDefaultTargetProjectId(targets, sourceProjectId, repoKey)
  const targetProject = projects?.find(p => p.id === targetProjectId)
  const selectedTarget = targets.find(
    t => t.kind === 'existing' && t.projectId === targetProjectId
  )
  const serverId =
    parseServerResourceKey(targetProjectId)?.serverId ?? LOCAL_SERVER_ID
  const snapshots = useServerConnectionSnapshots()
  const snapshot = snapshots.get(serverId)
  const serverName =
    selectedTarget?.serverName ??
    targetProject?.serverName ??
    snapshot?.name ??
    'this computer'
  const serverCanStart = canServerStartDraftPrompt(
    serverId,
    selectedTarget?.kind === 'existing'
      ? selectedTarget.canStartPrompt
      : undefined,
    snapshot?.capabilities[CROSS_SERVER_CAPABILITY]
  )

  // Preferences and backends of the server that creates the worktree.
  const { data: preferences } = usePreferences(serverId)
  const { installedBackends } = useInstalledBackends({ serverId })

  const [prompt, setPrompt] = useState('')
  const [choice, setChoice] = useState<{
    backend: CliBackend
    model: string
  } | null>(null)
  const [mode, setMode] = useState<DraftExecutionMode | null>(null)
  const [effortChoice, setEffortChoice] = useState<string | null>(null)
  const [thinkingChoice, setThinkingChoice] = useState<string | null>(null)
  const [chosenBranch, setChosenBranch] = useState<string | null>(null)
  const [branchOpen, setBranchOpen] = useState(false)
  const [starting, setStarting] = useState(false)

  const defaultBackend = resolveDraftBackend(
    targetProject?.default_backend,
    preferences?.default_backend,
    installedBackends
  )
  // A pick from another server stays only while that server has the backend.
  const backend =
    choice &&
    (installedBackends.length === 0 ||
      installedBackends.includes(choice.backend))
      ? choice.backend
      : defaultBackend
  const model =
    choice && choice.backend === backend
      ? choice.model
      : resolveDefaultModelForBackend(backend, preferences)
  const executionMode =
    mode ?? resolveDraftExecutionMode(preferences?.default_execution_mode)

  // Effort or thinking, as in the chat toolbar's model picker.
  const modelCatalog = useReasoningCatalog({
    enabled: backend === 'opencode',
    serverId,
  })
  const { data: cliStatus } = useClaudeCliStatus({ serverId })
  const modelReasoning = getCatalogModelReasoning(modelCatalog, backend, model)
  const reasoning = resolveReasoningControl({
    backend,
    model,
    modelReasoning,
    effortLevel: supportedReasoningLevel(
      modelReasoning,
      model,
      'effort',
      effortChoice ?? resolveDefaultEffortLevel(backend, preferences)
    ),
    thinkingLevel: supportedReasoningLevel(
      modelReasoning,
      model,
      'thinking',
      thinkingChoice ?? preferences?.thinking_level ?? DEFAULT_THINKING_LEVEL
    ),
    useAdaptiveThinking:
      backend === 'antigravity' ||
      backend === 'muse' ||
      providerSupportsAdaptiveThinking(
        model,
        null,
        preferences?.custom_cli_profiles,
        cliStatus?.version ?? null,
        modelReasoning === undefined
          ? undefined
          : modelReasoning?.type === 'effort'
      ),
    hideThinkingLevel: backend === 'cursor',
  })

  const { data: remoteBranches, isLoading: branchesLoading } =
    useWorktreeBranches(targetProjectId)
  const defaultBranch = targetProject?.default_branch
  const branchOptions = useMemo(
    () =>
      draftBaseBranchOptions(
        (remoteBranches ?? []).map(worktreeBaseBranchOption).filter(Boolean),
        defaultBranch
      ),
    [remoteBranches, defaultBranch]
  )
  const baseBranch =
    chosenBranch && branchOptions.includes(chosenBranch)
      ? chosenBranch
      : (defaultBranch ?? branchOptions[0])

  const attachments = useDraftAttachments(serverId)
  const attachmentsLoading = attachments.images.some(image => image.loading)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const canStart =
    prompt.trim().length > 0 &&
    !!model &&
    serverCanStart &&
    !starting &&
    !attachmentsLoading

  const handleStart = async () => {
    if (!canStart) return
    setStarting(true)
    const toastId = toast.loading(`Starting a worktree on ${serverName}...`)
    try {
      const result = await invoke<{ worktreeIds: string[] }>(
        'start_prompt_on_models',
        {
          projectId: targetProjectId,
          prompt,
          targets: [
            {
              backend,
              model,
              ...(reasoning.kind === 'effort'
                ? { effortLevel: reasoning.value }
                : reasoning.kind === 'thinking'
                  ? { thinkingLevel: reasoning.value }
                  : {}),
            },
          ],
          executionMode,
          baseBranch,
          pendingImages: attachments.images,
          pendingFiles: attachments.files,
          pendingTextFiles: attachments.textFiles,
        }
      )
      toast.success('Worktree started', { id: toastId })
      queryClient.invalidateQueries({
        queryKey: projectsQueryKeys.worktrees(targetProjectId),
      })
      const worktreeId = result.worktreeIds[0]
      if (worktreeId) openStartedWorktree(targetProjectId, worktreeId)
      if (embedded) embedded.onDone()
      else useUIStore.getState().closeWorktreeDraft()
    } catch (error) {
      // Keep the draft so the prompt is not lost.
      toast.error(`Failed to start the worktree: ${error}`, { id: toastId })
      setStarting(false)
    }
  }

  // Esc discards the draft unless a menu or dialog is open.
  const isEmbedded = !!embedded
  useEffect(() => {
    if (isEmbedded) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return
      if (hasBlockingOpenOverlay()) return
      event.preventDefault()
      useUIStore.getState().closeWorktreeDraft()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [isEmbedded])

  const textareaRef = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    textareaRef.current?.focus()
  }, [])

  return (
    <div
      className={cn(
        'flex w-full flex-col items-center',
        !embedded && 'h-full justify-center overflow-y-auto bg-background px-4'
      )}
    >
      <div className="w-full max-w-3xl">
        {!embedded && (
          <div className="mb-4 flex items-baseline gap-2 px-1">
            <span className="truncate text-sm text-muted-foreground">
              {sourceProject?.name}
            </span>
            <span className="ml-auto hidden shrink-0 items-center gap-1.5 text-xs text-muted-foreground sm:flex">
              <Kbd>Esc</Kbd> discard draft
            </span>
          </div>
        )}
        <form
          className="relative overflow-hidden sm:rounded-lg border-t border-border/30 bg-card sm:border dark:bg-[color-mix(in_oklab,var(--background),white_3%)]"
          onSubmit={event => {
            event.preventDefault()
            void handleStart()
          }}
        >
          <div className="px-4 pt-3 pb-2 md:px-6">
            <Textarea
              ref={textareaRef}
              rows={3}
              value={prompt}
              onChange={event => setPrompt(event.target.value)}
              onPaste={event => {
                // Pasted images and files attach; pasted text stays text.
                const files = event.clipboardData.files
                if (files.length === 0) return
                event.preventDefault()
                void attachments.attach(files)
              }}
              onKeyDown={event => {
                if (event.key === 'Enter' && isModKeyEvent(event.nativeEvent)) {
                  event.preventDefault()
                  void handleStart()
                }
              }}
              data-mod-enter-submit
              aria-label="Prompt"
              placeholder="What should the agent work on?"
              disabled={starting}
              className="min-h-[40px] max-h-[50vh] resize-none rounded-none border-0 bg-transparent p-0 font-mono text-base shadow-none outline-none focus-visible:border-0 dark:bg-transparent md:text-sm"
            />
          </div>
          <FilePreview
            files={attachments.files}
            onRemove={id =>
              useChatStore.getState().removePendingFile(attachments.key, id)
            }
            disabled={starting}
          />
          <ImagePreview
            images={attachments.images}
            onRemove={id =>
              useChatStore.getState().removePendingImage(attachments.key, id)
            }
            disabled={starting}
            sessionId={attachments.key}
          />
          <TextFilePreview
            textFiles={attachments.textFiles}
            onRemove={id =>
              useChatStore.getState().removePendingTextFile(attachments.key, id)
            }
            disabled={starting}
            sessionId={attachments.key}
          />
          <div className="flex px-4 py-2 md:px-6">
            <div className="flex w-full min-w-0 items-center">
              <input
                ref={fileInputRef}
                type="file"
                multiple
                tabIndex={-1}
                className="sr-only"
                aria-hidden="true"
                onChange={event => {
                  const files = event.target.files
                  if (files && files.length > 0) {
                    void attachments.attach(Array.from(files))
                  }
                  event.target.value = ''
                  textareaRef.current?.focus()
                }}
              />
              <button
                type="button"
                disabled={starting}
                title="Attach files"
                aria-label="Attach files"
                onClick={() => fileInputRef.current?.click()}
                className="flex h-8 items-center gap-1 px-2 text-xs font-medium text-muted-foreground hover:bg-muted/80 hover:text-foreground disabled:opacity-50"
              >
                <Paperclip className="h-3.5 w-3.5" />
              </button>
              <SettingsTargetProvider serverId={serverId}>
                <DesktopBackendModelPicker
                  disabled={starting}
                  keyboardShortcuts={false}
                  triggerClassName="!flex h-8 min-w-0 border-transparent bg-transparent px-3 text-xs font-medium text-muted-foreground hover:bg-muted/80 hover:text-foreground"
                  selectedBackend={backend}
                  selectedModel={model}
                  selectedProvider={null}
                  installedBackends={installedBackends}
                  customCliProfiles={
                    preferences?.custom_cli_profiles ?? EMPTY_PROFILES
                  }
                  onModelChange={nextModel =>
                    setChoice({ backend, model: nextModel })
                  }
                  onBackendModelChange={(nextBackend, nextModel) =>
                    setChoice({ backend: nextBackend, model: nextModel })
                  }
                  triggerSuffix={
                    reasoning.label && (
                      <span className="shrink-0 text-muted-foreground/80">
                        · {reasoning.label}
                      </span>
                    )
                  }
                  sidePanel={
                    <ReasoningPanel
                      reasoning={reasoning}
                      onEffortLevelChange={setEffortChoice}
                      onThinkingLevelChange={setThinkingChoice}
                    />
                  }
                  closeOnSelect={false}
                  footer={
                    <ExecutionModeDropdown
                      backend={backend}
                      executionMode={executionMode}
                      availableModes={DRAFT_MODE_VALUES}
                      onSetExecutionMode={next =>
                        setMode(next as DraftExecutionMode)
                      }
                      className="ml-auto"
                      align="end"
                      modal={false}
                    />
                  }
                />
              </SettingsTargetProvider>
              <div className="ml-auto shrink-0 py-1 pl-2">
                <button
                  type="submit"
                  disabled={!canStart}
                  className="flex h-8 items-center gap-2 px-3 text-xs font-medium text-foreground hover:bg-muted/80 disabled:opacity-50"
                >
                  {starting && <Loader2 className="size-3.5 animate-spin" />}
                  Start
                  <Kbd>{formatShortcutDisplay('mod+enter')}</Kbd>
                </button>
              </div>
            </div>
          </div>
        </form>
        <div className="mt-1.5 flex flex-wrap items-center gap-1 px-1">
          <RunOnSelect
            variant="strip"
            sourceProjectId={sourceProjectId}
            value={targetProjectId}
            onChange={embedded?.onTargetChange ?? setChosenTargetId}
            disabled={starting}
          />
          {targets.length > 1 && (
            <span className="text-muted-foreground/40">·</span>
          )}
          <Popover open={branchOpen} onOpenChange={setBranchOpen}>
            <PopoverTrigger asChild>
              <button
                type="button"
                role="combobox"
                aria-expanded={branchOpen}
                aria-label="Base branch"
                title={baseBranch}
                disabled={starting}
                className="flex h-7 min-w-0 items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:bg-accent hover:text-foreground"
              >
                <span className="text-muted-foreground/80">From</span>
                <GitBranch className="size-3.5 shrink-0" />
                <span className="truncate font-medium text-foreground">
                  {baseBranch ?? (branchesLoading ? 'Loading…' : 'default')}
                </span>
                <ChevronsUpDown className="size-3 shrink-0 opacity-50" />
              </button>
            </PopoverTrigger>
            <PopoverContent
              className="p-0 w-auto min-w-[240px] max-w-[min(36rem,var(--radix-popover-content-available-width))]"
              align="start"
              collisionPadding={8}
              onWheel={event => event.stopPropagation()}
            >
              <Command>
                <CommandInput placeholder="Search branches..." />
                <CommandList onWheel={event => event.stopPropagation()}>
                  <CommandEmpty>
                    {branchesLoading
                      ? 'Loading branches…'
                      : 'No branches found.'}
                  </CommandEmpty>
                  <CommandGroup>
                    {branchOptions.map(branch => (
                      <CommandItem
                        key={branch}
                        value={branch}
                        onSelect={() => {
                          // cmdk lowercases the onSelect argument.
                          setChosenBranch(branch)
                          setBranchOpen(false)
                        }}
                      >
                        <Check
                          className={cn(
                            'mr-2 size-3.5 shrink-0',
                            branch === baseBranch ? 'opacity-100' : 'opacity-0'
                          )}
                        />
                        <span className="min-w-0 [overflow-wrap:anywhere] font-mono text-xs">
                          {branch}
                        </span>
                      </CommandItem>
                    ))}
                  </CommandGroup>
                </CommandList>
              </Command>
            </PopoverContent>
          </Popover>
        </div>
        {!serverCanStart && (
          <p role="alert" className="mt-2 px-1 text-xs text-destructive">
            Update Jean on {serverName} to start a prompt there
          </p>
        )}
      </div>
    </div>
  )
}

export default NewWorktreeDraftView
