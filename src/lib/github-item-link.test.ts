import { describe, expect, it } from 'vitest'
import {
  forgeLinkRepoArg,
  githubLinkRepoArg,
  parseForgeItemUrl,
  parseGitHubItemUrl,
} from './github-item-link'

describe('parseGitHubItemUrl', () => {
  it.each([
    ['https://github.com/acme/app/pull/12', 'pr', 12],
    ['https://github.com/acme/app/pull/12/files#diff-1', 'pr', 12],
    ['https://www.github.com/acme/app/issues/7?x=1', 'issue', 7],
  ])('parses %s', (url, kind, number) => {
    expect(parseGitHubItemUrl(url)).toEqual({ repo: 'acme/app', kind, number })
  })

  it.each([
    'https://github.com/acme/app',
    'https://github.com/acme/app/issues',
    'https://github.com/acme/app/issues/7x',
    'https://gitlab.com/acme/app/issues/7',
    'https://github.com.evil.io/acme/app/pull/1',
    'not a url',
  ])('rejects %s', url => {
    expect(parseGitHubItemUrl(url)).toBeNull()
  })
})

describe('parseForgeItemUrl', () => {
  it.each([
    [
      'https://github.com/acme/app/pull/12',
      {
        host: 'github.com',
        repo: 'acme/app',
        kind: 'pr',
        number: 12,
        form: 'github',
      },
    ],
    [
      'https://www.github.com/acme/app/issues/7/files?x=1#top',
      {
        host: 'www.github.com',
        repo: 'acme/app',
        kind: 'issue',
        number: 7,
        form: 'github',
      },
    ],
    [
      'https://gitlab.com/group/app/-/issues/4',
      {
        host: 'gitlab.com',
        repo: 'group/app',
        kind: 'issue',
        number: 4,
        form: 'gitlab',
      },
    ],
    [
      'https://gitlab.com/group/sub/app/-/work_items/9/',
      {
        host: 'gitlab.com',
        repo: 'group/sub/app',
        kind: 'issue',
        number: 9,
        form: 'gitlab',
      },
    ],
    [
      'https://gitlab.example.com:8443/group/sub/app/-/merge_requests/12/files?x=1#note',
      {
        host: 'gitlab.example.com:8443',
        repo: 'group/sub/app',
        kind: 'pr',
        number: 12,
        form: 'gitlab',
      },
    ],
    [
      'https://codeberg.org/owner/app/issues/5',
      {
        host: 'codeberg.org',
        repo: 'owner/app',
        kind: 'issue',
        number: 5,
        form: 'issues',
      },
    ],
    [
      'https://gitea.example.com:3000/owner/app/pulls/8/',
      {
        host: 'gitea.example.com:3000',
        repo: 'owner/app',
        kind: 'pr',
        number: 8,
        form: 'gitea',
      },
    ],
    [
      'https://forgejo.example.org/owner/app/issues/2/files?x=1#hash',
      {
        host: 'forgejo.example.org',
        repo: 'owner/app',
        kind: 'issue',
        number: 2,
        form: 'issues',
      },
    ],
  ])('parses %s', (url, expected) => {
    expect(parseForgeItemUrl(url)).toEqual(expected)
  })

  it.each([
    'not a url',
    'https://github.com/acme/app/issues/7x',
    'https://github.com/group/sub/app/-/issues/1',
    'https://gitlab.com/-/issues/1',
    'https://gitlab.com/group/-/issues/1',
    'https://gitlab.com/group/sub/app/-/issues/',
    'https://gitlab.com/group/sub/app/-/issues/1x',
    'https://codeberg.org/owner/app/issues/1x',
    'https://codeberg.org/owner/app/pulls/',
    'https://codeberg.org/group/sub/app/issues/1',
    'https://codeberg.org/owner/app/pull/1',
    'https://gitlab.com/group/sub/app/plain/issues/1',
  ])('rejects %s', url => {
    expect(parseForgeItemUrl(url)).toBeNull()
  })
})

describe('githubLinkRepoArg', () => {
  const link = (repo: string) => ({ repo, kind: 'pr' as const, number: 1 })
  const remotes = [
    { name: 'fork', url: 'https://github.com/me/app.git' },
    { name: 'origin', url: 'https://github.com/Acme/App' },
  ]

  it('omits repo for the primary (origin) remote, case-insensitively', () => {
    expect(githubLinkRepoArg(link('acme/app'), remotes)).toBeUndefined()
  })

  it('passes the repo of another remote', () => {
    expect(githubLinkRepoArg(link('me/app'), remotes)).toBe('me/app')
  })

  it('returns null when no remote matches', () => {
    expect(githubLinkRepoArg(link('other/lib'), remotes)).toBeNull()
  })
})

