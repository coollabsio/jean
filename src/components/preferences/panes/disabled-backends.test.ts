import { describe, expect, it } from 'vitest'
import { toggleBackendPatch } from './disabled-backends'

describe('toggleBackendPatch', () => {
  it('disables a backend and moves the default to an enabled one', () => {
    expect(
      toggleBackendPatch('claude', false, [], 'claude', ['claude', 'codex'])
    ).toEqual({ disabled_backends: ['claude'], default_backend: 'codex' })
  })

  it('keeps the default when it is another backend', () => {
    expect(
      toggleBackendPatch('codex', false, ['pi'], 'claude', ['claude', 'codex'])
    ).toEqual({ disabled_backends: ['pi', 'codex'] })
  })

  it('keeps the default when no other backend is installed', () => {
    expect(
      toggleBackendPatch('claude', false, [], 'claude', ['claude'])
    ).toEqual({ disabled_backends: ['claude'] })
  })

  it('enables a backend without duplicates', () => {
    expect(
      toggleBackendPatch('codex', true, ['codex', 'pi'], 'claude', ['claude'])
    ).toEqual({ disabled_backends: ['pi'] })
    expect(
      toggleBackendPatch('codex', false, ['codex'], 'claude', ['claude'])
    ).toEqual({ disabled_backends: ['codex'] })
  })
})
