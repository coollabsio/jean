import { describe, expect, it } from 'vitest'
import type { GitHubPullRequestDetail } from '@/types/github'
import { repoFromGitHubUrl } from '@/store/github-item-panel-store'
import {
  collectReviewers,
  normalizeChecks,
  prStatus,
  summarizeChecks,
} from './github-item-utils'

function pr(overrides: Partial<GitHubPullRequestDetail>) {
  return {
    number: 1,
    title: 't',
    state: 'OPEN',
    headRefName: 'a',
    baseRefName: 'main',
    isDraft: false,
    created_at: '',
    author: { login: 'me' },
    labels: [],
    url: '',
    comments: [],
    reviews: [],
    ...overrides,
  } satisfies GitHubPullRequestDetail
}

describe('normalizeChecks', () => {
  it('maps check runs and status contexts and sorts failures first', () => {
    const checks = normalizeChecks([
      {
        name: 'Build',
        workflowName: 'CI',
        status: 'COMPLETED',
        conclusion: 'SUCCESS',
        detailsUrl: 'https://a',
      },
      { name: 'Lint', status: 'IN_PROGRESS', conclusion: '' },
      { name: 'Docs', status: 'COMPLETED', conclusion: 'SKIPPED' },
      { name: 'Test', status: 'COMPLETED', conclusion: 'TIMED_OUT' },
      { context: 'legacy', state: 'ERROR', targetUrl: 'https://b' },
      { context: 'deploy', state: 'SUCCESS' },
    ])
    expect(checks.map(c => [c.name, c.state, c.url])).toEqual([
      ['legacy', 'failure', 'https://b'],
      ['Test', 'failure', null],
      ['Lint', 'pending', null],
      ['CI / Build', 'success', 'https://a'],
      ['deploy', 'success', null],
      ['Docs', 'skipped', null],
    ])
    expect(summarizeChecks(checks)).toBe(
      '2 failed, 1 pending, 2 passed, 1 skipped'
    )
  })

  it('returns null summary without checks', () => {
    expect(summarizeChecks(normalizeChecks(undefined))).toBeNull()
  })
})

describe('prStatus', () => {
  it('prefers merged/closed/draft over the review decision', () => {
    expect(prStatus(pr({ state: 'MERGED', isDraft: true }))).toBe('merged')
    expect(prStatus(pr({ state: 'CLOSED' }))).toBe('closed')
    expect(prStatus(pr({ isDraft: true, reviewDecision: 'APPROVED' }))).toBe(
      'draft'
    )
    expect(prStatus(pr({ reviewDecision: 'CHANGES_REQUESTED' }))).toBe(
      'changes_requested'
    )
    expect(prStatus(pr({ reviewDecision: '' }))).toBe('ready')
  })
})

describe('collectReviewers', () => {
  it('keeps the latest decision, ignores the author, adds pending requests', () => {
    const reviewers = collectReviewers(
      pr({
        reviews: [
          { author: { login: 'bob' }, state: 'CHANGES_REQUESTED', body: '' },
          { author: { login: 'bob' }, state: 'APPROVED', body: '' },
          { author: { login: 'bob' }, state: 'COMMENTED', body: 'nit' },
          { author: { login: 'me' }, state: 'COMMENTED', body: 'reply' },
        ],
        reviewRequests: [{ login: 'bob' }, { login: 'amy' }, { name: 'core' }],
      })
    )
    expect(reviewers).toEqual([
      { name: 'bob', state: 'APPROVED' },
      { name: 'amy', state: null },
      { name: 'core', state: null },
    ])
  })
})

describe('repoFromGitHubUrl', () => {
  it('extracts owner/name only from GitHub PR and issue URLs', () => {
    expect(repoFromGitHubUrl('https://github.com/o/r/pull/12')).toBe('o/r')
    expect(repoFromGitHubUrl('https://github.com/o/r/issues/3')).toBe('o/r')
    expect(
      repoFromGitHubUrl('https://gitlab.com/o/r/-/merge_requests/3')
    ).toBeUndefined()
    expect(repoFromGitHubUrl(undefined)).toBeUndefined()
  })
})