describe('forgeLinkRepoArg', () => {
  const parse = (url: string) => {
    const link = parseForgeItemUrl(url)
    if (!link) throw new Error(`not a forge link: ${url}`)
    return link
  }

  it('matches a GitLab link on the origin repository, including nested groups', () => {
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/Group/Sub/App/-/merge_requests/4'),
        'gitlab',
        'gitlab.com',
        [{ name: 'origin', url: 'https://gitlab.com/group/sub/app.git' }]
      )
    ).toBeUndefined()
  })

  it('matches a self-hosted GitLab link with a port', () => {
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.example.com:8443/group/app/-/issues/7'),
        'gitlab',
        'gitlab.example.com',
        [
          {
            name: 'origin',
            url: 'https://gitlab.example.com:8443/group/app.git',
          },
        ]
      )
    ).toBeUndefined()
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.example.com/group/app/-/issues/7'),
        'gitlab',
        'gitlab.example.com',
        [
          {
            name: 'origin',
            url: 'https://gitlab.example.com:8443/group/app.git',
          },
        ]
      )
    ).toBeNull()
  })

  it('rejects a GitLab link to another repository, host or non-origin remote', () => {
    const remotes = [
      { name: 'origin', url: 'https://gitlab.com/group/app.git' },
      { name: 'mirror', url: 'https://gitlab.com/group/other.git' },
    ]
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/group/other/-/issues/1'),
        'gitlab',
        'gitlab.com',
        remotes
      )
    ).toBeNull()
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.example.com/group/app/-/issues/1'),
        'gitlab',
        'gitlab.com',
        remotes
      )
    ).toBeNull()
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/group/app/-/issues/1'),
        'gitlab',
        'gitlab.com',
        [{ name: 'origin', url: 'https://gitlab.com/group/other.git' }]
      )
    ).toBeNull()
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/group/app/-/issues/1'),
        'gitlab',
        'gitlab.com',
        [{ name: 'fork', url: 'https://gitlab.com/group/app.git' }]
      )
    ).toBeNull()
  })

  it('rejects a GitLab link in a GitHub project and a Gitea link in a GitLab project', () => {
    const gitlabRemotes = [
      { name: 'origin', url: 'https://gitlab.com/group/app.git' },
    ]
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/group/app/-/issues/1'),
        'github',
        'github.com',
        gitlabRemotes
      )
    ).toBeNull()
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/group/app/issues/1'),
        'gitlab',
        'gitlab.com',
        gitlabRemotes
      )
    ).toBeNull()
    expect(
      forgeLinkRepoArg(
        parse('https://gitlab.com/group/app/-/issues/1'),
        'gitea',
        'gitlab.com',
        gitlabRemotes
      )
    ).toBeNull()
  })

  it('matches Gitea, Forgejo and Codeberg links on the origin repository', () => {
    expect(
      forgeLinkRepoArg(
        parse('https://codeberg.org/owner/app/pulls/8'),
        'gitea',
        'codeberg.org',
        [{ name: 'origin', url: 'https://codeberg.org/owner/app.git' }]
      )
    ).toBeUndefined()
    expect(
      forgeLinkRepoArg(
        parse('https://forgejo.example.org/owner/app/issues/3'),
        'gitea',
        'forgejo.example.org',
        [{ name: 'origin', url: 'git@forgejo.example.org:owner/app.git' }]
      )
    ).toBeUndefined()
    expect(
      forgeLinkRepoArg(
        parse('https://gitea.local:3000/owner/app/pulls/2'),
        'gitea',
        'gitea.local:3000',
        [{ name: 'origin', url: 'http://gitea.local:3000/owner/app.git' }]
      )
    ).toBeUndefined()
    expect(
      forgeLinkRepoArg(
        parse('https://codeberg.org/owner/other/issues/3'),
        'gitea',
        'codeberg.org',
        [{ name: 'origin', url: 'https://codeberg.org/owner/app.git' }]
      )
    ).toBeNull()
    expect(
      forgeLinkRepoArg(
        parse('https://gitea.example.com/owner/app/issues/3'),
        'gitea',
        'codeberg.org',
        [{ name: 'origin', url: 'https://codeberg.org/owner/app.git' }]
      )
    ).toBeNull()
  })

  it('keeps GitHub matching on github.com, including another remote', () => {
    const remotes = [
      { name: 'origin', url: 'https://github.com/acme/app.git' },
      { name: 'fork', url: 'https://github.com/me/app.git' },
    ]
    expect(
      forgeLinkRepoArg(
        parse('https://github.com/acme/app/issues/7'),
        'github',
        'github.com',
        remotes
      )
    ).toBeUndefined()
    expect(
      forgeLinkRepoArg(
        parse('https://github.com/me/app/pull/9'),
        'github',
        'github.com',
        remotes
      )
    ).toBe('me/app')
    expect(
      forgeLinkRepoArg(
        parse('https://github.com/other/lib/issues/3'),
        'github',
        'github.com',
        remotes
      )
    ).toBeNull()
  })
})
