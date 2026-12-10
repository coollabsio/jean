import { describe, expect, it } from 'vitest'
import type { Project } from '@/types/projects'
import { groupProjectCopies } from './project-copies'

const project = (id: string, extra: Partial<Project> = {}): Project =>
  ({ id, name: id, path: `/p/${id}`, is_folder: false, ...extra }) as Project

describe('groupProjectCopies', () => {
  it('groups copies with the same repo key and keeps others alone', () => {
    const groups = groupProjectCopies(
      [project('a'), project('r:a'), project('b')],
      new Map([
        ['a', 'github.com/acme/api'],
        ['r:a', 'github.com/acme/api'],
      ]),
      {}
    )
    expect(groups.map(g => g.copies.map(p => p.id))).toEqual([
      ['a', 'r:a'],
      ['b'],
    ])
    expect(groups[0]?.repoKey).toBe('github.com/acme/api')
    expect(groups[1]?.repoKey).toBeNull()
  })

  it('opens the online copy that was used last', () => {
    const keys = new Map([
      ['a', 'k'],
      ['r:a', 'k'],
      ['s:a', 'k'],
    ])
    const [group] = groupProjectCopies(
      [project('a'), project('r:a', { offline: true }), project('s:a')],
      keys,
      { a: 1, 'r:a': 9, 's:a': 5 }
    )
    expect(group?.primary.id).toBe('s:a')
  })
})
