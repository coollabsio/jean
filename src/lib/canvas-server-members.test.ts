import { describe, expect, it } from 'vitest'
import type { ProjectServerTarget } from '@/services/project-server-targets'
import type { Worktree } from '@/types/projects'
import {
  canvasMemberProjectIds,
  countMemberServers,
  mergeMemberWorktrees,
} from './canvas-server-members'

function existing(
  projectId: string,
  serverId: string,
  online = true
): ProjectServerTarget {
  return {
    kind: 'existing',
    projectId,
    serverId,
    serverName: serverId,
    online,
    isLocal: serverId === 'local',
    path: `/repo/${projectId}`,
    canStartPrompt: true,
  }
}

const clone: ProjectServerTarget = {
  kind: 'clone',
  serverId: 'srv-c',
  serverName: 'C',
  cloneUrl: 'https://example.com/acme/api.git',
  repoName: 'api',
  envSource: null,
}

function worktree(id: string, projectId: string): Worktree {
  return { id, project_id: projectId } as Worktree
}

describe('canvasMemberProjectIds', () => {
  const targets = [
    existing('p-local', 'local'),
    existing('srv-a:p1', 'srv-a'),
    existing('srv-b:p2', 'srv-b', false),
    clone,
  ]

  it('lists every online copy, selected project first, for all servers', () => {
    expect(canvasMemberProjectIds(targets, 'srv-a:p1', 'all')).toEqual([
      'srv-a:p1',
      'p-local',
    ])
  })

  it('lists only the selected project when one server is chosen', () => {
    expect(canvasMemberProjectIds(targets, 'srv-a:p1', 'selected')).toEqual([
      'srv-a:p1',
    ])
  })

  it('keeps the selected project even when it is offline', () => {
    expect(canvasMemberProjectIds(targets, 'srv-b:p2', 'all')).toEqual([
      'srv-b:p2',
      'p-local',
      'srv-a:p1',
    ])
  })

  it('lists only the selected project without another copy', () => {
    expect(
      canvasMemberProjectIds(
        [existing('p-local', 'local'), clone],
        'p-local',
        'all'
      )
    ).toEqual(['p-local'])
    expect(canvasMemberProjectIds([], 'p-local', 'all')).toEqual(['p-local'])
  })
})

describe('countMemberServers', () => {
  const targets = [
    existing('p-local', 'local'),
    existing('p-local-2', 'local'),
    existing('srv-a:p1', 'srv-a'),
  ]

  it('counts distinct servers of the listed members', () => {
    expect(countMemberServers(targets, ['p-local', 'srv-a:p1'])).toBe(2)
    expect(countMemberServers(targets, ['p-local', 'p-local-2'])).toBe(1)
  })

  it('counts one server when targets are not known', () => {
    expect(countMemberServers([], ['p-local'])).toBe(1)
  })
})

describe('mergeMemberWorktrees', () => {
  it('returns a single loaded list unchanged', () => {
    const list = [worktree('w1', 'p1')]
    expect(mergeMemberWorktrees([list, undefined])).toBe(list)
  })

  it('concatenates member lists in member order without duplicates', () => {
    const merged = mergeMemberWorktrees([
      [worktree('w1', 'p1'), worktree('w2', 'p1')],
      [worktree('srv-a:w1', 'srv-a:p1'), worktree('w2', 'p1')],
    ])
    expect(merged.map(wt => wt.id)).toEqual(['w1', 'w2', 'srv-a:w1'])
  })

  it('is empty when nothing loaded', () => {
    expect(mergeMemberWorktrees([undefined])).toEqual([])
  })
})
