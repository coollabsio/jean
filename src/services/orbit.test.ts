import { describe, expect, it } from 'vitest'
import { orbitTaskLinkKey } from '@/types/orbit'
import { hasOrbitAccess, isOrbitAuthError } from './orbit'

describe('hasOrbitAccess', () => {
  it('needs a project and an API token', () => {
    expect(hasOrbitAccess(undefined, { orbit_api_token: 'orb_x' })).toBe(false)
    expect(hasOrbitAccess({ orbit: null }, { orbit_api_token: null })).toBe(
      false
    )
    expect(
      hasOrbitAccess({ orbit: { api_token: '  ' } }, { orbit_api_token: '' })
    ).toBe(false)
  })

  it('accepts a project token or a global token', () => {
    expect(hasOrbitAccess({ orbit: { api_token: 'orb_x' } }, undefined)).toBe(
      true
    )
    expect(hasOrbitAccess({ orbit: null }, { orbit_api_token: 'orb_x' })).toBe(
      true
    )
  })

  it('accepts a redacted global token from a remote server', () => {
    expect(
      hasOrbitAccess({ orbit: null }, { orbit_api_token_configured: true })
    ).toBe(true)
  })
})

describe('isOrbitAuthError', () => {
  it('matches the backend token errors', () => {
    expect(
      isOrbitAuthError(
        new Error(
          'No Orbit API token configured. Add one in Settings → Integrations.'
        )
      )
    ).toBe(true)
    expect(
      isOrbitAuthError(
        'Orbit API token is invalid or expired. Update it in Settings → Integrations.'
      )
    ).toBe(true)
    expect(
      isOrbitAuthError(
        new Error('Orbit API token has no access to this workspace or project.')
      )
    ).toBe(true)
  })

  it('does not match other Orbit errors', () => {
    expect(isOrbitAuthError(null)).toBe(false)
    expect(
      isOrbitAuthError(new Error('Orbit rate limit reached. Try again in 5 s.'))
    ).toBe(false)
    expect(
      isOrbitAuthError(
        'Could not connect to Orbit at https://orbit.example.com: refused'
      )
    ).toBe(false)
  })
})

describe('orbitTaskLinkKey', () => {
  it('differs between workspaces and instances for the same task', () => {
    const base = {
      instanceUrl: 'https://app.orbit.so',
      workspaceId: 'ws-1',
      taskId: 't-1',
    }
    expect(orbitTaskLinkKey(base)).not.toBe(
      orbitTaskLinkKey({ ...base, workspaceId: 'ws-2' })
    )
    expect(orbitTaskLinkKey(base)).not.toBe(
      orbitTaskLinkKey({ ...base, instanceUrl: 'https://orbit.example.com' })
    )
  })

  it('keeps base path case distinct', () => {
    const base = { workspaceId: 'ws-1', taskId: 't-1' }
    expect(
      orbitTaskLinkKey({ ...base, instanceUrl: 'https://example.com/Orbit' })
    ).not.toBe(
      orbitTaskLinkKey({ ...base, instanceUrl: 'https://example.com/orbit' })
    )
  })

  it('ignores ID case and a trailing slash', () => {
    expect(
      orbitTaskLinkKey({
        instanceUrl: 'https://app.orbit.so/',
        workspaceId: 'WS-1',
        taskId: 'T-1',
      })
    ).toBe(
      orbitTaskLinkKey({
        instanceUrl: 'https://app.orbit.so',
        workspaceId: 'ws-1',
        taskId: 't-1',
      })
    )
  })
})
