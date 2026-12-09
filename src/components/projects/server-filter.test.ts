import { describe, expect, it } from 'vitest'
import type { Project } from '@/types/projects'
import { filterProjectsByServer, spansMultipleServers } from './server-filter'

const project = (id: string, serverId?: string): Project => ({
  id,
  name: id,
  path: `/tmp/${id}`,
  default_branch: 'main',
  added_at: 0,
  order: 0,
  serverId,
})

describe('filterProjectsByServer', () => {
  const projects = [project('local'), project('remote:a', 'remote')]

  it('shows every server by default', () => {
    expect(filterProjectsByServer(projects, 'all')).toEqual(projects)
  })

  it('treats existing projects as local and filters remote projects', () => {
    expect(
      filterProjectsByServer(projects, 'local').map(item => item.id)
    ).toEqual(['local'])
    expect(
      filterProjectsByServer(projects, 'remote').map(item => item.id)
    ).toEqual(['remote:a'])
  })
})

describe('spansMultipleServers', () => {
  it('is false for no projects or one server', () => {
    expect(spansMultipleServers([])).toBe(false)
    expect(spansMultipleServers([project('a'), project('b', 'local')])).toBe(
      false
    )
    expect(spansMultipleServers([project('a', 's'), project('b', 's')])).toBe(
      false
    )
  })

  it('is true when local and remote projects mix', () => {
    expect(spansMultipleServers([project('a'), project('b', 's')])).toBe(true)
  })

  it('is true for two remote servers', () => {
    expect(spansMultipleServers([project('a', 's'), project('b', 't')])).toBe(
      true
    )
  })
})
