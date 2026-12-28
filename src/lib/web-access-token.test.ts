import { describe, expect, it } from 'vitest'
import { defaultPreferences, type AppPreferences } from '@/types/preferences'
import { needsTokenRegeneration } from './web-access-token'

const prefs = (patch: Partial<AppPreferences>): AppPreferences => ({
  ...defaultPreferences,
  http_server_token_exposed: true,
  ...patch,
})

describe('needsTokenRegeneration', () => {
  it('asks when the exposed token can be reached from the network', () => {
    expect(
      needsTokenRegeneration(prefs({ http_server_bind_host: '100.64.0.1' }))
    ).toBe(true)
    expect(
      needsTokenRegeneration(prefs({ http_server_localhost_only: false }))
    ).toBe(true)
  })

  it('does not ask on localhost only, without a token, or when not exposed', () => {
    expect(needsTokenRegeneration(prefs({}))).toBe(false)
    expect(
      needsTokenRegeneration(prefs({ http_server_bind_host: 'localhost' }))
    ).toBe(false)
    expect(
      needsTokenRegeneration(
        prefs({
          http_server_bind_host: '0.0.0.0',
          http_server_token_required: false,
        })
      )
    ).toBe(false)
    expect(
      needsTokenRegeneration(
        prefs({
          http_server_bind_host: '0.0.0.0',
          http_server_token_exposed: false,
        })
      )
    ).toBe(false)
    expect(needsTokenRegeneration(undefined)).toBe(false)
  })
})
