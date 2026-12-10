import { QueryClient } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { skillQueries, skillQueryKeys } from './skills'

const { mockInvoke, mockInvokeForOptionalServer } = vi.hoisted(() => ({
  mockInvoke: vi.fn(),
  mockInvokeForOptionalServer: vi.fn(),
}))
vi.mock('@/lib/transport', () => ({
  invoke: mockInvoke,
  invokeForOptionalServer: mockInvokeForOptionalServer,
}))
vi.mock('@/services/projects', () => ({ isTauri: () => true }))

describe('skillQueryKeys', () => {
  it('defines skill cache keys for every Jean AI backend with skills', () => {
    expect(skillQueryKeys.codexSkills('worktree-1', '/repo')).toEqual([
      'cli-skills',
      'codex',
      'skills',
      '/repo',
      'worktree-1',
    ])
    expect(skillQueryKeys.opencodeSkills()).toEqual([
      'cli-skills',
      'opencode',
      'skills',
      'local',
    ])
    expect(skillQueryKeys.cursorSkills('srv:wt-1')).toEqual([
      'cli-skills',
      'cursor',
      'skills',
      'srv',
    ])
  })
})

describe('server-wide skill lists', () => {
  let queryClient: QueryClient

  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue([])
    mockInvokeForOptionalServer.mockResolvedValue([{ name: 'remote' }])
    queryClient = new QueryClient()
  })

  afterEach(() => vi.unstubAllGlobals())

  it("asks the worktree's server", async () => {
    const skills = await queryClient.fetchQuery(
      skillQueries.opencodeSkills('srv:wt-1')
    )

    expect(mockInvokeForOptionalServer).toHaveBeenCalledWith(
      'srv',
      'list_opencode_skills'
    )
    expect(skills).toEqual([{ name: 'remote' }])
  })

  it('keeps the active transport for a local worktree', async () => {
    await queryClient.fetchQuery(skillQueries.pluginSkills('wt-1'))

    expect(mockInvokeForOptionalServer).toHaveBeenCalledWith(
      undefined,
      'list_plugin_skills'
    )
  })

  it('caches each server separately', async () => {
    await queryClient.fetchQuery(skillQueries.piSkills('a:wt-1'))
    await queryClient.fetchQuery(skillQueries.piSkills('b:wt-2'))

    expect(mockInvokeForOptionalServer.mock.calls.map(call => call[0])).toEqual(
      ['a', 'b']
    )
  })

  it('returns no skills without a worktree in the phone app', async () => {
    vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 JeanMobile/1.0' })

    const lists = await Promise.all([
      queryClient.fetchQuery(skillQueries.grokSkills(null)),
      queryClient.fetchQuery(skillQueries.claudeSkills(null, null)),
    ])

    expect(lists).toEqual([[], []])
    expect(mockInvoke).not.toHaveBeenCalled()
    expect(mockInvokeForOptionalServer).not.toHaveBeenCalled()
  })
})
