import { toast } from 'sonner'
import { listen } from '@/lib/transport'
import type {
  Worktree,
  WorktreeCreatedEvent,
  WorktreeCreateErrorEvent,
} from '@/types/projects'

const WORKTREE_READY_TIMEOUT_MS = 120_000

/** How many worktrees a bulk investigation creates at the same time. */
const BULK_INVESTIGATE_CONCURRENCY = 4

/** Shared toast summary after a multi-select bulk investigate run. */
export function reportBulkInvestigateResults(
  toastId: string | number,
  succeeded: number,
  failed: number,
  nounSingular: string,
  nounPlural: string
): void {
  const noun = (n: number) => (n === 1 ? nounSingular : nounPlural)

  if (failed === 0) {
    toast.success(
      `Investigating ${succeeded} ${noun(succeeded)} in background`,
      { id: toastId }
    )
  } else if (succeeded === 0) {
    toast.error(`Failed to start investigation for ${failed} ${noun(failed)}`, {
      id: toastId,
    })
  } else {
    toast.warning(
      `Investigating ${succeeded} in background; ${failed} failed`,
      { id: toastId }
    )
  }
}

export interface WorktreeCreationTracker {
  /** Resolves when the worktree exists; rejects when its creation failed. */
  waitFor: (worktreeId: string) => Promise<void>
  stop: () => void
}

/** Watches worktree creations. Start it before you create the worktree. */
export async function trackWorktreeCreations(): Promise<WorktreeCreationTracker> {
  const outcomes = new Map<string, string | null>()
  const waiters = new Map<string, (error: string | null) => void>()
  const settle = (id: string, error: string | null) => {
    const waiter = waiters.get(id)
    if (waiter) {
      waiters.delete(id)
      waiter(error)
    } else {
      outcomes.set(id, error)
    }
  }
  const unlisteners = await Promise.all([
    listen<WorktreeCreatedEvent>('worktree:created', event =>
      settle(event.payload.worktree.id, null)
    ),
    listen<WorktreeCreateErrorEvent>('worktree:error', event =>
      settle(event.payload.id, event.payload.error)
    ),
  ])

  const waitFor = async (id: string) => {
    const error = outcomes.has(id)
      ? (outcomes.get(id) ?? null)
      : await new Promise<string | null>(resolve => {
          // On timeout, go on: the backend still owns the creation.
          const timeout = setTimeout(() => {
            waiters.delete(id)
            resolve(null)
          }, WORKTREE_READY_TIMEOUT_MS)
          waiters.set(id, outcome => {
            clearTimeout(timeout)
            resolve(outcome)
          })
        })
    if (error) throw new Error(error)
  }

  return {
    waitFor,
    stop: () => {
      for (const unlisten of unlisteners) unlisten()
    },
  }
}

/**
 * Starts a bulk investigation in parallel and shows the progress in a loading
 * toast. An item holds its slot until the backend reports its worktree as
 * created (or failed), so a large selection creates at most
 * BULK_INVESTIGATE_CONCURRENCY worktrees at the same time.
 */
export async function runBulkInvestigation<T>(
  items: T[],
  nounSingular: string,
  nounPlural: string,
  start: (item: T) => Promise<Worktree>
): Promise<void> {
  const total = items.length
  const noun = total === 1 ? nounSingular : nounPlural
  const toastId = toast.loading(`Starting investigation of ${total} ${noun}…`)

  // Track before the first create so no created/error event is missed.
  const tracker = await trackWorktreeCreations()

  let succeeded = 0
  let done = 0
  // The workers share one iterator, so each item starts once, in order.
  const queue = items.values()
  const work = async () => {
    for (const item of queue) {
      try {
        const worktree = await start(item)
        await tracker.waitFor(worktree.id)
        succeeded++
      } catch {
        // Counted as failed in the summary toast.
      }
      done++
      if (done < total) {
        toast.loading(
          `Starting investigations: ${done} of ${total} ${noun} done…`,
          { id: toastId }
        )
      }
    }
  }
  try {
    await Promise.all(
      Array.from({ length: BULK_INVESTIGATE_CONCURRENCY }, work)
    )
  } finally {
    tracker.stop()
  }

  reportBulkInvestigateResults(
    toastId,
    succeeded,
    total - succeeded,
    nounSingular,
    nounPlural
  )
}
