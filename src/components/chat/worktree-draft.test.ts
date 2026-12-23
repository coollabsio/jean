import { describe, expect, it } from 'vitest'
import {
  canServerStartDraftPrompt,
  draftBaseBranchOptions,
  resolveDraftBackend,
  resolveDraftExecutionMode,
} from './worktree-draft'

describe('resolveDraftExecutionMode', () => {
  it('keeps plan and yolo defaults and falls back to build', () => {
    expect(resolveDraftExecutionMode('plan')).toBe('plan')
    expect(resolveDraftExecutionMode('yolo')).toBe('yolo')
    expect(resolveDraftExecutionMode('build')).toBe('build')
    expect(resolveDraftExecutionMode(undefined)).toBe('supervised')
    expect(resolveDraftExecutionMode('supervised')).toBe('supervised')
    expect(resolveDraftExecutionMode('other')).toBe('build')
  })
})

describe('resolveDraftBackend', () => {
  it('prefers the project default, then the server default', () => {
    expect(resolveDraftBackend('codex', 'claude', ['claude', 'codex'])).toBe(
      'codex'
    )
    expect(resolveDraftBackend(null, 'pi', ['pi'])).toBe('pi')
    expect(resolveDraftBackend(null, undefined, [])).toBe('claude')
  })

  it('falls back to an installed backend on the target server', () => {
    expect(resolveDraftBackend('codex', 'claude', ['opencode'])).toBe(
      'opencode'
    )
  })
})

describe('canServerStartDraftPrompt', () => {
  it('always allows the local server', () => {
    expect(canServerStartDraftPrompt('local', false, undefined)).toBe(true)
  })

  it('uses the target flag, else the server capability', () => {
    expect(canServerStartDraftPrompt('r1', false, 1)).toBe(false)
    expect(canServerStartDraftPrompt('r1', true, undefined)).toBe(true)
    expect(canServerStartDraftPrompt('r1', undefined, 1)).toBe(true)
    expect(canServerStartDraftPrompt('r1', undefined, undefined)).toBe(false)
  })
})

describe('draftBaseBranchOptions', () => {
  it('puts the default branch first and dedupes the rest', () => {
    expect(
      draftBaseBranchOptions(['feature', 'main', 'alpha', 'feature'], 'main')
    ).toEqual(['main', 'alpha', 'feature'])
    expect(draftBaseBranchOptions(['b', 'a'], undefined)).toEqual(['a', 'b'])
  })
})
