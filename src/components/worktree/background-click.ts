import { createContext, useContext } from 'react'

/**
 * What a plain click on a list row does. false (New Session window): open the
 * session, Cmd/Ctrl+click starts it in the background. true (Issues & PRs view):
 * the other way around.
 */
export const BackgroundByDefaultContext = createContext(false)

export function useIsBackgroundClick() {
  const backgroundByDefault = useContext(BackgroundByDefaultContext)
  return (e: { metaKey: boolean; ctrlKey: boolean }) =>
    (e.metaKey || e.ctrlKey) !== backgroundByDefault
}
