import { describe, expect, it } from 'vitest'
import { normalizeRepoKey, stripUrlCredentials } from './repo-key'

describe('normalizeRepoKey', () => {
  it.each([
    ['https://github.com/o/r', 'github.com/o/r'],
    ['https://github.com/o/r.git', 'github.com/o/r'],
    ['https://github.com/o/r/', 'github.com/o/r'],
    ['https://github.com/o/r.git/', 'github.com/o/r'],
    ['http://github.com/o/r', 'github.com/o/r'],
    ['https://user:ghp_secret@github.com/o/r.git', 'github.com/o/r'],
    ['https://ghp_secret@github.com/o/r', 'github.com/o/r'],
    ['ssh://git@github.com:22/o/r.git', 'github.com/o/r'],
    ['ssh://git@github.com/o/r.git', 'github.com/o/r'],
    ['git@github.com:o/r.git', 'github.com/o/r'],
    ['github.com:o/r', 'github.com/o/r'],
    ['  git@github.com:o/r.git\n', 'github.com/o/r'],
    ['https://GitHub.COM/Owner/Repo', 'github.com/Owner/Repo'],
    ['git@GITHUB.com:Owner/Repo.git', 'github.com/Owner/Repo'],
    ['https://gitlab.com/group/sub/repo.git', 'gitlab.com/group/sub/repo'],
    ['git@gitlab.com:group/sub/repo.git', 'gitlab.com/group/sub/repo'],
    ['https://git.example.com:8443/team/repo', 'git.example.com/team/repo'],
  ])('%s -> %s', (url, key) => {
    expect(normalizeRepoKey(url)).toBe(key)
  })

  it('matches the same repo across URL styles', () => {
    const keys = new Set(
      [
        'https://github.com/acme/api.git',
        'git@github.com:acme/api.git',
        'ssh://git@github.com:22/acme/api',
        'https://x-access-token:tok@github.com/acme/api/',
      ].map(normalizeRepoKey)
    )
    expect([...keys]).toEqual(['github.com/acme/api'])
  })

  it.each([
    '',
    '   ',
    '/srv/repos/api',
    './api',
    'C:\\repos\\api',
    'file:///srv/repos/api.git',
    'https://github.com/',
    'https://',
  ])('returns null for %j', url => {
    expect(normalizeRepoKey(url)).toBeNull()
  })
})

describe('stripUrlCredentials', () => {
  it.each([
    [
      'https://user:ghp_secret@github.com/o/r.git',
      'https://github.com/o/r.git',
    ],
    ['https://ghp_secret@github.com/o/r', 'https://github.com/o/r'],
    ['http://u:p@host/x', 'http://host/x'],
    ['https://u:p@ss@host/x', 'https://host/x'],
    [
      'ssh://git:secret@github.com:22/o/r.git',
      'ssh://git@github.com:22/o/r.git',
    ],
    ['ssh://git@github.com/o/r.git', 'ssh://git@github.com/o/r.git'],
    ['git@github.com:o/r.git', 'git@github.com:o/r.git'],
    ['https://github.com/o/r', 'https://github.com/o/r'],
  ])('%s -> %s', (url, stripped) => {
    expect(stripUrlCredentials(url)).toBe(stripped)
  })

  it('leaves no token behind', () => {
    for (const url of [
      'https://user:ghp_secret@github.com/o/r.git',
      'https://ghp_secret@github.com/o/r.git',
      'https://oauth2:ghp_secret@gitlab.com/g/s/r.git',
      'ssh://git:ghp_secret@host/o/r.git',
      'git+ssh://git:ghp_secret@host/o/r.git',
    ]) {
      expect(stripUrlCredentials(url)).not.toContain('ghp_secret')
    }
  })
})
