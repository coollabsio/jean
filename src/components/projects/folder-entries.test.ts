import { describe, expect, it } from 'vitest'
import type { DirEntry } from '@/types/projects'
import { visibleFolderEntries } from './folder-entries'

const entry = (name: string, extra: Partial<DirEntry> = {}): DirEntry => ({
  name,
  path: `/root/${name}`,
  is_dir: true,
  is_git_repo: false,
  is_hidden: false,
  ...extra,
})

const entries = [
  entry('zeta'),
  entry('Alpha'),
  entry('jean', { is_git_repo: true }),
  entry('acme-api', { is_git_repo: true }),
  entry('.config', { is_hidden: true }),
]

const names = (rows: DirEntry[]) => rows.map(row => row.name)

describe('visibleFolderEntries', () => {
  it('lists git repositories first, then other folders by name', () => {
    expect(
      names(
        visibleFolderEntries(entries, {
          query: '',
          sort: 'repos',
          showHidden: false,
        })
      )
    ).toEqual(['acme-api', 'jean', 'Alpha', 'zeta'])
  })

  it('sorts by name without case in both directions', () => {
    expect(
      names(
        visibleFolderEntries(entries, {
          query: '',
          sort: 'az',
          showHidden: false,
        })
      )
    ).toEqual(['acme-api', 'Alpha', 'jean', 'zeta'])
    expect(
      names(
        visibleFolderEntries(entries, {
          query: '',
          sort: 'za',
          showHidden: false,
        })
      )
    ).toEqual(['zeta', 'jean', 'Alpha', 'acme-api'])
  })

  it('filters by a case-insensitive name match', () => {
    expect(
      names(
        visibleFolderEntries(entries, {
          query: ' A',
          sort: 'az',
          showHidden: false,
        })
      )
    ).toEqual(['acme-api', 'Alpha', 'jean', 'zeta'])
    expect(
      names(
        visibleFolderEntries(entries, {
          query: 'AL',
          sort: 'az',
          showHidden: false,
        })
      )
    ).toEqual(['Alpha'])
  })

  it('shows hidden folders only when asked', () => {
    expect(
      names(
        visibleFolderEntries(entries, {
          query: 'conf',
          sort: 'az',
          showHidden: false,
        })
      )
    ).toEqual([])
    expect(
      names(
        visibleFolderEntries(entries, {
          query: 'conf',
          sort: 'az',
          showHidden: true,
        })
      )
    ).toEqual(['.config'])
  })
})
