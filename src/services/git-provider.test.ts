import { describe, expect, it } from 'vitest'
import { parseGitProviderInfo, providerLabels } from './git-provider'
import { forgeCliFor, isForgeCliAuthError } from './forge-cli'

describe('git provider descriptors', () => {
  it('describes Gitea with pull request wording and the tea CLI', () => {
    const labels = providerLabels('gitea')
    expect(labels.name).toBe('Gitea')
    expect(labels.pullRequestsShort).toBe('PRs')
    expect(labels.signIn).toBe('Sign in to Gitea')
    expect(forgeCliFor('gitea')).toMatchObject({
      name: 'Gitea CLI',
      loginArgs: ['login', 'add'],
    })
  })

  it('keeps GitLab merge request wording and the glab CLI', () => {
    expect(providerLabels('gitlab').pullRequestsShort).toBe('MRs')
    expect(forgeCliFor('gitlab').name).toBe('GitLab CLI')
  })

  it('treats an unknown provider from the backend as GitHub', () => {
    expect(
      parseGitProviderInfo({
        provider: 'bitbucket' as never,
        host: 'bitbucket.org',
      })
    ).toEqual({ provider: 'github', host: 'bitbucket.org' })
    expect(
      parseGitProviderInfo({ provider: 'gitea', host: 'codeberg.org' })
    ).toEqual({ provider: 'gitea', host: 'codeberg.org' })
  })

  it("routes auth errors to the provider's CLI", () => {
    const teaError = new Error(
      "Gitea CLI not authenticated. Run 'tea login add'."
    )
    expect(isForgeCliAuthError('gitea', teaError)).toBe(true)
    expect(
      isForgeCliAuthError('gitea', new Error('repository not found'))
    ).toBe(false)
    expect(isForgeCliAuthError('github', 'GitHub CLI not authenticated')).toBe(
      true
    )
  })
})
