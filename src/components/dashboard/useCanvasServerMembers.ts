import { useMemo } from 'react'
import {
  canvasMemberProjectIds,
  countMemberServers,
} from '@/lib/canvas-server-members'
import { useProjectServerTargets } from '@/services/project-server-targets'
import { useProjectsStore } from '@/store/projects-store'

/**
 * The projects the canvas lists: the selected project, plus its copies on
 * other Jean servers while the title-bar server filter is "All servers".
 * Web access and single-server repos get only the selected project.
 */
export function useCanvasServerMembers(projectId: string): {
  memberProjectIds: string[]
  showServerBadges: boolean
} {
  const { targets, repoKey } = useProjectServerTargets(projectId)
  const filter = useProjectsStore(state =>
    repoKey ? (state.canvasServerFilters[repoKey] ?? 'all') : 'all'
  )
  return useMemo(() => {
    const memberProjectIds = canvasMemberProjectIds(targets, projectId, filter)
    return {
      memberProjectIds,
      showServerBadges: countMemberServers(targets, memberProjectIds) > 1,
    }
  }, [targets, projectId, filter])
}
