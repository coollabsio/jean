import { Fragment, useMemo, useState } from 'react'
import { GitMerge, Star, Wand2 } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import { useEffectiveMagic } from '@/services/magic'
import { useProjectGitProvider } from '@/services/git-provider'
import { useWorktree } from '@/services/projects'
import { isNativeApp } from '@/lib/environment'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useUIStore } from '@/store/ui-store'
import { useIsMobile } from '@/hooks/use-mobile'
import { BottomSheet } from '@/components/ui/bottom-sheet'
import {
  buildMagicColumns,
  CREATE_MERGE_REMOVE_LABEL,
  isCustomMagicOption,
  isMagicOptionUnavailable,
  resolveIssueInvestigateType,
  type MagicActionOptions,
  type MagicMenuItemId,
  type MagicMenuOption,
  type MagicOptionEventDetail,
  type MagicOptionItem,
  type MagicSection,
} from '@/components/magic/magic-options'
import {
  MagicOptionMenu,
  type MagicOptionMenuItem,
} from '@/components/magic/MagicOptionMenu'
import { CLOSE_AFTER_OPTIONS } from '@/lib/close-session-toast-action'

const EMPTY_FAVORITES: string[] = []
const EMPTY_CUSTOM_COMMANDS: never[] = []

/** Custom command keys are native-only hints; built-in letters always show. */
function shownKey(option: MagicOptionItem): string {
  return isCustomMagicOption(option.id) && !isNativeApp() ? '' : option.key
}

/** Moves favorited options into a leading "Favorites" section, in star order. */
function withFavoritesFirst(
  sections: MagicSection[],
  favorites: string[]
): MagicSection[] {
  if (favorites.length === 0) return sections
  const favoriteSet = new Set(favorites)
  const byId = new Map(
    sections.flatMap(section => section.options).map(o => [o.id, o] as const)
  )
  const favoriteOptions = favorites.flatMap(id => {
    const option = byId.get(id as MagicMenuItemId)
    return option ? [option] : []
  })
  if (favoriteOptions.length === 0) return sections
  return [
    { header: 'Favorites', options: favoriteOptions },
    ...sections
      .map(section => ({
        ...section,
        options: section.options.filter(o => !favoriteSet.has(o.id)),
      }))
      .filter(section => section.options.length > 0),
  ]
}

interface MobileToolbarMenuProps {
  isDisabled: boolean
  /** Worktree whose custom magic commands are listed */
  worktreeId?: string | null
  hasOpenPr: boolean
  hasIssueContexts: boolean
  hasSentryContexts?: boolean
  hasOrbitContexts?: boolean
  hasPrContexts: boolean
  hasAdvisoryContexts?: boolean

  onLoadContext: () => void
  onCommit: () => void
  onCommitAndPush: () => void
  onRevertLastCommit: () => void
  onOpenPr: () => void
  onReview: () => void
  onMerge: () => void
  onMergePr: () => void
  handleSyncClick: () => void
  handlePullClick: () => void
  handlePushClick: () => void
}

