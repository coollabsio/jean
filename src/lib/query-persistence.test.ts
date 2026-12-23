import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import {
  persistQueryClientRestore,
  persistQueryClientSave,
  type PersistedClient,
} from '@tanstack/react-query-persist-client'

const idb = vi.hoisted(() => new Map<string, unknown>())
vi.mock('idb-keyval', () => ({
  get: async (key: string) => idb.get(key),
  set: async (key: string, value: unknown) => {
    idb.set(key, structuredClone(value))
  },
  del: async (key: string) => {
    idb.delete(key)
  },
}))

import {
  clearPersistedQueryCache,
  queryCacheStorageKey,
  queryPersistOptions,
} from './query-persistence'

const LOCAL_KEY = 'jean-query-cache:local'

async function save(queryClient: QueryClient) {
  const { persister, buster, dehydrateOptions } = queryPersistOptions()
  await persistQueryClientSave({
    queryClient,
    persister,
    buster,
    dehydrateOptions,
  })
  return idb.get(LOCAL_KEY) as PersistedClient
}

function storedData(client: PersistedClient) {
  return new Map(
    client.clientState.queries.map(query => [
      JSON.stringify(query.queryKey),
      query.state.data,
    ])
  )
}

describe('query cache persistence', () => {
  beforeEach(() => {
    idb.clear()
    localStorage.clear()
  })

  it('stores only the startup lists, never session messages', async () => {
    const queryClient = new QueryClient()
    queryClient.setQueryData(['projects', 'list'], [{ id: 'p1' }])
    queryClient.setQueryData(['projects', 'worktrees', 'p1'], [{ id: 'w1' }])
    queryClient.setQueryData(['projects', 'bootstrap', 'p1'], [{ id: 'w1' }])
    queryClient.setQueryData(['chat', 'sessions', 'w1'], { sessions: [] })
    queryClient.setQueryData(['chat', 'sessions', 'w1', 'with-counts'], {
      sessions: [],
    })
    queryClient.setQueryData(['preferences'], { theme: 'dark' })
    queryClient.setQueryData(['ui-state'], { active_project_id: 'p1' })
    queryClient.setQueryData(['chat', 'session', 's1'], { messages: ['hi'] })
    queryClient.setQueryData(['projects', 'detail', 'p1'], { id: 'p1' })
    queryClient.setQueryData(['git-status', 'w1'], { dirty: true })
    // A failed query is not stored, even under a stored prefix.
    await queryClient
      .fetchQuery({
        queryKey: ['projects', 'worktrees', 'p2'],
        queryFn: () => Promise.reject(new Error('offline')),
        retry: false,
      })
      .catch(() => undefined)

    const stored = await save(queryClient)

    expect([...storedData(stored).keys()].sort()).toEqual(
      [
        '["chat","sessions","w1","with-counts"]',
        '["chat","sessions","w1"]',
        '["preferences"]',
        '["projects","bootstrap","p1"]',
        '["projects","list"]',
        '["projects","worktrees","p1"]',
        '["ui-state"]',
      ].sort()
    )
  })

  it('removes secrets from projects and preferences', async () => {
    const queryClient = new QueryClient()
    queryClient.setQueryData(
      ['projects', 'list'],
      [
        {
          id: 'p1',
          name: 'api',
          linear_api_key: 'lin_secret',
          sentry_auth_token: 'sntrys_secret',
          plane: { api_key: 'plane_secret', workspace_slug: 'acme' },
          orbit: { api_token: 'orb_secret', workspace_id: 'ws-1' },
        },
      ]
    )
    const preferences = {
      theme: 'dark',
      http_server_token: 'http_secret',
      linear_api_key: 'lin_secret',
      plane_api_key: 'plane_secret',
      orbit_api_token: 'orb_secret',
      sentry_auth_token: 'sntrys_secret',
      custom_cli_profiles: [
        {
          name: 'OpenRouter',
          settings_json: JSON.stringify({
            env: {
              ANTHROPIC_AUTH_TOKEN: 'or_secret',
              ANTHROPIC_API_KEY: 'sk_secret',
              ANTHROPIC_MODEL: 'openrouter/model',
            },
          }),
        },
        { name: 'Broken', settings_json: '{"env": {"API_KEY": "x_secret"' },
      ],
    }
    queryClient.setQueryData(['preferences'], preferences)
    queryClient.setQueryData(['preferences', 'server', 'remote-1'], preferences)

    const stored = await save(queryClient)

    expect(JSON.stringify(stored)).not.toMatch(/secret/)
    const data = storedData(stored)
    expect(data.get('["projects","list"]')).toEqual([
      {
        id: 'p1',
        name: 'api',
        plane: { workspace_slug: 'acme' },
        orbit: { workspace_id: 'ws-1' },
      },
    ])
    const storedPreferences = data.get('["preferences"]') as {
      theme: string
      custom_cli_profiles: [{ settings_json: string }]
    }
    expect(storedPreferences.theme).toBe('dark')
    expect(
      JSON.parse(storedPreferences.custom_cli_profiles[0].settings_json)
    ).toEqual({ env: { ANTHROPIC_MODEL: 'openrouter/model' } })
    // The live cache keeps the secrets.
    expect(queryClient.getQueryData(['preferences'])).toEqual(preferences)
  })

  it('restores the stored lists into a new client', async () => {
    const queryClient = new QueryClient()
    queryClient.setQueryData(['projects', 'list'], [{ id: 'p1' }])
    await save(queryClient)

    const restored = new QueryClient()
    const { persister, buster } = queryPersistOptions()
    await persistQueryClientRestore({
      queryClient: restored,
      persister,
      buster,
    })

    expect(restored.getQueryData(['projects', 'list'])).toEqual([{ id: 'p1' }])
  })

  it('deletes the stored cache and stops writing it after sign-out', async () => {
    const queryClient = new QueryClient()
    queryClient.setQueryData(['projects', 'list'], [{ id: 'p1' }])
    await save(queryClient)

    await clearPersistedQueryCache()
    expect(idb.has(LOCAL_KEY)).toBe(false)

    queryClient.setQueryData(['projects', 'list'], [{ id: 'p2' }])
    expect(await save(queryClient)).toBeUndefined()
  })
})

describe('queryCacheStorageKey', () => {
  it('keeps each server in its own cache', () => {
    const local = queryCacheStorageKey(null)
    const work = queryCacheStorageKey({ id: 'a', url: 'https://work:3456' })
    const home = queryCacheStorageKey({ id: 'b', url: 'https://home:3456' })
    const moved = queryCacheStorageKey({ id: 'a', url: 'https://other:3456' })

    expect(local).toBe('jean-query-cache:local')
    expect(new Set([local, work, home, moved]).size).toBe(4)
  })
})
