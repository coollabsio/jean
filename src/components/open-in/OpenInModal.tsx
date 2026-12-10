import {
  useCallback,
  useState,
  useRef,
  useEffect,
  useMemo,
  type ComponentType,
} from 'react'
import {
  Code,
  Terminal,
  Folder,
  Settings,
  Github,
  GitPullRequest,
  CircleDot,
  MessagesSquare,
  Globe,
  ShieldAlert,
  Siren,
} from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { invoke } from '@/lib/transport'
import {
  branchWebUrl,
  hostedRepoWebUrl,
  issueWebUrl,
  pullRequestWebUrl,
} from '@/lib/git-provider'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import { GitLabIcon } from '@/components/icons/GitLabIcon'
import { useUIStore } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import { useChatStore } from '@/store/chat-store'
import {
  useOpenWorktreeInFinder,
  useOpenWorktreeInTerminal,
  useOpenWorktreeInEditor,
  useOpenProjectOnGitHub,
  type GitHubRemote,
  useProjects,
  useWorktree,
  usePorts,
} from '@/services/projects'
import type { GitRepoOwner } from '@/services/git-status'
import {
  useLoadedIssueContexts,
  useLoadedPRContexts,
  useLoadedDiscussionContexts,
  useLoadedSecurityContexts,
  useLoadedAdvisoryContexts,
} from '@/services/github'
import { usePreferences } from '@/services/preferences'
import { parseServerResourceKey } from '@/lib/server-resource'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { getEditorLabel, getTerminalLabel } from '@/types/preferences'
import {
  openWorktreePr,
  useGitHubItemPanelStore,
  type GitHubItemRef,
} from '@/store/github-item-panel-store'
import { notify } from '@/lib/notifications'
import { getModifierSymbol, openExternal } from '@/lib/platform'
import { cn } from '@/lib/utils'
import { Kbd } from '@/components/ui/kbd'
import {
  canOpenInEditor,
  canOpenInFinder,
  canOpenInTerminal,
} from '@/lib/environment'
import {
  resolvePortHost,
  resolvePortUrl,
} from '@/components/browser/default-tab-url'

interface ModalOption {
  id: string
  label: string
  icon: ComponentType<{ className?: string }>
  key?: string
  metaKey?: boolean
  url?: string
  /** Opens in the issue/PR side panel instead of the browser */
  panelItem?: Pick<GitHubItemRef, 'type' | 'number' | 'ghsaId' | 'repo'>
}