export function MobileToolbarMenu({
  isDisabled,
  worktreeId,
  hasOpenPr,
  hasIssueContexts,
  hasSentryContexts = false,
  hasOrbitContexts = false,
  hasPrContexts,
  hasAdvisoryContexts = false,
  onLoadContext,
  onCommit,
  onCommitAndPush,
  onRevertLastCommit,
  onOpenPr,
  onReview,
  onMerge,
  onMergePr,
  handleSyncClick,
  handlePullClick,
  handlePushClick,
}: MobileToolbarMenuProps) {
  const isMobile = useIsMobile()
  const [menuOpen, setMenuOpen] = useState(false)
  const { data: effectiveMagic } = useEffectiveMagic({ worktreeId })
  const customCommands =
    effectiveMagic?.custom_magic_commands ?? EMPTY_CUSTOM_COMMANDS
  const { data: worktree } = useWorktree(worktreeId ?? null)
  const { data: gitProviderInfo } = useProjectGitProvider(worktree?.path, {
    worktreeId: worktreeId ?? undefined,
    projectId: worktree?.project_id,
  })
  const isGitHub = (gitProviderInfo?.provider ?? 'github') === 'github'
  const magicColumns = useMemo(
    () => buildMagicColumns(hasOpenPr, customCommands, { isGitHub }),
    [hasOpenPr, customCommands, isGitHub]
  )
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const favorites = preferences?.favorite_magic_options ?? EMPTY_FAVORITES
  const mobileSections = useMemo(
    () => withFavoritesFirst(magicColumns.all, favorites),
    [magicColumns, favorites]
  )
  const toggleFavorite = (id: MagicMenuItemId) =>
    patchPreferences.mutate({
      favorite_magic_options: favorites.includes(id)
        ? favorites.filter(favorite => favorite !== id)
        : [...favorites, id],
    })
  const availability = {
    hasOpenPr,
    hasIssueContexts,
    hasSentryContexts,
    hasOrbitContexts,
    hasPrContexts,
    hasAdvisoryContexts,
  }

  const dispatchMagicCommand = (detail: Record<string, unknown>) =>
    window.dispatchEvent(new CustomEvent('magic-command', { detail }))

  // Record over every menu option: a new shared item fails typecheck here
  // until it gets a mobile handler.
  const handlers: Record<MagicMenuOption, () => void> = {
    'inject-session': onLoadContext,
    'linked-projects': () =>
      useUIStore.getState().setLinkedProjectsModalOpen(true),
    'fork-session': () => dispatchMagicCommand({ command: 'fork-session' }),
    'check-github-issues': () =>
      dispatchMagicCommand({ command: 'check-github-issues' }),
    commit: onCommit,
    'commit-and-push': onCommitAndPush,
    'commit-in-session': () =>
      dispatchMagicCommand({ command: 'commit-in-session' }),
    'comment-and-close-issue': () =>
      dispatchMagicCommand({ command: 'comment-and-close-issue' }),
    'revert-last-commit': onRevertLastCommit,
    sync: handleSyncClick,
    pull: handlePullClick,
    push: handlePushClick,
    'open-pr': onOpenPr,
    'link-pr': () =>
      window.dispatchEvent(
        new CustomEvent('magic-option', { detail: 'link-pr' })
      ),
    review: onReview,
    'review-comments': () =>
      useUIStore.getState().setReviewCommentsModalOpen(true),
    'merge-pr': onMergePr,
    'release-notes': () => useUIStore.getState().setReleaseNotesModalOpen(true),
    'update-pr': () => useUIStore.getState().setUpdatePrModalOpen(true),
    'pre-release-review': () =>
      dispatchMagicCommand({ command: 'pre-release-review' }),
    'investigate-issue': () =>
      dispatchMagicCommand({
        command: 'investigate',
        type: resolveIssueInvestigateType(availability),
      }),
    'investigate-pr': () =>
      dispatchMagicCommand({ command: 'investigate', type: 'pr' }),
    'investigate-advisory': () =>
      dispatchMagicCommand({ command: 'investigate', type: 'advisory' }),
    merge: onMerge,
    'resolve-conflicts': () =>
      useUIStore.getState().setResolveConflictsDialogOpen(true),
  }

  const runItem = (id: MagicMenuItemId) => {
    if (!isCustomMagicOption(id)) {
      handlers[id]()
      return
    }
    // MagicModal (always mounted) runs custom commands.
    const detail: MagicOptionEventDetail = id
    window.dispatchEvent(new CustomEvent('magic-option', { detail }))
  }

  const runOption = (id: MagicMenuItemId, options?: MagicActionOptions) => {
    setMenuOpen(false)
    if (!options || isCustomMagicOption(id)) {
      runItem(id)
      return
    }
    // MagicModal runs the action and its follow-up (close session, or merge
    // the new PR and delete the worktree).
    const detail: MagicOptionEventDetail = { option: id, ...options }
    window.dispatchEvent(new CustomEvent('magic-option', { detail }))
  }

  /** Alternative actions shown in a row's dropdown. */
  const menuItemsFor = (
    id: MagicMenuItemId,
    label: string
  ): MagicOptionMenuItem[] => {
    const items: MagicOptionMenuItem[] = []
    if (CLOSE_AFTER_OPTIONS.has(id)) {
      items.push({
        label: `${label} & close session`,
        onSelect: () => runOption(id, { closeSession: true }),
      })
    }
    if (id === 'open-pr' && !hasOpenPr) {
      items.push({
        label: CREATE_MERGE_REMOVE_LABEL,
        onSelect: () => runOption(id, { mergeAndRemove: true }),
      })
    }
    return items
  }

  const trigger = (
    <button
      type="button"
      aria-label="More actions"
      className="flex @xl:hidden h-8 items-center gap-1 rounded-l-lg px-2 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
      disabled={isDisabled}
      onClick={isMobile ? () => setMenuOpen(true) : undefined}
    >
      <Wand2 className="h-4 w-4" />
    </button>
  )

  if (isMobile) {
    return (
      <>
        {trigger}
        <BottomSheet
          open={menuOpen}
          onOpenChange={setMenuOpen}
          title="Magic"
          description="Git, pull request, release, and investigation actions."
        >
          {mobileSections.map(section => (
            <section key={section.header} aria-label={section.header}>
              <h3 className="px-3 pt-3 pb-1 text-xs text-muted-foreground">
                {section.header}
              </h3>
              {section.options.map(option => {
                const Icon = option.icon
                const isFavorite = favorites.includes(option.id)
                const unavailable = isMagicOptionUnavailable(
                  option.id,
                  availability
                )
                const menuItems = menuItemsFor(option.id, option.label)
                return (
                  <div key={option.id} className="flex items-center">
                    <button
                      type="button"
                      disabled={unavailable}
                      className="flex min-h-12 min-w-0 flex-1 items-center gap-3 rounded-lg px-3 text-left active:bg-accent disabled:opacity-40"
                      onClick={() => runOption(option.id)}
                    >
                      <Icon className="h-4 w-4 shrink-0 text-muted-foreground" />
                      <span className="truncate text-sm">{option.label}</span>
                    </button>
                    {menuItems.length > 0 && (
                      <MagicOptionMenu
                        label={option.label}
                        disabled={unavailable}
                        items={menuItems}
                      />
                    )}
                    <button
                      type="button"
                      aria-label={`${isFavorite ? 'Unfavorite' : 'Favorite'} ${option.label}`}
                      aria-pressed={isFavorite}
                      className="flex size-12 shrink-0 items-center justify-center rounded-lg active:bg-accent"
                      onClick={() => toggleFavorite(option.id)}
                    >
                      <Star
                        className={cn(
                          'h-4 w-4',
                          isFavorite
                            ? 'fill-warning text-warning'
                            : 'text-muted-foreground'
                        )}
                      />
                    </button>
                  </div>
                )
              })}
            </section>
          ))}
          <p className="px-3 pt-3 text-xs text-muted-foreground">
            Tip: open the arrow next to Commit, Commit &amp; Push, Commit This
            Session, or Comment &amp; Close Issue to close this session when the
            action succeeds.
          </p>
        </BottomSheet>
      </>
    )
  }

  return (
    <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
      <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        className="max-h-[min(80vh,640px)] w-56 overflow-y-auto"
      >
        {magicColumns.all.map((section, sectionIndex) => (
          <Fragment key={section.header}>
            {sectionIndex > 0 && <DropdownMenuSeparator />}
            <div className="px-2 py-1.5 text-xs font-medium text-muted-foreground">
              {section.header}
            </div>
            {section.options.map(option => {
              const Icon = option.icon
              return (
                <Fragment key={option.id}>
                  <DropdownMenuItem
                    disabled={isMagicOptionUnavailable(option.id, availability)}
                    onSelect={() => runItem(option.id)}
                  >
                    <Icon className="h-4 w-4" />
                    {option.label}
                    <span className="ml-auto text-xs text-muted-foreground/70">
                      {shownKey(option)}
                    </span>
                  </DropdownMenuItem>
                  {option.id === 'open-pr' && !hasOpenPr && (
                    <DropdownMenuItem
                      onSelect={() =>
                        runOption(option.id, { mergeAndRemove: true })
                      }
                    >
                      <GitMerge className="h-4 w-4" />
                      {CREATE_MERGE_REMOVE_LABEL}
                    </DropdownMenuItem>
                  )}
                </Fragment>
              )
            })}
          </Fragment>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
