import { describe, expect, it } from 'vitest'
import type { GitHubIssue } from '@/types/github'
import {
  entryKey,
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
  items.map(item => (item.kind === 'advisory' ? 0 : item.data.number))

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
