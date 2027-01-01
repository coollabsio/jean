import { create } from 'zustand'

function toggled(set: ReadonlySet<string>, id: string): Set<string> {
  const next = new Set(set)
  if (!next.delete(id)) next.add(id)
  return next
}

/**
 * Lead sessions whose sub-sessions are hidden in session lists, and how each
 * session's strip above the composer is shown. UI only and not persisted: every
 * lead starts expanded, with its strip open on desktop and closed on mobile.
 */
interface SubSessionState {
  collapsedLeadSessionIds: ReadonlySet<string>
  toggleLeadCollapsed: (leadId: string) => void
  expandLeads: (leadIds: readonly string[]) => void
  /** The user's choice per session; without one the strip uses its default */
  stripOpenBySessionId: Readonly<Record<string, boolean>>
  setStripOpen: (sessionId: string, open: boolean) => void
  /** Sessions whose finished sub-sessions are unfolded */
  openFinishedSessionIds: ReadonlySet<string>
  toggleFinishedOpen: (sessionId: string) => void
}

export const useSubSessionStore = create<SubSessionState>()(set => ({
  collapsedLeadSessionIds: new Set(),
  toggleLeadCollapsed: leadId =>
    set(state => ({
      collapsedLeadSessionIds: toggled(state.collapsedLeadSessionIds, leadId),
    })),
  expandLeads: leadIds =>
    set(state => {
      if (!leadIds.some(id => state.collapsedLeadSessionIds.has(id))) {
        return state
      }
      const next = new Set(state.collapsedLeadSessionIds)
      for (const id of leadIds) next.delete(id)
      return { collapsedLeadSessionIds: next }
    }),
  stripOpenBySessionId: {},
  setStripOpen: (sessionId, open) =>
    set(state =>
      state.stripOpenBySessionId[sessionId] === open
        ? state
        : {
            stripOpenBySessionId: {
              ...state.stripOpenBySessionId,
              [sessionId]: open,
            },
          }
    ),
  openFinishedSessionIds: new Set(),
  toggleFinishedOpen: sessionId =>
    set(state => ({
      openFinishedSessionIds: toggled(state.openFinishedSessionIds, sessionId),
    })),
}))
