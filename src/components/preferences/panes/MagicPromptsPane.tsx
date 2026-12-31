import React, { useState, useCallback, useEffect, useRef, useMemo } from 'react'
import {
  Check,
  ChevronsUpDown,
  Plus,
  RotateCcw,
  Trash2,
} from '@/components/icons/reicon'
import { BackendModelPickerContent } from '@/components/chat/toolbar/BackendModelPickerContent'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Switch } from '@/components/ui/switch'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { PickerPopover } from '@/components/ui/picker-popover'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { usePreferences, usePatchPreferences } from '@/services/preferences'
import { useServerCapabilities } from '@/services/server-capabilities'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useAvailableOpencodeModels } from '@/services/opencode-cli'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { useAvailableCursorModels } from '@/services/cursor-cli'
import { useAvailableCommandCodeModels } from '@/services/commandcode-cli'
import { useAvailablePiModels } from '@/services/pi-cli'
import { useAvailableGrokModels } from '@/services/grok-cli'
import { useAvailableKimiModels } from '@/services/kimi-cli'
import { useAvailableAntigravityModels } from '@/services/antigravity-cli'
import {
  MUSE_FALLBACK_MODELS,
  useAvailableMuseModels,
} from '@/services/muse-cli'
import {
  getCatalogModelOptions,
  getCatalogDefaultModelOptions,
  getCatalogModelFastInfo,
  useModelCatalog,
} from '@/services/model-catalog'
import {
  formatCursorModelLabel,
  formatGrokModelOptionLabel,
  formatOpencodeModelLabel,
} from '@/components/chat/toolbar/toolbar-utils'
import {
  COMMANDCODE_MODEL_OPTIONS as COMMANDCODE_FALLBACK_OPTIONS,
  CURSOR_MODEL_OPTIONS as CURSOR_FALLBACK_OPTIONS,
  OPENCODE_MODEL_OPTIONS as OPENCODE_FALLBACK_OPTIONS,
  PI_MODEL_OPTIONS as PI_FALLBACK_OPTIONS,
  GROK_MODEL_OPTIONS as GROK_FALLBACK_OPTIONS,
  KIMI_MODEL_OPTIONS as KIMI_FALLBACK_OPTIONS,
  ANTIGRAVITY_MODEL_OPTIONS as ANTIGRAVITY_FALLBACK_OPTIONS,
} from '@/components/chat/toolbar/toolbar-options'
import {
  DEFAULT_INVESTIGATE_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_PR_PROMPT,
  DEFAULT_PR_CONTENT_PROMPT,
  DEFAULT_COMMIT_MESSAGE_PROMPT,
  DEFAULT_CODE_REVIEW_PROMPT,
  DEFAULT_RESOLVE_CONFLICTS_PROMPT,
  DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT,
  DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT,
  DEFAULT_INVESTIGATE_ADVISORY_PROMPT,
  DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_ORBIT_TASK_PROMPT,
  DEFAULT_RELEASE_NOTES_PROMPT,
  DEFAULT_REVIEW_COMMENTS_PROMPT,
  DEFAULT_PRE_RELEASE_REVIEW_PROMPT,
  DEFAULT_SESSION_NAMING_PROMPT,
  DEFAULT_PARALLEL_EXECUTION_PROMPT,
  DEFAULT_GLOBAL_SYSTEM_PROMPT,
  DEFAULT_SERVER_SYSTEM_PROMPT,
  DEFAULT_PROVIDER_SWITCH_HANDOFF_PROMPT,
  DEFAULT_MAGIC_PROMPTS,
  DEFAULT_MAGIC_PROMPT_MODELS,
  DEFAULT_MAGIC_PROMPT_PROVIDERS,
  DEFAULT_MAGIC_PROMPT_BACKENDS,
  DEFAULT_MAGIC_PROMPT_EFFORTS,
  DEFAULT_MAGIC_PROMPT_MODES,
  DEFAULT_MAGIC_PROMPT_OPTIONS,
  isCommandCodeModel,
  isCodexModel,
  isCursorModel,
  isGrokModel,
  isKimiModel,
  isAntigravityCliModel,
  isMuseModel,
  isPiModel,
  type MagicPrompts,
  type MagicPromptModels,
  type MagicPromptReasoningEfforts,
  type MagicPromptProviders,
  type MagicPromptBackends,
  type MagicPromptModel,
  type MagicPromptModes,
  type MagicPromptExecutionMode,
  type MagicCodeReviewConfig,
  type CliBackend,
  getProviderAliasModelOptions,
  toProviderAliasModel,
} from '@/types/preferences'
import { cn } from '@/lib/utils'
import {
  BackendLabel,
  getBackendPlainLabel,
} from '@/components/ui/backend-label'
import {
  codeReviewConfigKey,
  resolveCodeReviewConfigs,
} from '@/lib/code-review-configs'
import { getMagicPromptModelReasoning } from './magic-prompt-reasoning'
import { applyEffectiveMagic, useEffectiveMagic } from '@/services/magic'
import { parseServerResourceKey } from '@/lib/server-resource'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import {
  globalMagicValue,
  useProjectMagicWrites,
  type MagicGroup,
  type MagicPatch,
} from '@/components/projects/panes/project-magic-writes'
import { ParallelReviewSettings } from './ParallelReviewSettings'
import { MagicOverrideHint } from './MagicOverrideHint'
import { MagicCommandsSection } from './MagicCommandsSection'
import { InvestigateIssueOptions } from './InvestigateIssueOptions'

interface VariableInfo {
  name: string
  description: string
}

interface PromptConfig {
  key: keyof MagicPrompts
  modelKey?: keyof MagicPromptModels
  effortKey?: keyof MagicPromptReasoningEfforts
  providerKey?: keyof MagicPromptProviders
  backendKey?: keyof MagicPromptBackends
  modeKey?: keyof MagicPromptModes
  label: string
  description: string
  variables: VariableInfo[]
  defaultValue: string
  defaultModel?: MagicPromptModel
}

interface PromptSection {
  label: string
  configs: PromptConfig[]
}