export function OpenInModal() {
  const {
    openInModalOpen,
    setOpenInModalOpen,
    openPreferencesPane,
    sessionChatModalWorktreeId,
    openRemotePicker,
  } = useUIStore()
  const selectedWorktreeIdFromProjects = useProjectsStore(
    state => state.selectedWorktreeId
  )
  const activeWorktreeId = useChatStore(state => state.activeWorktreeId)
  const selectedWorktreeId =
    selectedWorktreeIdFromProjects ??
    activeWorktreeId ??
    sessionChatModalWorktreeId
  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const { data: projects } = useProjects()
  const contentRef = useRef<HTMLDivElement>(null)
  const hasInitializedRef = useRef(false)
  const [selectedOption, setSelectedOption] = useState<string>('editor')

  const { data: worktree } = useWorktree(selectedWorktreeId)
  const openInFinder = useOpenWorktreeInFinder()
  const openInTerminal = useOpenWorktreeInTerminal()
  const openInEditor = useOpenWorktreeInEditor()
  const openProjectOnGitHub = useOpenProjectOnGitHub()
  const ownerServerId =
    worktree?.serverId ??
    (selectedWorktreeId
      ? parseServerResourceKey(selectedWorktreeId)?.serverId
      : undefined)
  const preferenceServerId =
    ownerServerId && ownerServerId !== LOCAL_SERVER_ID
      ? ownerServerId
      : undefined
  const { data: preferences } = usePreferences(preferenceServerId)
  const activeSessionId = useChatStore(state =>
    selectedWorktreeId
      ? (state.activeSessionIds[selectedWorktreeId] ?? null)
      : null
  )
  const { data: loadedPRs } = useLoadedPRContexts(
    activeSessionId,
    selectedWorktreeId
  )
  const { data: loadedIssues } = useLoadedIssueContexts(
    activeSessionId,
    selectedWorktreeId
  )
  const { data: loadedDiscussions } = useLoadedDiscussionContexts(
    activeSessionId,
    selectedWorktreeId
  )
  const { data: loadedSecurityAlerts } = useLoadedSecurityContexts(
    activeSessionId,
    selectedWorktreeId
  )
  const { data: loadedAdvisories } = useLoadedAdvisoryContexts(
    activeSessionId,
    selectedWorktreeId
  )

  // Finder/terminal: backend host can launch apps (local desktop, WSL headless,
  // or --allow-native-open). Editor also works from the native shell against a
  // remote Jean via local Zed + ssh://.
  const canOpenEditor = canOpenInEditor()
  const canOpenTerminal = canOpenInTerminal()

  const selectedProject = useMemo(
    () => projects?.find(project => project.id === selectedProjectId),
    [projects, selectedProjectId]
  )
  const canOpenFinder = canOpenInFinder(
    worktree?.serverId ?? selectedProject?.serverId
  )

  // The owner id comes from the same object as the path, so routing picks
  // that object's Jean server even when two servers share the path.
  const target = useMemo((): {
    path: string
    owner: GitRepoOwner
  } | null => {
    if (worktree?.path) {
      return { path: worktree.path, owner: { worktreeId: worktree.id } }
    }
    if (selectedWorktreeId) {
      const path = useChatStore.getState().getWorktreePath(selectedWorktreeId)
      if (path) return { path, owner: { worktreeId: selectedWorktreeId } }
    }
    if (selectedProject) {
      return {
        path: selectedProject.path,
        owner: { projectId: selectedProject.id },
      }
    }
    return null
  }, [worktree?.path, worktree?.id, selectedWorktreeId, selectedProject])
  const targetPath = target?.path ?? null
  const targetOwner = target?.owner ?? null
  const { data: gitProviderInfo } = useProjectGitProvider(
    targetPath,
    targetOwner ?? {}
  )
  const gitProvider = gitProviderInfo?.provider ?? 'github'
  const forgeLabels = providerLabels(gitProvider)
  const forgeHost =
    gitProviderInfo?.host ??
    (gitProvider === 'gitlab' ? 'gitlab.com' : 'github.com')

  const { data: ports } = usePorts(targetPath, targetOwner)

  // Base options (Editor, Terminal, Finder, GitHub)
  const baseOptions = useMemo(() => {
    const allOptions: ModalOption[] = [
      {
        id: 'editor',
        label: getEditorLabel(preferences?.editor),
        icon: Code,
        key: 'E',
      },
      {
        id: 'terminal',
        label: getTerminalLabel(preferences?.terminal),
        icon: Terminal,
        key: 'T',
      },
      {
        id: 'finder',
        label: 'Finder',
        icon: Folder,
        key: 'F',
      },
      {
        id: 'github',
        label: forgeLabels.name,
        icon: gitProvider === 'gitlab' ? GitLabIcon : Github,
        key: 'G',
      },
      ...(worktree?.pr_url
        ? [
            {
              id: 'open-pr',
              label: `${forgeLabels.pullRequestShort} #${worktree.pr_number}`,
              icon: GitPullRequest,
              key: 'P',
            },
          ]
        : []),
    ]

    return allOptions.filter(opt => {
      if (opt.id === 'editor') return canOpenEditor
      if (opt.id === 'terminal') return canOpenTerminal
      if (opt.id === 'finder') return canOpenFinder
      return true
    })
  }, [
    preferences?.editor,
    preferences?.terminal,
    canOpenFinder,
    canOpenEditor,
    canOpenTerminal,
    worktree?.pr_url,
    worktree?.pr_number,
    forgeLabels.name,
    forgeLabels.pullRequestShort,
    gitProvider,
  ])

  const portOptions: ModalOption[] = useMemo(() => {
    if (!ports || ports.length === 0) return []
    return ports.map((p, i) => ({
      id: `port-${p.port}`,
      label: `${p.label} (${resolvePortHost(p, preferences?.browser_default_host)}:${p.port})`,
      icon: Globe,
      key: i < 9 ? String(i + 1) : undefined,
      metaKey: true,
      url: resolvePortUrl(p, preferences?.browser_default_host),
    }))
  }, [ports, preferences?.browser_default_host])

  // Context options (worktree + loaded GitHub contexts, numbered 1-9)
  const contextOptions = useMemo(() => {
    const items: ModalOption[] = []
    const seenUrls = new Set<string>()
    let keyIndex = 1

    const addOption = (option: Omit<ModalOption, 'key'>) => {
      if (option.url && seenUrls.has(option.url)) return
      if (option.url) seenUrls.add(option.url)
      items.push({
        ...option,
        key: keyIndex <= 9 ? String(keyIndex) : undefined,
      })
      keyIndex++
    }

    if (worktree?.pr_url) {
      seenUrls.add(worktree.pr_url)
    }

    if (worktree?.security_alert_url) {
      addOption({
        id: `worktree-security-${worktree.security_alert_number ?? 'current'}`,
        label: worktree.security_alert_number
          ? `Security #${worktree.security_alert_number}`
          : 'Security Alert',
        icon: ShieldAlert,
        url: worktree.security_alert_url,
        panelItem: worktree.security_alert_number
          ? { type: 'security', number: worktree.security_alert_number }
          : undefined,
      })
    }

    if (worktree?.advisory_url) {
      addOption({
        id: `worktree-advisory-${worktree.advisory_ghsa_id ?? 'current'}`,
        label: worktree.advisory_ghsa_id
          ? `Advisory ${worktree.advisory_ghsa_id}`
          : 'Security Advisory',
        icon: Siren,
        url: worktree.advisory_url,
        panelItem: worktree.advisory_ghsa_id
          ? { type: 'advisory', number: 0, ghsaId: worktree.advisory_ghsa_id }
          : undefined,
      })
    }

    if (loadedPRs) {
      for (const pr of loadedPRs) {
        addOption({
          id: `pr-${pr.number}`,
          label: `${forgeLabels.pullRequestShort} #${pr.number}`,
          icon: GitPullRequest,
          url: pullRequestWebUrl(
            hostedRepoWebUrl(forgeHost, pr.repoOwner, pr.repoName),
            pr.number,
            gitProvider
          ),
          panelItem: {
            type: 'pr',
            number: pr.number,
            repo: `${pr.repoOwner}/${pr.repoName}`,
          },
        })
      }
    }

    if (loadedIssues) {
      for (const issue of loadedIssues) {
        addOption({
          id: `issue-${issue.number}`,
          label: `Issue #${issue.number}`,
          icon: CircleDot,
          url: issueWebUrl(
            hostedRepoWebUrl(forgeHost, issue.repoOwner, issue.repoName),
            issue.number,
            gitProvider
          ),
          panelItem: {
            type: 'issue',
            number: issue.number,
            repo: `${issue.repoOwner}/${issue.repoName}`,
          },
        })
      }
    }

    if (loadedDiscussions) {
      for (const discussion of loadedDiscussions) {
        addOption({
          id: `discussion-${discussion.number}`,
          label: `Discussion #${discussion.number}`,
          icon: MessagesSquare,
          url: `${hostedRepoWebUrl(forgeHost, discussion.repoOwner, discussion.repoName)}/discussions/${discussion.number}`,
        })
      }
    }

    if (loadedSecurityAlerts) {
      for (const alert of loadedSecurityAlerts) {
        addOption({
          id: `security-${alert.number}`,
          label: `Security #${alert.number}`,
          icon: ShieldAlert,
          url: `https://github.com/${alert.repoOwner}/${alert.repoName}/security/dependabot/${alert.number}`,
          panelItem: { type: 'security', number: alert.number },
        })
      }
    }

    if (loadedAdvisories) {
      for (const advisory of loadedAdvisories) {
        addOption({
          id: `advisory-${advisory.ghsaId}`,
          label: `Advisory ${advisory.ghsaId}`,
          icon: Siren,
          url: `https://github.com/${advisory.repoOwner}/${advisory.repoName}/security/advisories/${advisory.ghsaId}`,
          panelItem: { type: 'advisory', number: 0, ghsaId: advisory.ghsaId },
        })
      }
    }

    return items
  }, [
    loadedPRs,
    loadedIssues,
    loadedDiscussions,
    forgeHost,
    forgeLabels.pullRequestShort,
    gitProvider,
    loadedSecurityAlerts,
    loadedAdvisories,
    worktree,
  ])

  useEffect(() => {
    if (!openInModalOpen) {
      hasInitializedRef.current = false
    }
  }, [openInModalOpen])

  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (open && !hasInitializedRef.current) {
        setSelectedOption(canOpenEditor ? 'editor' : 'github')
        hasInitializedRef.current = true
      }
      setOpenInModalOpen(open)
    },
    [setOpenInModalOpen, canOpenEditor]
  )

  const allOptions = useMemo(
    () => [...baseOptions, ...portOptions, ...contextOptions],
    [baseOptions, portOptions, contextOptions]
  )

  const useWideLayout = portOptions.length + contextOptions.length > 4

  const executeAction = useCallback(
    (optionId: string) => {
      // Handle port options
      const portOpt = portOptions.find(o => o.id === optionId)
      if (portOpt?.url) {
        openExternal(portOpt.url)
        setOpenInModalOpen(false)
        return
      }

      // Handle context options (PR/issue URLs)
      const contextOpt = contextOptions.find(o => o.id === optionId)
      if (contextOpt?.panelItem && targetPath && selectedWorktreeId) {
        useGitHubItemPanelStore.getState().openItem(selectedWorktreeId, {
          projectPath: targetPath,
          projectId: worktree?.project_id ?? selectedProject?.id,
          ...contextOpt.panelItem,
        })
        setOpenInModalOpen(false)
        return
      }
      if (contextOpt?.url) {
        openExternal(contextOpt.url)
        setOpenInModalOpen(false)
        return
      }

      if (!targetPath || !targetOwner) {
        notify('No project or worktree selected', undefined, { type: 'error' })
        setOpenInModalOpen(false)
        return
      }

      switch (optionId) {
        case 'editor':
          openInEditor.mutate({
            worktreePath: targetPath,
            ...targetOwner,
            editor: preferences?.editor,
          })
          break
        case 'terminal':
          openInTerminal.mutate({
            worktreePath: targetPath,
            ...targetOwner,
            terminal: preferences?.terminal,
          })
          break
        case 'finder':
          openInFinder.mutate({ worktreePath: targetPath, ...targetOwner })
          break
        case 'open-pr':
          if (worktree) openWorktreePr(worktree)
          break
        case 'github': {
          const branch = worktree?.branch
          if (!branch) {
            if (selectedProjectId) {
              openProjectOnGitHub.mutate(selectedProjectId)
            } else {
              notify('No project selected', undefined, { type: 'error' })
            }
            break
          }
          invoke<GitHubRemote[]>('get_github_remotes', {
            repoPath: targetPath,
            worktreeId: targetOwner.worktreeId,
            projectId: targetOwner.projectId,
          })
            .then(remotes => {
              if (!remotes || remotes.length <= 1) {
                const url = remotes?.[0]?.url
                if (url) {
                  openExternal(branchWebUrl(url, branch, gitProvider))
                } else {
                  invoke<string>('get_github_branch_url', {
                    repoPath: targetPath,
                    worktreeId: targetOwner.worktreeId,
                    projectId: targetOwner.projectId,
                    branch,
                  })
                    .then(branchUrl => openExternal(branchUrl))
                    .catch(() =>
                      notify(`Failed to open ${forgeLabels.name}`, undefined, {
                        type: 'error',
                      })
                    )
                }
              } else if (worktree) {
                openRemotePicker(
                  targetPath as string,
                  { worktreeId: worktree.id },
                  remoteName => {
                    const remote = remotes.find(r => r.name === remoteName)
                    if (remote)
                      openExternal(
                        branchWebUrl(remote.url, branch, gitProvider)
                      )
                  }
                )
              }
            })
            .catch(() =>
              notify('Failed to fetch remotes', undefined, { type: 'error' })
            )
          break
        }
      }

      setOpenInModalOpen(false)
    },
    [
      portOptions,
      contextOptions,
      targetPath,
      targetOwner,
      openInEditor,
      openInTerminal,
      openInFinder,
      openProjectOnGitHub,
      openRemotePicker,
      worktree,
      preferences,
      setOpenInModalOpen,
      selectedProjectId,
      selectedProject,
      selectedWorktreeId,
      gitProvider,
      forgeLabels.name,
    ]
  )

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      const key = e.key.toLowerCase()
      const allIds = allOptions.map(opt => opt.id)
      const hasMeta = e.metaKey || e.ctrlKey

      // Quick select with shortcut keys (metaKey options require Cmd/Ctrl)
      const matchedOption = allOptions.find(
        opt =>
          opt.key &&
          opt.key.toLowerCase() === key &&
          (opt.metaKey ? hasMeta : !hasMeta)
      )
      if (matchedOption) {
        e.preventDefault()
        e.stopPropagation()
        e.nativeEvent.stopImmediatePropagation()
        executeAction(matchedOption.id)
      } else if (key === 'enter') {
        e.preventDefault()
        e.stopPropagation()
        executeAction(selectedOption)
      } else if (key === 'arrowdown' || key === 'arrowup') {
        e.preventDefault()
        const currentIndex = allIds.indexOf(selectedOption)
        const newIndex =
          key === 'arrowdown'
            ? (currentIndex + 1) % allIds.length
            : (currentIndex - 1 + allIds.length) % allIds.length
        const newOptionId = allIds[newIndex]
        if (newOptionId) {
          setSelectedOption(newOptionId)
        }
      }
    },
    [executeAction, selectedOption, allOptions]
  )

  const handleOpenSettings = useCallback(() => {
    setOpenInModalOpen(false)
    openPreferencesPane('general')
  }, [setOpenInModalOpen, openPreferencesPane])

  const renderOption = (option: ModalOption) => {
    const Icon = option.icon
    const isSelected = selectedOption === option.id

    return (
      <button
        type="button"
        key={option.id}
        onClick={() => executeAction(option.id)}
        onMouseEnter={() => setSelectedOption(option.id)}
        className={cn(
          'w-full min-w-0 flex items-center justify-between px-4 py-2 text-sm transition-colors',
          'hover:bg-accent focus:outline-none',
          isSelected && 'bg-accent'
        )}
      >
        <div className="flex items-center gap-3 min-w-0">
          <Icon className="h-4 w-4 text-muted-foreground shrink-0" />
          <span className="truncate">{option.label}</span>
        </div>
        {option.key && (
          <Kbd modHint={option.metaKey} className="ml-2 shrink-0">
            {option.metaKey
              ? `${getModifierSymbol()}${option.key}`
              : option.key}
          </Kbd>
        )}
      </button>
    )
  }

  return (
    <Dialog open={openInModalOpen} onOpenChange={handleOpenChange}>
      <DialogContent
        ref={contentRef}
        tabIndex={-1}
        className={cn(
          'p-0 outline-none',
          useWideLayout ? 'sm:max-w-lg' : 'sm:max-w-xs'
        )}
        onOpenAutoFocus={e => {
          e.preventDefault()
          contentRef.current?.focus()
        }}
        onKeyDown={handleKeyDown}
      >
        <DialogHeader className="px-4 pt-5 pb-2">
          <DialogTitle className="text-sm font-medium">Open in...</DialogTitle>
        </DialogHeader>

        <div className="min-w-0 pb-2">{baseOptions.map(renderOption)}</div>

        {portOptions.length > 0 && (
          <div className="min-w-0 pb-2">
            <div className="px-4 py-1.5 text-xs text-muted-foreground">
              Ports
            </div>
            {portOptions.map(renderOption)}
          </div>
        )}

        {contextOptions.length > 0 && (
          <div className="min-w-0 pb-2">
            <div className="px-4 py-1.5 text-xs text-muted-foreground">
              Contexts
            </div>
            {useWideLayout ? (
              <div className="grid grid-cols-2">
                {contextOptions.map(renderOption)}
              </div>
            ) : (
              contextOptions.map(renderOption)
            )}
          </div>
        )}

        <div className="border-t px-4 py-2">
          <button
            type="button"
            onClick={handleOpenSettings}
            className="flex items-center gap-2 text-xs text-muted-foreground hover:text-foreground transition-colors"
          >
            <Settings className="h-3 w-3" />
            <span>Change defaults in Settings</span>
          </button>
        </div>
      </DialogContent>
    </Dialog>
  )
}

export default OpenInModal
