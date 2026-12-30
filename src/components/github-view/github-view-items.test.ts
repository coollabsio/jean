import { describe, expect, it } from 'vitest'
import type { GitHubIssue } from '@/types/github'
import type { LinearIssue } from '@/types/linear'
import {
  entryKey,
  itemLabel,
  pullRequestsLabel,
  uniqueEntries,
  type GitHubViewEntry,
  visibleItems,
  type GitHubViewItem,
} from './github-view-items'

const issue = (number: number, extra: Partial<GitHubIssue> = {}) =>
  ({
    kind: 'issue',
    data: {
      number,
      title: `Issue ${number}`,
      state: 'OPEN',
      labels: [],
      createdAt: '2026-01-01T00:00:00Z',
      author: { login: 'maya' },
      ...extra,
    },
  }) satisfies GitHubViewItem

const numbers = (items: GitHubViewItem[]) =>
  items.map(item => ('number' in item.data ? item.data.number : 0))

describe('visibleItems', () => {
  it('adds the items that only the GitHub search found, without duplicates', () => {
    const loaded = [
      issue(1, { title: 'Login bug' }),
      issue(2, { title: 'Other' }),
    ]
    const found = [
      issue(1, { title: 'Login bug' }),
      issue(9, { title: 'Old login' }),
    ]
    expect(numbers(visibleItems(loaded, found, 'login', false))).toEqual([1, 9])
  })

  it('hides closed search results until closed items are included', () => {
    const found = [issue(9, { title: 'login', state: 'CLOSED' })]
    expect(visibleItems([], found, 'login', false)).toEqual([])
    expect(numbers(visibleItems([], found, 'login', true))).toEqual([9])
  })

  it('matches a number exactly and also shows it when it is closed', () => {
    const loaded = [issue(12), issue(112)]
    expect(numbers(visibleItems(loaded, [], '#12', false))).toEqual([12])
    expect(
      numbers(visibleItems([], [issue(12, { state: 'CLOSED' })], '12', false))
    ).toEqual([12])
  })
})

it('finds a tracker item by the number in its identifier', () => {
  const linear = (identifier: string): GitHubViewItem => ({
    kind: 'linear',
    data: { id: identifier, identifier, title: 'Bug' } as LinearIssue,
  })
  const loaded = [linear('ENG-12'), linear('ENG-7')]
  expect(visibleItems(loaded, [], '#12', false)).toEqual([loaded[0]])
})

it('names pull requests as the git provider does', () => {
  const pr = { kind: 'pr', data: { number: 4 } } as GitHubViewItem
  expect(itemLabel(pr, 'gitlab')).toBe('MR #4')
  expect(itemLabel(pr, 'gitea')).toBe('PR #4')
  expect(pullRequestsLabel(['gitlab', 'gitlab'])).toBe('MRs')
  expect(pullRequestsLabel(['gitlab', 'github'])).toBe('PRs & MRs')
  expect(pullRequestsLabel([])).toBe('PRs')
})

it('selects a tracker item of several projects once', () => {
  const linear: GitHubViewItem = {
    kind: 'linear',
    data: { id: 'l1', identifier: 'ENG-1' } as LinearIssue,
  }
  const entry = (projectId: string, item: GitHubViewItem, matches = 0) =>
    ({
      key: entryKey(projectId, item),
      item,
      matches: Array(matches).fill({}),
    }) as GitHubViewEntry
  const web = entry('web', linear)
  const app = entry('app', linear)
  const started = entry('forge', linear, 1)
  expect(uniqueEntries([web, app])).toEqual([web])
  expect(uniqueEntries([web, app, started])).toEqual([started])

  const issues = [entry('web', issue(12)), entry('app', issue(12))]
  expect(uniqueEntries(issues)).toEqual(issues)
})

describe('entryKey', () => {
  it('separates the same number in two projects and in two repositories', () => {
    const keys = [
      entryKey('a', issue(12)),
      entryKey('b', issue(12)),
      entryKey('a', issue(12, { repo: 'acme/fork' })),
    ]
    expect(new Set(keys).size).toBe(3)
  })
})