const PROMPT_SECTIONS: PromptSection[] = [
  {
    label: 'Investigation',
    configs: [
      {
        key: 'investigate_issue',
        modelKey: 'investigate_issue_model',
        effortKey: 'investigate_issue_effort',
        providerKey: 'investigate_issue_provider',
        backendKey: 'investigate_issue_backend',
        modeKey: 'investigate_issue_mode',
        label: 'Investigate Issue',
        description:
          'Prompt for analyzing GitHub issues loaded into the context.',
        variables: [
          {
            name: '{issueRefs}',
            description: 'Issue numbers (e.g., #123, #456)',
          },
          {
            name: '{issueWord}',
            description: '"issue" or "issues" based on count',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_ISSUE_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_pr',
        modelKey: 'investigate_pr_model',
        effortKey: 'investigate_pr_effort',
        providerKey: 'investigate_pr_provider',
        backendKey: 'investigate_pr_backend',
        modeKey: 'investigate_pr_mode',
        label: 'Investigate PR',
        description:
          'Prompt for analyzing GitHub pull requests loaded into the context.',
        variables: [
          {
            name: '{prRefs}',
            description: 'PR numbers (e.g., #123, #456)',
          },
          {
            name: '{prWord}',
            description: '"pull request" or "pull requests" based on count',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_PR_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_workflow_run',
        modelKey: 'investigate_workflow_run_model',
        effortKey: 'investigate_workflow_run_effort',
        providerKey: 'investigate_workflow_run_provider',
        backendKey: 'investigate_workflow_run_backend',
        modeKey: 'investigate_workflow_run_mode',
        label: 'Investigate Workflow Run',
        description:
          'Prompt for investigating failed GitHub Actions workflow runs.',
        variables: [
          {
            name: '{workflowName}',
            description: 'Name of the workflow (e.g., CI, Deploy)',
          },
          {
            name: '{runUrl}',
            description: 'URL to the workflow run on GitHub',
          },
          { name: '{runId}', description: 'Numeric ID of the workflow run' },
          { name: '{branch}', description: 'Branch the workflow ran on' },
          {
            name: '{displayTitle}',
            description: 'Commit message or PR title that triggered the run',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_security_alert',
        modelKey: 'investigate_security_alert_model',
        effortKey: 'investigate_security_alert_effort',
        providerKey: 'investigate_security_alert_provider',
        backendKey: 'investigate_security_alert_backend',
        modeKey: 'investigate_security_alert_mode',
        label: 'Investigate Dependabot Alert',
        description:
          'Prompt for investigating Dependabot vulnerability alerts in dependencies.',
        variables: [
          {
            name: '{alertRefs}',
            description:
              'Alert references (e.g., #42 lodash (critical), #43 express (high))',
          },
          {
            name: '{alertWord}',
            description: '"alert" or "alerts" based on count',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_advisory',
        modelKey: 'investigate_advisory_model',
        effortKey: 'investigate_advisory_effort',
        providerKey: 'investigate_advisory_provider',
        backendKey: 'investigate_advisory_backend',
        modeKey: 'investigate_advisory_mode',
        label: 'Investigate Security Advisory',
        description: 'Prompt for investigating repository security advisories.',
        variables: [
          {
            name: '{advisoryRefs}',
            description: 'Advisory references (e.g., GHSA-xxxx-yyyy (high))',
          },
          {
            name: '{advisoryWord}',
            description: '"advisory" or "advisories" based on count',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_ADVISORY_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_linear_issue',
        modelKey: 'investigate_linear_issue_model',
        effortKey: 'investigate_linear_issue_effort',
        providerKey: 'investigate_linear_issue_provider',
        backendKey: 'investigate_linear_issue_backend',
        modeKey: 'investigate_linear_issue_mode',
        label: 'Investigate Linear Issue',
        description:
          'Prompt for analyzing Linear issues. Issue content is embedded directly since Claude CLI cannot access the Linear API.',
        variables: [
          {
            name: '{linearRefs}',
            description: 'Issue identifiers (e.g., ENG-123, ENG-456)',
          },
          {
            name: '{linearWord}',
            description: '"issue" or "issues" based on count',
          },
          {
            name: '{linearContext}',
            description: 'Full markdown content of the loaded Linear issues',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_sentry_issue',
        modelKey: 'investigate_sentry_issue_model',
        effortKey: 'investigate_sentry_issue_effort',
        providerKey: 'investigate_sentry_issue_provider',
        backendKey: 'investigate_sentry_issue_backend',
        modeKey: 'investigate_sentry_issue_mode',
        label: 'Investigate Sentry Issue',
        description:
          'Prompt for analyzing Sentry issues. Event details and stack traces are embedded directly in the prompt.',
        variables: [
          {
            name: '{sentryRefs}',
            description: 'Sentry issue identifiers (e.g., COOLIFY-BXB)',
          },
          {
            name: '{sentryWord}',
            description: '"issue" or "issues" based on count',
          },
          {
            name: '{sentryContext}',
            description: 'Full markdown context of the loaded Sentry issues',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'investigate_orbit_task',
        modelKey: 'investigate_orbit_task_model',
        effortKey: 'investigate_orbit_task_effort',
        providerKey: 'investigate_orbit_task_provider',
        backendKey: 'investigate_orbit_task_backend',
        modeKey: 'investigate_orbit_task_mode',
        label: 'Investigate Orbit Task',
        description:
          'Prompt for analyzing Orbit tasks. Task content and comments are embedded directly in the prompt.',
        variables: [
          {
            name: '{orbitRefs}',
            description: 'Task identifiers (e.g., ENG-12, ENG-34)',
          },
          {
            name: '{orbitWord}',
            description: '"task" or "tasks" based on count',
          },
          {
            name: '{orbitContext}',
            description: 'Full markdown content of the loaded Orbit tasks',
          },
        ],
        defaultValue: DEFAULT_INVESTIGATE_ORBIT_TASK_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
    ],
  },
  {
    label: 'Git Operations',
    configs: [
      {
        key: 'code_review',
        modelKey: 'code_review_model',
        effortKey: 'code_review_effort',
        providerKey: 'code_review_provider',
        backendKey: 'code_review_backend',
        label: 'Code Review',
        description:
          'Prompt for Jean review. It is sent as a chat message to a new "Review" session, which uses the first reviewer below.',
        variables: [
          {
            name: '{base_branch}',
            description: 'Base branch to compare against (e.g. origin/main)',
          },
        ],
        defaultValue: DEFAULT_CODE_REVIEW_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'review_comments',
        modelKey: 'review_comments_model',
        effortKey: 'review_comments_effort',
        providerKey: 'review_comments_provider',
        backendKey: 'review_comments_backend',
        modeKey: 'review_comments_mode',
        label: 'Review Comments',
        description:
          'Prompt for addressing inline PR review comments selected from the Review Comments dialog.',
        variables: [
          {
            name: '{prNumber}',
            description: 'Pull request number',
          },
          {
            name: '{reviewComments}',
            description:
              'Formatted selected review comments with file paths, diffs, and bodies',
          },
        ],
        defaultValue: DEFAULT_REVIEW_COMMENTS_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'commit_message',
        modelKey: 'commit_message_model',
        effortKey: 'commit_message_effort',
        providerKey: 'commit_message_provider',
        backendKey: 'commit_message_backend',
        label: 'Commit Message',
        description:
          'Prompt for generating commit messages from staged changes.',
        variables: [
          {
            name: '{diff_stat}',
            description: 'Compact file change summary (git diff --stat)',
          },
          { name: '{status}', description: 'Git status output' },
          { name: '{diff}', description: 'Staged changes diff' },
          {
            name: '{recent_commits}',
            description: 'Recent commit messages for style',
          },
        ],
        defaultValue: DEFAULT_COMMIT_MESSAGE_PROMPT,
        defaultModel: 'sonnet',
      },
      {
        key: 'pr_content',
        modelKey: 'pr_content_model',
        effortKey: 'pr_content_effort',
        providerKey: 'pr_content_provider',
        backendKey: 'pr_content_backend',
        label: 'PR Description',
        description:
          'Prompt for generating pull request titles and descriptions.',
        variables: [
          {
            name: '{current_branch}',
            description: 'Name of the feature branch',
          },
          {
            name: '{target_branch}',
            description: 'Branch to merge into (e.g., main)',
          },
          {
            name: '{commit_count}',
            description: 'Number of commits in the PR',
          },
          {
            name: '{context}',
            description: 'Loaded issue/PR/security/Linear context content',
          },
          {
            name: '{related_pull_requests}',
            description:
              'Exact PR reference strings derived from merged PRs mentioned in commit subjects.',
          },
          { name: '{commits}', description: 'List of commit messages' },
          { name: '{diff}', description: 'Git diff of all changes' },
        ],
        defaultValue: DEFAULT_PR_CONTENT_PROMPT,
        defaultModel: 'sonnet',
      },
      {
        key: 'resolve_conflicts',
        modelKey: 'resolve_conflicts_model',
        effortKey: 'resolve_conflicts_effort',
        providerKey: 'resolve_conflicts_provider',
        backendKey: 'resolve_conflicts_backend',
        modeKey: 'resolve_conflicts_mode',
        label: 'Resolve Conflicts',
        description: 'Instructions appended to conflict resolution prompts.',
        variables: [],
        defaultValue: DEFAULT_RESOLVE_CONFLICTS_PROMPT,
        defaultModel: 'claude-opus-5-5',
      },
      {
        key: 'release_notes',
        modelKey: 'release_notes_model',
        effortKey: 'release_notes_effort',
        providerKey: 'release_notes_provider',
        backendKey: 'release_notes_backend',
        label: 'Release Notes',
        description:
          'Prompt for generating release notes from changes since a prior release.',
        variables: [
          {
            name: '{tag}',
            description: 'Tag of the selected release',
          },
          {
            name: '{previous_release_name}',
            description: 'Name of the selected release',
          },
          {
            name: '{commits}',
            description: 'Commit messages since the selected release',
          },
          {
            name: '{pull_requests}',
            description:
              'Matched merged pull requests and detected issue references',
          },
          {
            name: '{related_pull_requests}',
            description:
              'Exact PR/issue reference formats detected from closing keywords',
          },
        ],
        defaultValue: DEFAULT_RELEASE_NOTES_PROMPT,
        defaultModel: 'sonnet',
      },
      {
        key: 'pre_release_review',
        label: 'Pre-release Review',
        description:
          'Prompt sent to the current session from Magic → Pre-release Review. Reviews all changes against the worktree’s base branch. Uses the session’s current model and mode.',
        variables: [
          {
            name: '{base_branch}',
            description: 'Base branch ref of the worktree (e.g., origin/main)',
          },
        ],
        defaultValue: DEFAULT_PRE_RELEASE_REVIEW_PROMPT,
      },
    ],
  },
  {
    label: 'Session',
    configs: [
      {
        key: 'session_naming',
        modelKey: 'session_naming_model',
        effortKey: 'session_naming_effort',
        providerKey: 'session_naming_provider',
        backendKey: 'session_naming_backend',
        label: 'Session Naming',
        description:
          'Prompt for generating session titles from the first message. Used for both auto-naming and manual regeneration.',
        variables: [
          {
            name: '{message}',
            description: "The user's first message in the session",
          },
        ],
        defaultValue: DEFAULT_SESSION_NAMING_PROMPT,
        defaultModel: 'sonnet',
      },
    ],
  },
  {
    label: 'System Prompts',
    configs: [
      {
        key: 'parallel_execution',
        label: 'Parallel Execution',
        description:
          'Sub-agent prompting for every chat session. Clear this prompt to tell the model not to spawn Task sub-agents. The model, reasoning and review are the defaults for "Next steps" below a recap.',
        variables: [],
        defaultValue: DEFAULT_PARALLEL_EXECUTION_PROMPT,
        modelKey: 'parallel_execution_model',
        effortKey: 'parallel_execution_effort',
        backendKey: 'parallel_execution_backend',
        defaultModel: DEFAULT_MAGIC_PROMPT_MODELS.parallel_execution_model,
      },
      {
        key: 'global_system_prompt',
        label: 'Global System Prompt',
        description:
          'Global system prompt appended to every chat session (like ~/.claude/CLAUDE.md).',
        variables: [],
        defaultValue: DEFAULT_GLOBAL_SYSTEM_PROMPT,
      },
      {
        key: 'server_system_prompt',
        label: 'Server System Prompt',
        description:
          'Replaces the global system prompt in sessions of servers (Servers tab). Server sessions start in Supervised mode.',
        variables: [
          { name: '{server_name}', description: 'Server display name' },
          {
            name: '{connection}',
            description:
              'How to run commands: the SSH line for remote servers, or "run directly" for Local',
          },
          {
            name: '{ssh_command}',
            description: 'Non-interactive SSH command prefix (empty for Local)',
          },
        ],
        defaultValue: DEFAULT_SERVER_SYSTEM_PROMPT,
      },
      {
        key: 'provider_switch_handoff',
        label: 'Provider Switch Handoff',
        description:
          'Hidden prompt prepended when a session switches between AI backends so the new provider uses Jean-local history as context.',
        variables: [
          {
            name: '{previous_backend}',
            description: 'Backend used by the previous run',
          },
          {
            name: '{current_backend}',
            description: 'Backend used by the current run',
          },
          {
            name: '{history}',
            description: 'Bounded Jean-local conversation history',
          },
        ],
        defaultValue: DEFAULT_PROVIDER_SWITCH_HANDOFF_PROMPT,
      },
    ],
  },
]

// Flat list for lookups
const PROMPT_CONFIGS = PROMPT_SECTIONS.flatMap(s => s.configs)
const PROMPT_CONFIG_KEYS = new Set(PROMPT_CONFIGS.map(config => config.key))
const MAGIC_PROMPT_HIGHLIGHT_DURATION_MS = 1800

// Bulk presets still cover the persisted summary fields for older clients.
const BULK_PROMPTS: Pick<
  PromptConfig,
  'modelKey' | 'effortKey' | 'providerKey' | 'backendKey' | 'modeKey'
>[] = [
  ...PROMPT_CONFIGS,
  {
    modelKey: 'context_summary_model',
    effortKey: 'context_summary_effort',
    providerKey: 'context_summary_provider',
    backendKey: 'context_summary_backend',
  },
]

const BULK_REASONING_EFFORT = 'medium'

/** Medium when the model offers it, else the model default. */
function getBulkReasoningEffort(
  catalog: Parameters<typeof getMagicPromptModelReasoning>[0],
  backend: CliBackend,
  model: MagicPromptModel
): string | null {
  const reasoning = getMagicPromptModelReasoning(
    catalog,
    backend,
    model,
    null,
    []
  )
  if (!reasoning) return null
  return reasoning.levels.some(level => level.value === BULK_REASONING_EFFORT)
    ? BULK_REASONING_EFFORT
    : reasoning.default
}

function getBulkReasoningEfforts(
  catalog: Parameters<typeof getMagicPromptModelReasoning>[0],
  backend: CliBackend,
  models: MagicPromptModels
): MagicPromptReasoningEfforts {
  const efforts = { ...DEFAULT_MAGIC_PROMPT_EFFORTS }
  for (const config of BULK_PROMPTS) {
    if (!config.modelKey || !config.effortKey) continue
    efforts[config.effortKey] = getBulkReasoningEffort(
      catalog,
      backend,
      models[config.modelKey]
    )
  }
  return efforts
}

function makeCodeReviewConfig(
  catalog: Parameters<typeof getMagicPromptModelReasoning>[0],
  backend: CliBackend,
  model: MagicPromptModel
): MagicCodeReviewConfig {
  return {
    backend,
    model,
    reasoning_effort: getBulkReasoningEffort(catalog, backend, model),
    fix_mode: DEFAULT_MAGIC_PROMPT_MODES.code_review_fix_mode,
  }
}

export function getMagicPromptItemId(key: keyof MagicPrompts): string {
  return `settings-magic-prompt-${key}`
}

interface MagicPromptsPaneProps {
  searchTargetPromptKey?: keyof MagicPrompts | null
  /**
   * Project mode: show the project's effective values and write the
   * project's local overrides (projects.json) instead of the preferences.
   */
  projectId?: string
}

function formatOpenCodeLabel(value: string) {
  const formatted = formatOpencodeModelLabel(value)
  return value.startsWith('opencode/')
    ? formatted.replace(/\s+\(OpenCode\)$/, '')
    : formatted
}

export const MagicPromptsPane: React.FC<MagicPromptsPaneProps> = ({
  searchTargetPromptKey = null,
  projectId,
}) => {
  const isProject = Boolean(projectId)
  const projectServerId = projectId
    ? (parseServerResourceKey(projectId)?.serverId ?? LOCAL_SERVER_ID)
    : undefined
  const { data: preferences } = usePreferences(projectServerId)
  const { data: effectiveMagic, isLoading: isEffectiveMagicLoading } =
    useEffectiveMagic({ projectId })
  const projectWrites = useProjectMagicWrites(projectId ?? '')
  // Values shown and edited: the project's effective values in project mode.
  const magicSource = isProject
    ? applyEffectiveMagic(preferences, effectiveMagic)
    : preferences
  const sources = effectiveMagic?.sources
  const { data: serverCapabilities } = useServerCapabilities()
  const patchPreferences = usePatchPreferences()
  const [selectedKey, setSelectedKey] =
    useState<keyof MagicPrompts>('investigate_issue')
  const [highlightedKey, setHighlightedKey] = useState<
    keyof MagicPrompts | null
  >(null)
  const [localValue, setLocalValue] = useState('')
  const [modelPopoverOpen, setModelPopoverOpen] = useState(false)
  const [bulkModelPopoverOpen, setBulkModelPopoverOpen] = useState(false)
  const [bulkSelection, setBulkSelection] = useState<{
    backend: CliBackend
    model: MagicPromptModel
    label: string
  } | null>(null)
  // Claude custom provider (e.g. OpenRouter) for "Apply to all prompts".
  // null = Anthropic / global default provider.
  const [bulkProvider, setBulkProvider] = useState<string | null>(null)
  const [bulkMode, setBulkMode] = useState<MagicPromptExecutionMode>('plan')
  const saveTimeoutRef = useRef<NodeJS.Timeout | null>(null)
  const highlightTimeoutRef = useRef<NodeJS.Timeout | null>(null)

  const { data: availableOpencodeModels } = useAvailableOpencodeModels()
  const { data: availableCursorModels } = useAvailableCursorModels()
  const { data: availableCommandCodeModels } = useAvailableCommandCodeModels()
  const { data: availablePiModels } = useAvailablePiModels()
  const { data: availableGrokModels } = useAvailableGrokModels()
  const { data: availableKimiModels } = useAvailableKimiModels()
  const { data: availableAntigravityModels } = useAvailableAntigravityModels()
  const { data: availableMuseModels } = useAvailableMuseModels()
  const { data: modelCatalog } = useModelCatalog()
  const { installedBackends } = useInstalledBackends()
  const reasoningCatalog = useReasoningCatalog({
    enabled: installedBackends.includes('opencode'),
  })
  const magicPromptBackends = useMemo(
    () => installedBackends.filter(backend => backend !== 'devin'),
    [installedBackends]
  )

  const claudeModelOptions = useMemo(
    () =>
      getCatalogModelOptions(modelCatalog, 'claude').map(option => ({
        value: option.value as MagicPromptModel,
        label: option.label.replace(/^Claude\s+/, ''),
      })),
    [modelCatalog]
  )

  const codexModelOptions = useMemo(
    () =>
      getCatalogDefaultModelOptions(modelCatalog, 'codex').map(option => ({
        value: option.value as MagicPromptModel,
        label: option.label,
      })),
    [modelCatalog]
  )

  const opencodeModelOptions = useMemo(() => {
    const models = availableOpencodeModels?.length
      ? availableOpencodeModels
      : OPENCODE_FALLBACK_OPTIONS.map(o => o.value)
    return models.map(value => ({
      value: value as MagicPromptModel,
      label: formatOpenCodeLabel(value),
    }))
  }, [availableOpencodeModels])
  const cursorModelOptions = useMemo(() => {
    const models = availableCursorModels?.length
      ? availableCursorModels.map(model => ({
          value: `cursor/${model.id}`,
          label: model.label || formatCursorModelLabel(model.id),
        }))
      : CURSOR_FALLBACK_OPTIONS
    return models.map(option => ({
      value: option.value as MagicPromptModel,
      label: option.label || formatCursorModelLabel(option.value),
    }))
  }, [availableCursorModels])
  const commandCodeModelOptions = useMemo(() => {
    const options = availableCommandCodeModels?.length
      ? [
          { value: 'commandcode/default', label: 'CLI default (no --model)' },
          ...availableCommandCodeModels.map(model => ({
            value: `commandcode/${model.id}`,
            label: model.label,
          })),
        ]
      : COMMANDCODE_FALLBACK_OPTIONS
    return options.map(option => ({
      value: option.value as MagicPromptModel,
      label: option.label,
    }))
  }, [availableCommandCodeModels])

  const piModelOptions = useMemo(() => {
    const models = availablePiModels?.length
      ? availablePiModels.map(model => ({
          value: `pi/${model.id}`,
          label: model.label || model.id,
        }))
      : PI_FALLBACK_OPTIONS
    return models.map(option => ({
      value: option.value as MagicPromptModel,
      label: option.label,
    }))
  }, [availablePiModels])

  const grokModelOptions = useMemo(() => {
    const models = availableGrokModels?.length
      ? availableGrokModels.map(model => ({
          value: `grok/${model.id}`,
          label: formatGrokModelOptionLabel(`grok/${model.id}`, model.label),
        }))
      : GROK_FALLBACK_OPTIONS
    return models.map(option => ({
      value: option.value as MagicPromptModel,
      label: formatGrokModelOptionLabel(option.value, option.label),
    }))
  }, [availableGrokModels])

  const kimiModelOptions = useMemo(() => {
    const models = availableKimiModels?.length
      ? availableKimiModels.map(model => ({
          value: `kimi/${model.id}`,
          label: model.label || model.id,
        }))
      : KIMI_FALLBACK_OPTIONS
    return models.map(option => ({
      value: option.value as MagicPromptModel,
      label: option.label,
    }))
  }, [availableKimiModels])

  const antigravityModelOptions = useMemo(() => {
    const models = availableAntigravityModels?.length
      ? availableAntigravityModels.map(model => ({
          value: `antigravity/${model.id}`,
          label: model.label || model.id,
        }))
      : ANTIGRAVITY_FALLBACK_OPTIONS
    return models.map(option => ({
      value: option.value as MagicPromptModel,
      label: option.label,
    }))
  }, [availableAntigravityModels])

  const museModelOptions = useMemo(
    () =>
      (availableMuseModels ?? MUSE_FALLBACK_MODELS).map(model => ({
        value: model.id as MagicPromptModel,
        label: model.label || model.id,
      })),
    [availableMuseModels]
  )

  const currentPrompts = magicSource?.magic_prompts ?? DEFAULT_MAGIC_PROMPTS
  const currentModels =
    magicSource?.magic_prompt_models ?? DEFAULT_MAGIC_PROMPT_MODELS
  const currentProviders =
    magicSource?.magic_prompt_providers ?? DEFAULT_MAGIC_PROMPT_PROVIDERS
  const currentBackends =
    magicSource?.magic_prompt_backends ?? DEFAULT_MAGIC_PROMPT_BACKENDS
  const currentEfforts =
    magicSource?.magic_prompt_efforts ?? DEFAULT_MAGIC_PROMPT_EFFORTS
  const currentModes =
    magicSource?.magic_prompt_modes ?? DEFAULT_MAGIC_PROMPT_MODES
  const currentOptions =
    magicSource?.magic_prompt_options ?? DEFAULT_MAGIC_PROMPT_OPTIONS
  const profiles = useMemo(
    () => preferences?.custom_cli_profiles ?? [],
    [preferences?.custom_cli_profiles]
  )
  const writeMagic = useCallback(
    (patch: MagicPatch) => {
      if (!projectId) {
        patchPreferences.mutate(patch)
        return
      }
      // Project mode writes only the keys that change, as project overrides.
      projectWrites.applyPatch(
        {
          magic_prompts: currentPrompts,
          magic_prompt_models: currentModels,
          magic_prompt_providers: currentProviders,
          magic_prompt_backends: currentBackends,
          magic_prompt_efforts: currentEfforts,
          magic_prompt_modes: currentModes,
          magic_prompt_options: currentOptions,
        },
        patch
      )
    },
    [
      projectId,
      patchPreferences,
      projectWrites,
      currentPrompts,
      currentModels,
      currentProviders,
      currentBackends,
      currentEfforts,
      currentModes,
      currentOptions,
    ]
  )
  // eslint-disable-next-line @typescript-eslint/no-non-null-assertion
  const bundledSelectedConfig = PROMPT_CONFIGS.find(c => c.key === selectedKey)!
  const serverPrompt = serverCapabilities?.magicPrompts.find(
    prompt => prompt.id === selectedKey
  )
  const selectedConfig = serverPrompt
    ? {
        ...bundledSelectedConfig,
        label: serverPrompt.label,
        defaultValue: serverPrompt.defaultPrompt,
      }
    : bundledSelectedConfig
  const currentValue =
    currentPrompts[selectedKey] ?? selectedConfig.defaultValue
  const rawCurrentModel = selectedConfig.modelKey
    ? (currentModels[selectedConfig.modelKey] ?? selectedConfig.defaultModel)
    : undefined
  const currentProvider = selectedConfig.providerKey
    ? (currentProviders[selectedConfig.providerKey] ?? null)
    : undefined
  const currentBackend = selectedConfig.backendKey
    ? (currentBackends[selectedConfig.backendKey] ?? null)
    : undefined
  const currentMode = selectedConfig.modeKey
    ? (currentModes[selectedConfig.modeKey] ??
      DEFAULT_MAGIC_PROMPT_MODES[selectedConfig.modeKey])
    : undefined
  // Resolve effective backend for model filtering: per-operation override > global default_backend
  const rawEffectiveBackend =
    currentBackend ?? preferences?.default_backend ?? 'claude'
  const effectiveBackend =
    rawEffectiveBackend === 'devin' ? 'claude' : rawEffectiveBackend
  const modelMatchesEffectiveBackend = (model: string | undefined): boolean => {
    if (!model) return false
    switch (effectiveBackend) {
      case 'codex':
        return isCodexModel(model)
      case 'opencode':
        return model.startsWith('opencode/')
      case 'cursor':
        return isCursorModel(model)
      case 'pi':
        return isPiModel(model)
      case 'commandcode':
        return isCommandCodeModel(model)
      case 'grok':
        return isGrokModel(model)
      case 'kimi':
        return isKimiModel(model)
      case 'antigravity':
        return isAntigravityCliModel(model)
      case 'muse':
        return isMuseModel(model)
      case 'claude':
        return (
          !isCodexModel(model) &&
          !model.startsWith('opencode/') &&
          !isCursorModel(model) &&
          !isPiModel(model) &&
          !isCommandCodeModel(model) &&
          !isGrokModel(model) &&
          !isKimiModel(model) &&
          !isAntigravityCliModel(model) &&
          !isMuseModel(model)
        )
      default:
        return true
    }
  }
  const backendModel = (() => {
    if (!rawCurrentModel) return undefined
    if (modelMatchesEffectiveBackend(rawCurrentModel)) return rawCurrentModel
    if (effectiveBackend === 'codex') return codexModelOptions[0]?.value
    if (effectiveBackend === 'opencode') return opencodeModelOptions[0]?.value
    if (effectiveBackend === 'cursor') return cursorModelOptions[0]?.value
    if (effectiveBackend === 'pi') return piModelOptions[0]?.value
    if (effectiveBackend === 'commandcode')
      return commandCodeModelOptions[0]?.value
    if (effectiveBackend === 'grok') return grokModelOptions[0]?.value
    if (effectiveBackend === 'kimi') return kimiModelOptions[0]?.value
    if (effectiveBackend === 'antigravity')
      return antigravityModelOptions[0]?.value
    if (effectiveBackend === 'muse') return museModelOptions[0]?.value
    return selectedConfig.defaultModel ?? rawCurrentModel
  })()
  // A custom provider offers only the opus/sonnet/haiku aliases, so the
  // first-party default (`claude-opus-5-5`) becomes its alias (`opus`).
  const isCustomClaudeProvider =
    effectiveBackend === 'claude' &&
    !!profiles.find(p => p.name === currentProvider)?.settings_json
  const currentModel =
    backendModel && isCustomClaudeProvider
      ? toProviderAliasModel(backendModel)
      : backendModel
  const modelReasoning = currentModel
    ? getMagicPromptModelReasoning(
        reasoningCatalog,
        effectiveBackend as CliBackend,
        currentModel,
        currentProvider,
        profiles
      )
    : undefined
  const currentReasoning = selectedConfig.effortKey
    ? currentEfforts[selectedConfig.effortKey]
    : null
  const selectedReasoning = modelReasoning
    ? modelReasoning.levels.some(level => level.value === currentReasoning)
      ? currentReasoning
      : modelReasoning.default
    : null
  const currentModelIsCodex = currentModel ? isCodexModel(currentModel) : false
  const currentModelIsOpenCode = currentModel
    ? currentModel.startsWith('opencode/')
    : false
  const currentModelIsCursor = currentModel
    ? isCursorModel(currentModel)
    : false
  const currentModelIsCommandCode = currentModel
    ? isCommandCodeModel(currentModel)
    : false
  const currentModelIsPi = currentModel ? isPiModel(currentModel) : false
  const currentModelIsGrok = currentModel ? isGrokModel(currentModel) : false
  const currentModelIsKimi = currentModel ? isKimiModel(currentModel) : false
  const currentModelIsAntigravity = currentModel
    ? isAntigravityCliModel(currentModel)
    : false
  const currentModelIsMuse = currentModel ? isMuseModel(currentModel) : false

  const filteredClaudeOptions = useMemo(() => {
    if (
      !currentProvider ||
      currentModelIsCodex ||
      currentModelIsOpenCode ||
      currentModelIsCursor ||
      currentModelIsCommandCode ||
      currentModelIsPi ||
      currentModelIsGrok ||
      currentModelIsKimi ||
      currentModelIsAntigravity ||
      currentModelIsMuse
    ) {
      return claudeModelOptions
    }
    const profile = profiles.find(p => p.name === currentProvider)
    if (!profile?.settings_json) return claudeModelOptions
    return getProviderAliasModelOptions(profile.settings_json) as {
      value: MagicPromptModel
      label: string
    }[]
  }, [
    claudeModelOptions,
    currentProvider,
    currentModelIsCodex,
    currentModelIsCursor,
    currentModelIsCommandCode,
    currentModelIsOpenCode,
    currentModelIsPi,
    currentModelIsGrok,
    currentModelIsKimi,
    currentModelIsAntigravity,
    currentModelIsMuse,
    profiles,
  ])

  const getReviewModelOptions = useCallback(
    (backend: string) => {
      if (backend === 'claude') return filteredClaudeOptions
      if (backend === 'codex') return codexModelOptions
      if (backend === 'cursor') return cursorModelOptions
      if (backend === 'commandcode') return commandCodeModelOptions
      if (backend === 'pi') return piModelOptions
      if (backend === 'grok') return grokModelOptions
      if (backend === 'kimi') return kimiModelOptions
      if (backend === 'antigravity') return antigravityModelOptions
      if (backend === 'muse') return museModelOptions
      return opencodeModelOptions
    },
    [
      antigravityModelOptions,
      museModelOptions,
      codexModelOptions,
      commandCodeModelOptions,
      cursorModelOptions,
      filteredClaudeOptions,
      grokModelOptions,
      kimiModelOptions,
      opencodeModelOptions,
      piModelOptions,
    ]
  )

  const getReviewReasoning = useCallback(
    (config: Pick<MagicCodeReviewConfig, 'backend' | 'model'>) =>
      getMagicPromptModelReasoning(
        reasoningCatalog,
        config.backend as CliBackend,
        config.model,
        config.backend === 'claude' ? currentProvider : null,
        profiles
      ),
    [reasoningCatalog, currentProvider, profiles]
  )

  const codeReviewConfigs = useMemo(
    () =>
      resolveCodeReviewConfigs({
        configured: magicSource?.magic_code_review_configs,
        fallbackBackend: effectiveBackend,
        fallbackModel: currentModels.code_review_model,
      }),
    [
      currentModels.code_review_model,
      effectiveBackend,
      magicSource?.magic_code_review_configs,
    ]
  )
  const showProviderControl =
    currentProvider !== undefined &&
    profiles.length > 0 &&
    (selectedKey === 'code_review'
      ? codeReviewConfigs.some(config => config.backend === 'claude')
      : effectiveBackend === 'claude')
  const hasPromptConfigControls =
    selectedKey !== 'code_review' &&
    (currentBackend !== undefined ||
      showProviderControl ||
      Boolean(currentModel) ||
      Boolean(selectedConfig.effortKey) ||
      Boolean(currentMode))

  const saveCodeReviewConfigs = useCallback(
    (configs: MagicCodeReviewConfig[]) => {
      if (!preferences || configs.length === 0) return
      const first = configs[0]
      if (!first) return
      writeMagic({
        magic_code_review_configs: configs,
        magic_prompt_backends: {
          ...currentBackends,
          code_review_backend: first.backend,
        },
        magic_prompt_models: {
          ...currentModels,
          code_review_model: first.model,
        },
        magic_prompt_efforts: {
          ...currentEfforts,
          code_review_effort: first.reasoning_effort ?? null,
        },
      })
    },
    [preferences, writeMagic, currentBackends, currentModels, currentEfforts]
  )

  const updateCodeReviewConfig = useCallback(
    (index: number, config: MagicCodeReviewConfig) => {
      const duplicate = codeReviewConfigs.some(
        (item, itemIndex) =>
          itemIndex !== index &&
          codeReviewConfigKey(item) === codeReviewConfigKey(config)
      )
      if (duplicate) return
      saveCodeReviewConfigs(
        codeReviewConfigs.map((item, itemIndex) =>
          itemIndex === index ? config : item
        )
      )
    },
    [codeReviewConfigs, saveCodeReviewConfigs]
  )

  const addCodeReviewConfig = useCallback(() => {
    if (codeReviewConfigs.length >= 5) return
    const representedBackends = new Set(
      codeReviewConfigs.map(config => config.backend)
    )
    const orderedBackends = [
      ...magicPromptBackends.filter(
        backend => !representedBackends.has(backend)
      ),
      ...magicPromptBackends.filter(backend =>
        representedBackends.has(backend)
      ),
    ]
    for (const backend of orderedBackends) {
      const model = getReviewModelOptions(backend).find(
        option =>
          !codeReviewConfigs.some(
            config =>
              codeReviewConfigKey(config) ===
              codeReviewConfigKey({ backend, model: option.value })
          )
      )?.value
      if (model) {
        saveCodeReviewConfigs([
          ...codeReviewConfigs,
          {
            backend,
            model,
            reasoning_effort:
              getReviewReasoning({ backend, model })?.default ?? null,
            fix_mode: DEFAULT_MAGIC_PROMPT_MODES.code_review_fix_mode,
          },
        ])
        return
      }
    }
  }, [
    codeReviewConfigs,
    getReviewModelOptions,
    getReviewReasoning,
    magicPromptBackends,
    saveCodeReviewConfigs,
  ])

  const isPromptCustomized = (key: keyof MagicPrompts) =>
    isProject ? Boolean(sources?.prompts?.[key]) : currentPrompts[key] !== null
  const isModified = isProject
    ? sources?.prompts?.[selectedKey] === 'project'
    : currentPrompts[selectedKey] !== null
  const reviewConfigsOverridden = sources?.review_configs?.['*'] === 'project'

  const handleReviewOverrideChange = useCallback(
    (override: boolean) => {
      if (override) {
        projectWrites.setReviewConfigs(codeReviewConfigs)
        return
      }
      projectWrites.setReviewConfigs(null)
      const keys = [
        ['backends', 'code_review_backend'],
        ['models', 'code_review_model'],
        ['efforts', 'code_review_effort'],
      ] as const
      for (const [group, key] of keys) {
        if (sources?.[group]?.[key] === 'project') {
          projectWrites.resetValue(group, key)
        }
      }
    },
    [codeReviewConfigs, projectWrites, sources]
  )

  const commandRunner = useMemo(
    () => ({
      backends: magicPromptBackends,
      getModelOptions: getReviewModelOptions,
      getReasoning: (config: { backend: string; model: string }) =>
        getReviewReasoning({
          backend: config.backend,
          model: config.model as MagicPromptModel,
        }),
    }),
    [magicPromptBackends, getReviewModelOptions, getReviewReasoning]
  )

  /** Project mode: hint + reset under a setting row. */
  const renderOverrideHint = (
    group: MagicGroup,
    key: string | undefined,
    label: string,
    fallback?: string | null,
    format: (value: string) => string = value => value
  ) => {
    if (!isProject || !key) return null
    const globalValue = globalMagicValue(preferences, group, key) || fallback
    return (
      <MagicOverrideHint
        inset
        label={label}
        source={sources?.[group]?.[key]}
        globalValue={globalValue ? format(globalValue) : null}
        onReset={() => projectWrites.resetValue(group, key)}
      />
    )
  }

  // Sync local value when selection changes or external value updates
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setLocalValue(currentValue)
  }, [currentValue, selectedKey])

  // Cleanup timeout on unmount
  useEffect(() => {
    return () => {
      if (saveTimeoutRef.current) {
        clearTimeout(saveTimeoutRef.current)
      }
      if (highlightTimeoutRef.current) {
        clearTimeout(highlightTimeoutRef.current)
      }
    }
  }, [])

  // react-doctor-disable-next-line react-doctor/no-derived-state-effect -- scrolls to a search target and shows a highlight that a timer clears
  useEffect(() => {
    if (
      !searchTargetPromptKey ||
      !PROMPT_CONFIG_KEYS.has(searchTargetPromptKey)
    ) {
      return
    }

    setSelectedKey(searchTargetPromptKey)
    // react-doctor-disable-next-line react-doctor/no-derived-state -- transient highlight that a timer clears; not derivable from searchTargetPromptKey alone
    setHighlightedKey(searchTargetPromptKey)

    const targetElement = document.getElementById(
      getMagicPromptItemId(searchTargetPromptKey)
    )
    targetElement?.scrollIntoView({ behavior: 'smooth', block: 'center' })

    if (highlightTimeoutRef.current) {
      clearTimeout(highlightTimeoutRef.current)
    }
    highlightTimeoutRef.current = setTimeout(() => {
      setHighlightedKey(current =>
        current === searchTargetPromptKey ? null : current
      )
      highlightTimeoutRef.current = null
    }, MAGIC_PROMPT_HIGHLIGHT_DURATION_MS)
  }, [searchTargetPromptKey])

  const handleChange = useCallback(
    (newValue: string) => {
      setLocalValue(newValue)

      // Clear existing timeout
      if (saveTimeoutRef.current) {
        clearTimeout(saveTimeoutRef.current)
      }

      // Set new timeout for debounced save
      saveTimeoutRef.current = setTimeout(() => {
        if (!preferences) return
        // Save null if matches default (auto-updates on new versions), otherwise save the value
        const valueToSave =
          !isProject && newValue === selectedConfig.defaultValue
            ? null
            : newValue
        writeMagic({
          magic_prompts: {
            ...currentPrompts,
            [selectedKey]: valueToSave,
          },
        })
      }, 500)
    },
    [
      preferences,
      writeMagic,
      currentPrompts,
      selectedKey,
      selectedConfig.defaultValue,
    ]
  )

  const handleBlur = useCallback(() => {
    if (saveTimeoutRef.current) {
      clearTimeout(saveTimeoutRef.current)
      saveTimeoutRef.current = null
    }
    if (localValue !== currentValue && preferences) {
      const valueToSave =
        !isProject && localValue === selectedConfig.defaultValue
          ? null
          : localValue
      writeMagic({
        magic_prompts: {
          ...currentPrompts,
          [selectedKey]: valueToSave,
        },
      })
    }
  }, [
    localValue,
    currentValue,
    preferences,
    writeMagic,
    currentPrompts,
    selectedKey,
    selectedConfig.defaultValue,
  ])

  const handleReset = useCallback(() => {
    if (!preferences) return
    writeMagic({
      magic_prompts: {
        ...currentPrompts,
        [selectedKey]: null,
      },
    })
  }, [preferences, writeMagic, currentPrompts, selectedKey])

  const handleModelChange = useCallback(
    (model: MagicPromptModel) => {
      if (!preferences || !selectedConfig.modelKey) return
      const reasoning = getMagicPromptModelReasoning(
        reasoningCatalog,
        effectiveBackend as CliBackend,
        model,
        currentProvider,
        profiles
      )
      writeMagic({
        magic_prompt_models: {
          ...currentModels,
          [selectedConfig.modelKey]: model,
        },
        ...(selectedConfig.effortKey
          ? {
              magic_prompt_efforts: {
                ...currentEfforts,
                [selectedConfig.effortKey]: reasoning?.default ?? null,
              },
            }
          : {}),
      })
    },
    [
      preferences,
      selectedConfig.modelKey,
      selectedConfig.effortKey,
      reasoningCatalog,
      effectiveBackend,
      writeMagic,
      currentModels,
      currentEfforts,
      currentProvider,
      profiles,
    ]
  )

  const handleReasoningChange = useCallback(
    (reasoning: string) => {
      if (!preferences || !selectedConfig.effortKey) return
      writeMagic({
        magic_prompt_efforts: {
          ...currentEfforts,
          [selectedConfig.effortKey]: reasoning,
        },
      })
    },
    [preferences, selectedConfig.effortKey, writeMagic, currentEfforts]
  )

  const handleProviderChange = useCallback(
    (provider: string) => {
      if (!preferences || !selectedConfig.providerKey) return
      const selectedProvider = provider === 'anthropic' ? null : provider
      const reasoning = currentModel
        ? getMagicPromptModelReasoning(
            reasoningCatalog,
            effectiveBackend as CliBackend,
            currentModel,
            selectedProvider,
            profiles
          )
        : undefined
      const reviewConfigs =
        selectedKey === 'code_review'
          ? codeReviewConfigs.map(config => ({
              ...config,
              reasoning_effort:
                getMagicPromptModelReasoning(
                  reasoningCatalog,
                  config.backend as CliBackend,
                  config.model,
                  config.backend === 'claude' ? selectedProvider : null,
                  profiles
                )?.default ?? null,
            }))
          : undefined
      writeMagic({
        magic_prompt_providers: {
          ...currentProviders,
          [selectedConfig.providerKey]: selectedProvider,
        },
        ...(selectedConfig.effortKey
          ? {
              magic_prompt_efforts: {
                ...currentEfforts,
                [selectedConfig.effortKey]: reasoning?.default ?? null,
              },
            }
          : {}),
        ...(reviewConfigs ? { magic_code_review_configs: reviewConfigs } : {}),
      })
    },
    [
      preferences,
      writeMagic,
      currentProviders,
      currentEfforts,
      currentModel,
      reasoningCatalog,
      effectiveBackend,
      profiles,
      selectedKey,
      codeReviewConfigs,
      selectedConfig.providerKey,
      selectedConfig.effortKey,
    ]
  )

  const handleBackendChange = useCallback(
    (backend: string) => {
      if (!preferences || !selectedConfig.backendKey) return
      // Pick a sensible default model for the new backend
      let defaultModel: MagicPromptModel | undefined
      if (selectedConfig.modelKey) {
        if (backend === 'claude') {
          defaultModel = selectedConfig.defaultModel ?? 'sonnet'
        } else if (backend === 'codex') {
          defaultModel = codexModelOptions[0]?.value
        } else if (backend === 'opencode') {
          defaultModel = opencodeModelOptions[0]?.value
        } else if (backend === 'cursor') {
          defaultModel = cursorModelOptions[0]?.value
        } else if (backend === 'pi') {
          defaultModel = piModelOptions[0]?.value
        } else if (backend === 'commandcode') {
          defaultModel = commandCodeModelOptions[0]?.value
        } else if (backend === 'grok') {
          defaultModel = grokModelOptions[0]?.value
        } else if (backend === 'kimi') {
          defaultModel = kimiModelOptions[0]?.value
        } else if (backend === 'antigravity') {
          defaultModel = antigravityModelOptions[0]?.value
        } else if (backend === 'muse') {
          defaultModel = museModelOptions[0]?.value
        }
      }
      const reasoning = defaultModel
        ? getMagicPromptModelReasoning(
            reasoningCatalog,
            backend as CliBackend,
            defaultModel,
            backend === 'claude' ? currentProvider : null,
            profiles
          )
        : undefined
      writeMagic({
        magic_prompt_backends: {
          ...currentBackends,
          [selectedConfig.backendKey]: backend,
        },
        ...(defaultModel && selectedConfig.modelKey
          ? {
              magic_prompt_models: {
                ...currentModels,
                [selectedConfig.modelKey]: defaultModel,
              },
            }
          : {}),
        ...(selectedConfig.effortKey
          ? {
              magic_prompt_efforts: {
                ...currentEfforts,
                [selectedConfig.effortKey]: reasoning?.default ?? null,
              },
            }
          : {}),
      })
    },
    [
      preferences,
      writeMagic,
      currentBackends,
      currentModels,
      currentEfforts,
      reasoningCatalog,
      currentProvider,
      profiles,
      selectedConfig.backendKey,
      selectedConfig.modelKey,
      selectedConfig.effortKey,
      selectedConfig.defaultModel,
      cursorModelOptions,
      codexModelOptions,
      piModelOptions,
      commandCodeModelOptions,
      grokModelOptions,
      kimiModelOptions,
      antigravityModelOptions,
      museModelOptions,
      opencodeModelOptions,
    ]
  )

  const handleModeChange = useCallback(
    (mode: MagicPromptExecutionMode) => {
      if (!preferences || !selectedConfig.modeKey) return
      writeMagic({
        magic_prompt_modes: {
          ...currentModes,
          [selectedConfig.modeKey]: mode,
        },
      })
    },
    [preferences, writeMagic, currentModes, selectedConfig.modeKey]
  )

  const getBulkModelOptions = (
    backend: CliBackend,
    provider: string | null
  ): { value: string; label: string }[] => {
    if (backend !== 'claude') return getReviewModelOptions(backend)
    const settingsJson = provider
      ? profiles.find(p => p.name === provider)?.settings_json
      : undefined
    return settingsJson
      ? getProviderAliasModelOptions(settingsJson)
      : claudeModelOptions
  }

  const selectBulkModel = (
    backend: CliBackend,
    model: string,
    provider: string | null
  ) => {
    const { baseModel, isFast } = getCatalogModelFastInfo(
      modelCatalog,
      backend,
      model
    )
    const label =
      getBulkModelOptions(backend, provider).find(
        option => option.value === baseModel
      )?.label ?? baseModel
    setBulkSelection({
      backend,
      model: model as MagicPromptModel,
      label: isFast ? `${label} Fast` : label,
    })
  }

  const handleBulkModelChange = (backend: CliBackend, model: string) => {
    const provider = backend === 'claude' ? bulkProvider : null
    setBulkProvider(provider)
    selectBulkModel(backend, model, provider)
  }

  const handleBulkProviderChange = (value: string) => {
    const provider = value === '__anthropic__' ? null : value
    setBulkProvider(provider)
    // Provider model lists differ (a custom provider only maps the
    // opus/sonnet/haiku aliases), so start from a model it supports.
    selectBulkModel(
      'claude',
      provider ? 'sonnet' : (claudeModelOptions[0]?.value ?? 'sonnet'),
      provider
    )
  }

  const handleApplyToAll = useCallback(() => {
    if (!preferences || !bulkSelection) return
    const { backend, model } = bulkSelection
    if (backend === 'devin' || !magicPromptBackends.includes(backend)) return
    const models = { ...currentModels }
    const backends = { ...currentBackends }
    const modes = { ...currentModes, code_review_fix_mode: bulkMode }
    const providers = { ...DEFAULT_MAGIC_PROMPT_PROVIDERS }
    const provider = backend === 'claude' ? bulkProvider : null
    for (const config of BULK_PROMPTS) {
      if (config.modelKey) models[config.modelKey] = model
      if (config.backendKey) backends[config.backendKey] = backend
      if (config.modeKey) modes[config.modeKey] = bulkMode
      if (config.providerKey) providers[config.providerKey] = provider
    }
    writeMagic({
      magic_prompt_models: models,
      magic_code_review_configs: [
        {
          ...makeCodeReviewConfig(reasoningCatalog, backend, model),
          fix_mode: bulkMode,
        },
      ],
      magic_prompt_providers: providers,
      magic_prompt_backends: backends,
      magic_prompt_modes: modes,
      magic_prompt_efforts: getBulkReasoningEfforts(
        reasoningCatalog,
        backend,
        models
      ),
    })
  }, [
    preferences,
    bulkSelection,
    bulkProvider,
    bulkMode,
    magicPromptBackends,
    currentModels,
    currentBackends,
    currentModes,
    writeMagic,
    reasoningCatalog,
  ])

  // Flush pending save when switching prompts
  const prevSelectedKeyRef = useRef(selectedKey)
  useEffect(() => {
    if (prevSelectedKeyRef.current !== selectedKey) {
      if (saveTimeoutRef.current) {
        clearTimeout(saveTimeoutRef.current)
        saveTimeoutRef.current = null
      }
      // Save pending changes for previous prompt
      const prevKey = prevSelectedKeyRef.current
      const prevConfig = PROMPT_CONFIGS.find(c => c.key === prevKey)
      if (prevConfig && preferences) {
        const prevValue = currentPrompts[prevKey] ?? prevConfig.defaultValue
        if (localValue !== prevValue) {
          const valueToSave =
            !isProject && localValue === prevConfig.defaultValue
              ? null
              : localValue
          writeMagic({
            magic_prompts: {
              ...currentPrompts,
              [prevKey]: valueToSave,
            },
          })
        }
      }
      prevSelectedKeyRef.current = selectedKey
    }
  }, [selectedKey]) // eslint-disable-line react-hooks/exhaustive-deps

  if (isProject && !effectiveMagic) {
    return (
      <p className="text-sm text-muted-foreground">
        {isEffectiveMagicLoading
          ? 'Loading magic prompts…'
          : 'This Jean server cannot store project magic prompts. Update Jean on the server to use them.'}
      </p>
    )
  }

  return (
    <div className="flex flex-col min-h-0 flex-1">
      {isProject && (
        <p className="mb-4 shrink-0 text-xs text-muted-foreground">
          Changes here apply to this project only and are saved on this machine.
          Prompt text can also come from the repository&apos;s jean.json.
        </p>
      )}
      {!isProject && (
        <div
          data-testid="magic-prompts-bulk-controls"
          className="mb-4 flex shrink-0 flex-wrap items-center gap-2 rounded-xl border border-border/70 bg-card px-5 py-4"
        >
          <span className="text-xs text-muted-foreground">All prompts:</span>
          <PickerPopover
            open={bulkModelPopoverOpen}
            onOpenChange={setBulkModelPopoverOpen}
            title="Model for all prompts"
            description="Search and select the backend and model for all prompts."
            trigger={
              <Button
                variant="outline"
                size="sm"
                role="combobox"
                aria-label="Model for all prompts"
                disabled={installedBackends.length === 0}
                aria-expanded={bulkModelPopoverOpen}
                className="h-7 text-xs"
              >
                {bulkSelection ? (
                  <>
                    {getBackendPlainLabel(bulkSelection.backend)}
                    {bulkSelection.backend === 'claude' && bulkProvider
                      ? ` (${bulkProvider})`
                      : ''}{' '}
                    · {bulkSelection.label}
                  </>
                ) : (
                  'Select model'
                )}
                <ChevronsUpDown className="size-3.5" />
              </Button>
            }
            align="start"
            className="w-[min(36rem,calc(100vw-2rem))] p-0"
          >
            <BackendModelPickerContent
              open={bulkModelPopoverOpen}
              selectedBackend={
                bulkSelection?.backend ?? installedBackends[0] ?? 'claude'
              }
              selectedModel={bulkSelection?.model ?? ''}
              selectedProvider={bulkProvider}
              installedBackends={installedBackends}
              customCliProfiles={profiles}
              onProviderChange={
                profiles.length > 0 ? handleBulkProviderChange : undefined
              }
              onModelChange={model =>
                handleBulkModelChange(
                  bulkSelection?.backend ?? installedBackends[0] ?? 'claude',
                  model
                )
              }
              onBackendModelChange={handleBulkModelChange}
              onRequestClose={() => setBulkModelPopoverOpen(false)}
              commandListClassName="max-md:max-h-none max-md:min-h-0 max-md:flex-1"
            />
          </PickerPopover>
          <Select
            value={bulkMode}
            onValueChange={value =>
              setBulkMode(value as MagicPromptExecutionMode)
            }
          >
            <SelectTrigger
              aria-label="Mode for all prompts"
              size="sm"
              className="h-7 w-24 text-xs"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="plan">Plan</SelectItem>
              <SelectItem value="yolo">Full access</SelectItem>
            </SelectContent>
          </Select>
          <Button
            size="sm"
            className="h-7 text-xs"
            disabled={!bulkSelection}
            onClick={handleApplyToAll}
          >
            Apply to all prompts
          </Button>
        </div>
      )}

      {/* Master-detail layout */}
      <div className="flex flex-1 min-h-0 min-w-0 flex-col divide-y divide-border/70 overflow-hidden rounded-xl border border-border/70 bg-card md:flex-row md:divide-x md:divide-y-0">
        <div className="md:hidden shrink-0 px-5 py-4">
          <Select
            value={selectedKey}
            onValueChange={value => setSelectedKey(value as keyof MagicPrompts)}
          >
            <SelectTrigger aria-label="Magic prompt" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {PROMPT_SECTIONS.map(section => (
                <React.Fragment key={section.label}>
                  {section.configs.map(config => (
                    <SelectItem key={config.key} value={config.key}>
                      {config.label}
                    </SelectItem>
                  ))}
                </React.Fragment>
              ))}
            </SelectContent>
          </Select>
        </div>

        {/* Sidebar list */}
        <div
          data-testid="magic-prompts-sidebar"
          className="hidden w-[260px] shrink-0 overflow-y-auto px-3 py-4 md:block"
        >
          {PROMPT_SECTIONS.map((section, sectionIdx) => (
            <div key={section.label} className={sectionIdx > 0 ? 'mt-3' : ''}>
              <h4 className="text-2xs font-medium text-muted-foreground uppercase tracking-wider mb-1 px-2">
                {section.label}
              </h4>
              {section.configs.map(config => {
                const promptIsModified = isPromptCustomized(config.key)
                return (
                  <button
                    type="button"
                    key={config.key}
                    onClick={() => setSelectedKey(config.key)}
                    id={getMagicPromptItemId(config.key)}
                    data-settings-target={config.key}
                    className={cn(
                      'w-full px-2 py-1.5 rounded-md text-left text-sm transition-colors truncate ring-1 ring-transparent',
                      selectedKey === config.key
                        ? 'bg-accent text-accent-foreground'
                        : 'hover:bg-muted/50 text-foreground',
                      highlightedKey === config.key
                        ? 'ring-border bg-accent/40'
                        : ''
                    )}
                  >
                    {config.label}
                    {promptIsModified && (
                      <span className="text-muted-foreground ml-1">*</span>
                    )}
                  </button>
                )
              })}
            </div>
          ))}
        </div>

        {/* Detail panel */}
        <div className="flex-1 flex flex-col min-h-0 min-w-0 px-5 py-4">
          {/* Header */}
          <div className="mb-2 shrink-0">
            <h3 className="text-sm font-medium">{selectedConfig.label}</h3>
            <p className="text-xs text-muted-foreground mt-0.5">
              {selectedConfig.description}
            </p>
            {isProject && (
              <MagicOverrideHint
                className="mt-1"
                label="prompt"
                source={sources?.prompts?.[selectedKey]}
                onReset={handleReset}
              />
            )}
          </div>

          {/* Backend / Model / Provider / Reset row */}
          <div
            data-testid={
              hasPromptConfigControls ? 'magic-prompt-config' : undefined
            }
            className={cn(
              'mb-2 shrink-0',
              hasPromptConfigControls
                ? 'flex w-full flex-col gap-2'
                : 'flex flex-wrap items-center gap-2'
            )}
          >
            {selectedKey === 'code_review' && isProject && (
              <label className="flex items-center gap-2 text-xs">
                <Switch
                  aria-label="Override reviewers for this project"
                  checked={reviewConfigsOverridden}
                  onCheckedChange={handleReviewOverrideChange}
                />
                {reviewConfigsOverridden
                  ? 'Reviewers overridden for this project'
                  : 'Override reviewers for this project (uses global reviewers)'}
              </label>
            )}
            {selectedKey === 'code_review' && (
              <fieldset
                disabled={isProject && !reviewConfigsOverridden}
                className="m-0 flex w-full min-w-0 flex-col gap-2 border-0 p-0 disabled:opacity-60"
              >
                {codeReviewConfigs.map((config, index) => {
                  const reasoning = getReviewReasoning(config)
                  const selectedReviewReasoning = reasoning
                    ? reasoning.levels.some(
                        level => level.value === config.reasoning_effort
                      )
                      ? config.reasoning_effort
                      : reasoning.default
                    : null
                  return (
                    <div
                      data-testid={`magic-code-review-config-${index}`}
                      key={codeReviewConfigKey(config)}
                      className="flex flex-col gap-2"
                    >
                      <div className="flex h-7 items-center justify-between">
                        <span className="text-xs font-medium">
                          Review {index + 1}
                        </span>
                        {codeReviewConfigs.length > 1 && (
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`Remove review ${index + 1}`}
                            onClick={() =>
                              saveCodeReviewConfigs(
                                codeReviewConfigs.filter(
                                  (_, itemIndex) => itemIndex !== index
                                )
                              )
                            }
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        )}
                      </div>
                      <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2">
                        <span className="text-xs text-muted-foreground">
                          Backend
                        </span>
                        <Select
                          value={config.backend}
                          onValueChange={backend => {
                            const model = getReviewModelOptions(backend).find(
                              option =>
                                !codeReviewConfigs.some(
                                  (item, itemIndex) =>
                                    itemIndex !== index &&
                                    codeReviewConfigKey(item) ===
                                      codeReviewConfigKey({
                                        backend,
                                        model: option.value,
                                      })
                                )
                            )?.value
                            if (model) {
                              updateCodeReviewConfig(index, {
                                backend,
                                model,
                                reasoning_effort:
                                  getReviewReasoning({ backend, model })
                                    ?.default ?? null,
                                fix_mode:
                                  config.fix_mode ??
                                  DEFAULT_MAGIC_PROMPT_MODES.code_review_fix_mode,
                              })
                            }
                          }}
                        >
                          <SelectTrigger
                            aria-label={`Review ${index + 1} backend`}
                            size="sm"
                            className="w-full text-xs"
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {magicPromptBackends.map(backend => (
                              <SelectItem key={backend} value={backend}>
                                <BackendLabel backend={backend} />
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                      <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2">
                        <span className="text-xs text-muted-foreground">
                          Model
                        </span>
                        <Select
                          value={config.model}
                          onValueChange={model =>
                            updateCodeReviewConfig(index, {
                              ...config,
                              model: model as MagicPromptModel,
                              reasoning_effort:
                                getReviewReasoning({
                                  backend: config.backend,
                                  model: model as MagicPromptModel,
                                })?.default ?? null,
                            })
                          }
                        >
                          <SelectTrigger
                            aria-label={`Review ${index + 1} model`}
                            size="sm"
                            className="w-full min-w-0 text-xs"
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {getReviewModelOptions(config.backend).map(
                              option => {
                                const duplicate = codeReviewConfigs.some(
                                  (item, itemIndex) =>
                                    itemIndex !== index &&
                                    codeReviewConfigKey(item) ===
                                      codeReviewConfigKey({
                                        backend: config.backend,
                                        model: option.value,
                                      })
                                )
                                return (
                                  <SelectItem
                                    key={option.value}
                                    value={option.value}
                                    disabled={duplicate}
                                  >
                                    {option.label}
                                  </SelectItem>
                                )
                              }
                            )}
                          </SelectContent>
                        </Select>
                      </div>
                      <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2">
                        <span className="text-xs text-muted-foreground">
                          Reasoning
                        </span>
                        <Select
                          value={selectedReviewReasoning ?? undefined}
                          onValueChange={reasoningEffort =>
                            updateCodeReviewConfig(index, {
                              ...config,
                              reasoning_effort: reasoningEffort,
                            })
                          }
                          disabled={!reasoning}
                        >
                          <SelectTrigger
                            aria-label={`Review ${index + 1} reasoning`}
                            size="sm"
                            className="w-full min-w-0 text-xs"
                          >
                            <SelectValue placeholder="Not supported" />
                          </SelectTrigger>
                          <SelectContent>
                            {reasoning?.levels.map(level => (
                              <SelectItem key={level.value} value={level.value}>
                                {level.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                      <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2">
                        <span className="text-xs text-muted-foreground">
                          Mode
                        </span>
                        <Select
                          value={
                            config.fix_mode ??
                            DEFAULT_MAGIC_PROMPT_MODES.code_review_fix_mode
                          }
                          onValueChange={mode =>
                            updateCodeReviewConfig(index, {
                              ...config,
                              fix_mode: mode as MagicPromptExecutionMode,
                            })
                          }
                        >
                          <SelectTrigger
                            aria-label={`Review ${index + 1} mode`}
                            size="sm"
                            className="w-full min-w-0 text-xs"
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="plan">Plan</SelectItem>
                            <SelectItem value="yolo">Full access</SelectItem>
                          </SelectContent>
                        </Select>
                      </div>
                    </div>
                  )
                })}
                <Button
                  variant="outline"
                  size="sm"
                  className="w-fit"
                  onClick={addCodeReviewConfig}
                  disabled={codeReviewConfigs.length >= 5}
                >
                  <Plus className="size-3.5" />
                  Add review
                </Button>
              </fieldset>
            )}
            {selectedKey !== 'code_review' && currentBackend !== undefined && (
              <div
                data-testid="magic-prompt-backend-control"
                className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2"
              >
                <span className="text-xs text-muted-foreground">Backend</span>
                <Select
                  value={effectiveBackend}
                  onValueChange={handleBackendChange}
                >
                  <SelectTrigger
                    aria-label="Backend"
                    size="sm"
                    className="w-full min-w-0 text-xs"
                    hideIcon={magicPromptBackends.length <= 1}
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {magicPromptBackends.includes('claude') && (
                      <SelectItem value="claude">Claude</SelectItem>
                    )}
                    {magicPromptBackends.includes('codex') && (
                      <SelectItem value="codex">Codex</SelectItem>
                    )}
                    {magicPromptBackends.includes('opencode') && (
                      <SelectItem value="opencode">OpenCode</SelectItem>
                    )}
                    {magicPromptBackends.includes('cursor') && (
                      <SelectItem value="cursor">
                        <BackendLabel backend="cursor" />
                      </SelectItem>
                    )}
                    {magicPromptBackends.includes('pi') && (
                      <SelectItem
                        value="pi"
                        aria-label={getBackendPlainLabel('pi')}
                      >
                        <BackendLabel backend="pi" />
                      </SelectItem>
                    )}
                    {magicPromptBackends.includes('commandcode') && (
                      <SelectItem
                        value="commandcode"
                        aria-label={getBackendPlainLabel('commandcode')}
                      >
                        <BackendLabel backend="commandcode" />
                      </SelectItem>
                    )}
                    {magicPromptBackends.includes('grok') && (
                      <SelectItem
                        value="grok"
                        aria-label={getBackendPlainLabel('grok')}
                      >
                        <BackendLabel backend="grok" />
                      </SelectItem>
                    )}
                    {magicPromptBackends.includes('kimi') && (
                      <SelectItem
                        value="kimi"
                        aria-label={getBackendPlainLabel('kimi')}
                      >
                        <BackendLabel backend="kimi" />
                      </SelectItem>
                    )}
                    {magicPromptBackends.includes('antigravity') && (
                      <SelectItem
                        value="antigravity"
                        aria-label={getBackendPlainLabel('antigravity')}
                      >
                        <BackendLabel backend="antigravity" />
                      </SelectItem>
                    )}
                    {installedBackends.includes('muse') && (
                      <SelectItem
                        value="muse"
                        aria-label={getBackendPlainLabel('muse')}
                      >
                        <BackendLabel backend="muse" />
                      </SelectItem>
                    )}
                  </SelectContent>
                </Select>
              </div>
            )}
            {selectedKey !== 'code_review' &&
              currentBackend !== undefined &&
              renderOverrideHint(
                'backends',
                selectedConfig.backendKey,
                'backend',
                preferences?.default_backend ?? 'claude',
                value => getBackendPlainLabel(value as CliBackend)
              )}
            {showProviderControl && (
              <div
                data-testid="magic-prompt-provider-control"
                className="grid w-full grid-cols-[72px_minmax(0,1fr)] items-center gap-2"
              >
                <span className="text-xs text-muted-foreground">Provider</span>
                <Select
                  value={currentProvider ?? 'anthropic'}
                  onValueChange={handleProviderChange}
                >
                  <SelectTrigger
                    aria-label="Provider"
                    size="sm"
                    className="w-full min-w-0 text-xs"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="anthropic">Anthropic</SelectItem>
                    {profiles.map(p => (
                      <SelectItem key={p.name} value={p.name}>
                        {p.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
            {showProviderControl &&
              renderOverrideHint(
                'providers',
                selectedConfig.providerKey,
                'provider',
                'Anthropic'
              )}
            {selectedKey !== 'code_review' && currentModel && (
              <div
                data-testid="magic-prompt-model-control"
                className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2"
              >
                <span className="text-xs text-muted-foreground">Model</span>
                <PickerPopover
                  open={modelPopoverOpen}
                  onOpenChange={setModelPopoverOpen}
                  title="Select Model"
                  description="Search and select the model for this prompt."
                  trigger={
                    <Button
                      variant="outline"
                      role="combobox"
                      aria-label="Model"
                      aria-expanded={modelPopoverOpen}
                      className="h-8 w-full min-w-0 justify-between text-xs font-normal"
                    >
                      <span className="truncate">
                        {(() => {
                          const allOptions = [
                            ...filteredClaudeOptions,
                            ...codexModelOptions,
                            ...opencodeModelOptions,
                            ...cursorModelOptions,
                            ...commandCodeModelOptions,
                            ...piModelOptions,
                            ...grokModelOptions,
                            ...kimiModelOptions,
                            ...antigravityModelOptions,
                            ...museModelOptions,
                          ]
                          return (
                            allOptions.find(o => o.value === currentModel)
                              ?.label ??
                            (currentModel.startsWith('opencode/')
                              ? formatOpenCodeLabel(currentModel)
                              : isCursorModel(currentModel)
                                ? formatCursorModelLabel(currentModel)
                                : currentModel === 'commandcode/default'
                                  ? 'CLI default (no --model)'
                                  : isPiModel(currentModel)
                                    ? currentModel.replace(/^pi\//, '')
                                    : isGrokModel(currentModel)
                                      ? currentModel.replace(/^grok\//, '')
                                      : isKimiModel(currentModel)
                                        ? currentModel.replace(/^kimi\//, '')
                                        : isAntigravityCliModel(currentModel)
                                          ? currentModel.replace(
                                              /^antigravity\//,
                                              ''
                                            )
                                          : isMuseModel(currentModel)
                                            ? currentModel.replace(
                                                /^muse\//,
                                                ''
                                              )
                                            : currentModel)
                          )
                        })()}
                      </span>
                      {(effectiveBackend === 'claude'
                        ? filteredClaudeOptions
                        : effectiveBackend === 'codex'
                          ? codexModelOptions
                          : effectiveBackend === 'cursor'
                            ? cursorModelOptions
                            : effectiveBackend === 'commandcode'
                              ? commandCodeModelOptions
                              : effectiveBackend === 'pi'
                                ? piModelOptions
                                : effectiveBackend === 'grok'
                                  ? grokModelOptions
                                  : effectiveBackend === 'kimi'
                                    ? kimiModelOptions
                                    : effectiveBackend === 'antigravity'
                                      ? antigravityModelOptions
                                      : effectiveBackend === 'muse'
                                        ? museModelOptions
                                        : opencodeModelOptions
                      ).length > 1 && (
                        <ChevronsUpDown className="h-3 w-3 shrink-0 opacity-50" />
                      )}
                    </Button>
                  }
                  align="start"
                  className="w-[var(--radix-popover-trigger-width)] p-0"
                >
                  <Command className="max-md:rounded-none max-md:[&_[data-slot=command-item]]:min-h-12 max-md:[&_[data-slot=command-item]_span]:text-sm">
                    <CommandInput
                      placeholder="Search models..."
                      className="text-xs"
                    />
                    <CommandList className="max-md:max-h-none max-md:min-h-0 max-md:flex-1">
                      <CommandEmpty>No models found.</CommandEmpty>
                      {effectiveBackend === 'claude' && (
                        <CommandGroup heading="Claude">
                          {filteredClaudeOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'codex' && (
                        <CommandGroup heading="Codex">
                          {codexModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'opencode' && (
                        <CommandGroup heading="OpenCode">
                          {opencodeModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'cursor' && (
                        <CommandGroup
                          heading={<BackendLabel backend="cursor" />}
                        >
                          {cursorModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'pi' && (
                        <CommandGroup heading={<BackendLabel backend="pi" />}>
                          {piModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'commandcode' && (
                        <CommandGroup
                          heading={<BackendLabel backend="commandcode" />}
                        >
                          {commandCodeModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'grok' && (
                        <CommandGroup heading={<BackendLabel backend="grok" />}>
                          {grokModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'kimi' && (
                        <CommandGroup heading={<BackendLabel backend="kimi" />}>
                          {kimiModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'antigravity' && (
                        <CommandGroup
                          heading={<BackendLabel backend="antigravity" />}
                        >
                          {antigravityModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                      {effectiveBackend === 'muse' && (
                        <CommandGroup heading={<BackendLabel backend="muse" />}>
                          {museModelOptions.map(opt => (
                            <CommandItem
                              key={opt.value}
                              value={`${opt.label} ${opt.value}`}
                              onSelect={() => {
                                handleModelChange(opt.value)
                                setModelPopoverOpen(false)
                              }}
                            >
                              <span className="text-xs">{opt.label}</span>
                              <Check
                                className={cn(
                                  'ml-auto h-3 w-3',
                                  currentModel === opt.value
                                    ? 'opacity-100'
                                    : 'opacity-0'
                                )}
                              />
                            </CommandItem>
                          ))}
                        </CommandGroup>
                      )}
                    </CommandList>
                  </Command>
                </PickerPopover>
              </div>
            )}
            {selectedKey !== 'code_review' &&
              currentModel &&
              renderOverrideHint(
                'models',
                selectedConfig.modelKey,
                'model',
                selectedConfig.defaultModel
              )}
            {selectedConfig.effortKey && selectedKey !== 'code_review' && (
              <div
                data-testid="magic-prompt-reasoning-control"
                className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2"
              >
                <span className="text-xs text-muted-foreground">
                  {modelReasoning?.type === 'thinking'
                    ? 'Thinking'
                    : 'Reasoning'}
                </span>
                <Select
                  value={selectedReasoning ?? undefined}
                  onValueChange={handleReasoningChange}
                  disabled={!modelReasoning}
                >
                  <SelectTrigger
                    aria-label="Reasoning level"
                    size="sm"
                    className="w-full min-w-0 text-xs"
                  >
                    <SelectValue placeholder="Not supported" />
                  </SelectTrigger>
                  <SelectContent>
                    {modelReasoning?.levels.map(level => (
                      <SelectItem key={level.value} value={level.value}>
                        {level.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
            {selectedKey !== 'code_review' &&
              renderOverrideHint(
                'efforts',
                selectedConfig.effortKey,
                'reasoning'
              )}
            {currentMode && (
              <div
                data-testid="magic-prompt-mode-control"
                className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-2"
              >
                <span className="text-xs text-muted-foreground">Mode</span>
                <Select value={currentMode} onValueChange={handleModeChange}>
                  <SelectTrigger
                    aria-label="Default mode"
                    size="sm"
                    className="w-full min-w-0 text-xs"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="plan">Plan</SelectItem>
                    <SelectItem value="yolo">Full access</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            )}
            {currentMode &&
              renderOverrideHint(
                'modes',
                selectedConfig.modeKey,
                'mode',
                selectedConfig.modeKey &&
                  DEFAULT_MAGIC_PROMPT_MODES[selectedConfig.modeKey],
                value => (value === 'yolo' ? 'Full access' : 'Plan')
              )}
            {selectedKey === 'investigate_issue' && (
              <InvestigateIssueOptions
                options={currentOptions}
                onChange={options =>
                  writeMagic({ magic_prompt_options: options })
                }
                renderHint={(key, label) =>
                  renderOverrideHint('options', key, label, 'off', value =>
                    value === 'on' ? 'On' : 'Off'
                  )
                }
              />
            )}
            {selectedKey === 'parallel_execution' && !isProject && (
              <ParallelReviewSettings />
            )}
            {selectedKey === 'commit_message' && !isProject && (
              <div className="flex flex-col gap-2">
                <label className="flex items-center gap-2 text-xs">
                  <Switch
                    checked={preferences?.commit_close_issue ?? false}
                    onCheckedChange={checked =>
                      patchPreferences.mutate({ commit_close_issue: checked })
                    }
                  />
                  Add &quot;Closes #issue&quot; when the worktree has a linked
                  GitHub issue
                </label>
              </div>
            )}
            <Button
              variant="outline"
              size="sm"
              onClick={handleReset}
              disabled={!isModified}
              className="gap-1.5 h-7"
            >
              <RotateCcw className="h-3 w-3" />
              Reset
            </Button>
          </div>

          {/* Variables (compact horizontal flow) */}
          {selectedConfig.variables.length > 0 && (
            <div className="flex flex-wrap gap-1.5 mb-2 shrink-0">
              {selectedConfig.variables.map(v => (
                <span
                  key={v.name}
                  className="inline-flex items-center gap-1 text-2xs"
                  title={v.description}
                >
                  <code className="bg-muted px-1 py-0.5 rounded font-mono">
                    {v.name}
                  </code>
                  <span className="text-muted-foreground">{v.description}</span>
                </span>
              ))}
            </div>
          )}

          {/* Textarea - fills remaining space */}
          <Textarea
            value={localValue}
            onChange={e => handleChange(e.target.value)}
            onBlur={handleBlur}
            className="flex-1 min-h-0 h-full font-mono text-base resize-none md:text-xs"
            placeholder={selectedConfig.defaultValue}
          />
        </div>
      </div>

      <div className="mt-10 shrink-0">
        <MagicCommandsSection
          runner={commandRunner}
          project={
            isProject
              ? {
                  writes: projectWrites,
                  commands: effectiveMagic?.custom_magic_commands ?? [],
                }
              : undefined
          }
        />
      </div>
    </div>
  )
}
