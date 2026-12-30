import { describe, expect, it } from 'vitest'
import {
  buildMagicColumns,
  isCustomMagicOption,
  isMagicOptionUnavailable,
  resolveIssueInvestigateType,
} from './magic-options'

describe('buildMagicColumns', () => {
  it('has no Custom section without custom commands', () => {
    const columns = buildMagicColumns(false)
    expect(columns.all.map(section => section.header)).not.toContain('Custom')
    expect(
      columns.all.some(section =>
        section.options.some(option => isCustomMagicOption(option.id))
      )
    ).toBe(false)
  })

  it('adds custom commands as the last section of the right column', () => {
    const columns = buildMagicColumns(false, [
      { id: 'lint', name: 'Lint', source: 'jean_json' },
      { id: 'docs', name: 'Docs' },
    ])
    const custom = columns.right.at(-1)
    expect(custom?.header).toBe('Custom')
    expect(columns.all.at(-1)).toBe(custom)
    expect(custom?.options).toMatchObject([
      { id: 'custom:lint', label: 'Lint', key: '1', source: 'jean_json' },
      { id: 'custom:docs', label: 'Docs', key: '2' },
    ])
  })

  it('gives digit keys to the first nine commands only', () => {
    const commands = Array.from({ length: 11 }, (_, i) => ({
      id: `c${i}`,
      name: `Command ${i}`,
    }))
    const keys = buildMagicColumns(true, commands)
      .right.at(-1)
      ?.options.map(option => option.key)
    expect(keys).toEqual(['1', '2', '3', '4', '5', '6', '7', '8', '9', '', ''])
  })

  it('shows release notes for GitHub projects', () => {
    const columns = buildMagicColumns(false, [], { isGitHub: true })
    expect(
      columns.all.flatMap(section => section.options).map(option => option.id)
    ).toContain('release-notes')
  })

  it('hides release notes for GitLab projects and keeps the other actions', () => {
    const columns = buildMagicColumns(false, [], { isGitHub: false })
    const ids = columns.all
      .flatMap(section => section.options)
      .map(option => option.id)
    expect(ids).not.toContain('release-notes')
    expect(ids).toContain('pre-release-review')
    expect(ids).toContain('update-pr')
  })
})

describe('Investigate Issue with Orbit tasks', () => {
  const none = {
    hasOpenPr: false,
    hasIssueContexts: false,
    hasSentryContexts: false,
    hasPrContexts: false,
    hasAdvisoryContexts: false,
  }

  it('is available when only Orbit tasks are loaded', () => {
    expect(isMagicOptionUnavailable('investigate-issue', none)).toBe(true)
    expect(
      isMagicOptionUnavailable('investigate-issue', {
        ...none,
        hasOrbitContexts: true,
      })
    ).toBe(false)
  })

  it('prefers GitHub issues, then Sentry issues, then Orbit tasks', () => {
    expect(
      resolveIssueInvestigateType({ ...none, hasOrbitContexts: true })
    ).toBe('orbit-task')
    expect(
      resolveIssueInvestigateType({
        ...none,
        hasSentryContexts: true,
        hasOrbitContexts: true,
      })
    ).toBe('sentry-issue')
    expect(
      resolveIssueInvestigateType({
        ...none,
        hasIssueContexts: true,
        hasOrbitContexts: true,
      })
    ).toBe('issue')
  })
})
