import { describe, expect, it, vi } from 'vitest'
import {
  supportedReasoningLevel,
  MODEL_CATALOG_URL,
  clearCachedModelCatalog,
  fetchModelCatalog,
  getCatalogDefaultModelOptions,
  getCatalogModelFastInfo,
  getCatalogModelOptions,
  getCatalogModelReasoning,
  readCachedModelCatalog,
  type ModelCatalog,
} from './model-catalog'

function createStorage() {
  const store = new Map<string, string>()
  return {
    getItem: vi.fn((key: string) => store.get(key) ?? null),
    setItem: vi.fn((key: string, value: string) => {
      store.set(key, value)
    }),
    removeItem: vi.fn((key: string) => {
      store.delete(key)
    }),
  } satisfies Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
}

describe('model catalog', () => {
  it('fetches the GitHub CDN catalog without HTTP cache and caches it', async () => {
    const storage = createStorage()
    const fetchImpl = vi.fn(
      async (
        url: Parameters<typeof fetch>[0],
        init?: Parameters<typeof fetch>[1]
      ) => {
        expect(String(url)).toBe(MODEL_CATALOG_URL)
        expect(init?.cache).toBe('no-store')
        return new Response(
          JSON.stringify({
            version: 1,
            updated_at: '2026-06-09T00:00:00Z',
            defaults: { claude: 'claude-fable-5', codex: 'gpt-5.5' },
            backends: {
              claude: {
                models: [
                  {
                    id: 'claude-fable-5',
                    label: 'Claude Fable 5',
                    supports_fast: false,
                  },
                ],
              },
              codex: {
                models: [
                  {
                    id: 'gpt-5.5',
                    label: 'GPT 5.5',
                    fast_id: 'gpt-5.5-fast',
                    supports_fast: true,
                  },
                ],
              },
            },
          }),
          { status: 200 }
        )
      }
    )

    const catalog = await fetchModelCatalog({ fetchImpl, storage })

    expect(getCatalogModelOptions(catalog, 'claude')).toContainEqual({
      value: 'claude-fable-5',
      label: 'Claude Fable 5',
    })
    expect(getCatalogDefaultModelOptions(catalog, 'codex')).toEqual([
      { value: 'gpt-5.5', label: 'GPT 5.5' },
      { value: 'gpt-5.5-fast', label: 'GPT 5.5 Fast' },
    ])
    expect(getCatalogModelFastInfo(catalog, 'codex', 'gpt-5.5')).toEqual({
      supportsFast: true,
      isFast: false,
      baseModel: 'gpt-5.5',
      fastModel: 'gpt-5.5-fast',
    })
    expect(readCachedModelCatalog(storage)?.defaults.claude).toBe(
      'claude-fable-5'
    )
  })

  it('cache-busts the CDN URL when explicitly refreshing the catalog', async () => {
    const storage = createStorage()
    const fetchImpl = vi.fn(
      async (
        url: Parameters<typeof fetch>[0],
        init?: Parameters<typeof fetch>[1]
      ) => {
        const parsedUrl = new URL(String(url))
        expect(`${parsedUrl.origin}${parsedUrl.pathname}`).toBe(
          MODEL_CATALOG_URL
        )
        expect(parsedUrl.searchParams.get('t')).toMatch(/^\d+$/)
        expect(init?.cache).toBe('no-store')

        return new Response(
          JSON.stringify({
            version: 1,
            updated_at: '2026-06-10T00:00:00Z',
            defaults: { claude: 'claude-fresh' },
            backends: {
              claude: {
                models: [{ id: 'claude-fresh', label: 'Claude Fresh' }],
              },
            },
          }),
          { status: 200 }
        )
      }
    )

    const catalog = await fetchModelCatalog({
      fetchImpl,
      storage,
      cacheBust: true,
    })

    expect(getCatalogModelOptions(catalog, 'claude')).toContainEqual({
      value: 'claude-fresh',
      label: 'Claude Fresh',
    })
  })

  it('returns the previously fetched catalog when the network fetch fails', async () => {
    const storage = createStorage()
    await fetchModelCatalog({
      storage,
      fetchImpl: vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              version: 1,
              updated_at: '2026-06-09T00:00:00Z',
              defaults: { claude: 'claude-fable-5', codex: 'gpt-5.5' },
              backends: {
                claude: {
                  models: [{ id: 'claude-fable-5', label: 'Claude Fable 5' }],
                },
                codex: { models: [{ id: 'gpt-5.5', label: 'GPT 5.5' }] },
              },
            }),
            { status: 200 }
          )
      ),
    })

    const catalog = await fetchModelCatalog({
      storage,
      fetchImpl: vi.fn(async () => {
        throw new Error('offline')
      }),
    })

    expect(getCatalogModelOptions(catalog, 'claude')).toContainEqual({
      value: 'claude-fable-5',
      label: 'Claude Fable 5',
    })
  })

  it('sorts Claude catalog models by version number, newest first', () => {
    const catalog: ModelCatalog = {
      version: 1,
      updated_at: '2026-09-28T00:00:00Z',
      defaults: {},
      backends: {
        claude: {
          models: [
            { id: 'claude-fable-5-1', label: 'Claude Fable 5.1' },
            { id: 'claude-fable-5', label: 'Claude Fable 5' },
            { id: 'claude-opus-5-5', label: 'Claude Opus 5.5' },
            { id: 'haiku', label: 'Claude Haiku' },
            { id: 'claude-opus-4-8', label: 'Claude Opus 4.8' },
            { id: 'claude-sonnet-5-5', label: 'Claude Sonnet 5.5' },
          ],
        },
      },
    }

    const values = getCatalogModelOptions(catalog, 'claude').map(
      option => option.value
    )
    const expectedOrder = [
      'claude-opus-5-6',
      'claude-sonnet-5-6',
      'claude-opus-5-5',
      'claude-sonnet-5-5',
      'claude-fable-5-1',
      'claude-fable-5',
      'claude-opus-4-8',
      'haiku',
    ]
    const positions = expectedOrder.map(model => values.indexOf(model))
    expect(positions.every(position => position >= 0)).toBe(true)
    expect(positions).toEqual([...positions].sort((a, b) => a - b))
  })

  it('keeps bundled Claude models that a stale CDN catalog omits', () => {
    // Regression: the CDN file is hand-maintained and can lag a release. A
    // Claude model shipped in this build must still reach the picker.
    const catalog: ModelCatalog = {
      version: 1,
      updated_at: '2026-10-27T00:00:00Z',
      defaults: {},
      backends: {
        claude: {
          models: [{ id: 'claude-fable-5-1', label: 'Claude Fable 5.1' }],
        },
      },
    }

    expect(getCatalogModelOptions(catalog, 'claude')).toContainEqual({
      value: 'claude-fable-5-2',
      label: 'Claude Fable 5.2',
    })
  })

  it('lets the CDN hide a bundled Claude model explicitly', () => {
    const catalog: ModelCatalog = {
      version: 1,
      updated_at: '2026-10-27T00:00:00Z',
      defaults: {},
      backends: {
        claude: {
          models: [
            { id: 'claude-fable-5-2', label: 'Claude Fable 5.2', hidden: true },
          ],
        },
      },
    }

    expect(
      getCatalogModelOptions(catalog, 'claude').map(option => option.value)
    ).not.toContain('claude-fable-5-2')
  })

  it('falls back to bundled models when neither fetch nor cache is available', async () => {
    const storage = createStorage()
    clearCachedModelCatalog(storage)

    const catalog = await fetchModelCatalog({
      storage,
      fetchImpl: vi.fn(async () => {
        throw new Error('offline')
      }),
    })

    expect(getCatalogModelOptions(catalog, 'claude')).toEqual(
      expect.arrayContaining([
        { value: 'claude-fable-5-1', label: 'Claude Fable 5.1' },
        { value: 'claude-opus-5-5', label: 'Claude Opus 5.5' },
        { value: 'claude-opus-4-8[1m]', label: 'Claude Opus 4.8 (1M)' },
      ])
    )
    expect(getCatalogModelOptions(catalog, 'codex')).toContainEqual({
      value: 'gpt-5.5',
      label: 'GPT 5.5',
    })
  })

  it('uses Codex native Ultra effort for bundled GPT 5.6 Sol and Terra', () => {
    for (const model of ['gpt-5.6-sol', 'gpt-5.6-terra']) {
      const reasoning = getCatalogModelReasoning(null, 'codex', model)

      expect(reasoning?.default).toBe('medium')
      expect(reasoning?.levels.map(level => level.value)).toEqual([
        'low',
        'medium',
        'high',
        'xhigh',
        'max',
        'ultra',
      ])
    }
  })

  it('offers Codex Persistent effort only for GPT 6.3 Astra, from any catalog source', () => {
    const remote = {
      version: 1,
      backends: {
        codex: {
          models: [
            {
              id: 'gpt-6.3-astra',
              label: 'GPT 6.3 Astra',
              fast_id: 'gpt-6.3-astra-fast',
              reasoning: {
                type: 'effort' as const,
                default: 'medium',
                levels: [{ value: 'high', label: 'High', description: '' }],
              },
            },
          ],
        },
      },
    } as unknown as ModelCatalog
    for (const [catalog, model] of [
      [null, 'gpt-6.3-astra'],
      [null, 'gpt-6.3-astra-fast'],
      [remote, 'gpt-6.3-astra'],
      [remote, 'gpt-6.3-astra-fast'],
    ] as const) {
      const values = getCatalogModelReasoning(
        catalog,
        'codex',
        model
      )?.levels.map(level => level.value)
      expect(values?.at(-1)).toBe('persistent')
      expect(values?.filter(value => value === 'persistent')).toHaveLength(1)
    }
    for (const model of ['gpt-6.2-astra', 'gpt-6-astra']) {
      expect(
        getCatalogModelReasoning(null, 'codex', model)?.levels.map(
          level => level.value
        )
      ).not.toContain('persistent')
    }
  })

  it('uses the documented effort levels for bundled GPT 6 Astra', () => {
    const reasoning = getCatalogModelReasoning(null, 'codex', 'gpt-6-astra')

    expect(reasoning?.default).toBe('medium')
    expect(reasoning?.levels.map(level => level.value)).toEqual([
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
      'ultra',
    ])
  })

  it('uses the documented effort levels for bundled GPT 6 Sol', () => {
    for (const model of [
      'gpt-6-sol',
      'gpt-6.1-sol',
      'gpt-6.1-terra',
      'gpt-6.2-sol',
      'gpt-6.2-astra',
    ]) {
      const reasoning = getCatalogModelReasoning(null, 'codex', model)

      expect(reasoning?.default).toBe('medium')
      expect(reasoning?.levels.map(level => level.value)).toEqual([
        'low',
        'medium',
        'high',
        'xhigh',
        'max',
        'ultra',
      ])
    }
  })

  it('exposes fast mode for bundled GPT 6 models', () => {
    for (const model of [
      'gpt-6.3-astra',
      'gpt-6.2-sol',
      'gpt-6.2-astra',
      'gpt-6.1-sol',
      'gpt-6.1-terra',
      'gpt-6-astra',
      'gpt-6-sol',
      'gpt-6-luna',
    ]) {
      expect(getCatalogModelFastInfo(null, 'codex', model)).toEqual({
        supportsFast: true,
        isFast: false,
        baseModel: model,
        fastModel: `${model}-fast`,
      })
    }
  })

  it('does not expose Ultra effort for bundled GPT 6 Luna', () => {
    const reasoning = getCatalogModelReasoning(null, 'codex', 'gpt-6-luna')

    expect(reasoning?.default).toBe('medium')
    expect(reasoning?.levels.map(level => level.value)).toEqual([
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
    ])
  })

  it('does not expose Ultra effort for bundled GPT 5.6 Luna', () => {
    const reasoning = getCatalogModelReasoning(null, 'codex', 'gpt-5.6-luna')

    expect(reasoning?.default).toBe('medium')
    expect(reasoning?.levels.map(level => level.value)).toEqual([
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
    ])
  })

  it('loads model reasoning capabilities and arbitrary levels from the CDN', async () => {
    const catalog = await fetchModelCatalog({
      storage: createStorage(),
      fetchImpl: vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              version: 1,
              updated_at: '2026-07-10T00:00:00Z',
              defaults: { codex: 'gpt-5.6-sol' },
              backends: {
                codex: {
                  models: [
                    {
                      id: 'gpt-5.6-sol',
                      label: 'GPT 5.6 Sol',
                      fast_id: 'gpt-5.6-sol-fast',
                      reasoning: {
                        type: 'effort',
                        default: 'medium',
                        levels: [
                          { value: 'low', label: 'Low' },
                          { value: 'medium', label: 'Medium' },
                          {
                            value: 'ultra',
                            label: 'Ultra',
                            description: 'Automatic delegation',
                          },
                        ],
                      },
                    },
                  ],
                },
              },
            }),
            { status: 200 }
          )
      ),
    })

    expect(
      getCatalogModelReasoning(catalog, 'codex', 'gpt-5.6-sol-fast')
    ).toEqual({
      type: 'effort',
      default: 'medium',
      levels: [
        { value: 'low', label: 'Low' },
        { value: 'medium', label: 'Medium' },
        {
          value: 'ultra',
          label: 'Ultra',
          description: 'Automatic delegation',
        },
      ],
    })
  })

  it('accepts catalog models and reasoning metadata for every Jean backend', async () => {
    const catalog = await fetchModelCatalog({
      storage: createStorage(),
      fetchImpl: vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              version: 1,
              updated_at: '2026-07-10T00:00:00Z',
              defaults: { grok: 'grok/future' },
              backends: {
                grok: {
                  models: [
                    {
                      id: 'grok/future',
                      label: 'Grok Future',
                      reasoning: {
                        type: 'effort',
                        default: 'medium',
                        levels: [{ value: 'medium', label: 'Medium' }],
                      },
                    },
                  ],
                },
              },
            }),
            { status: 200 }
          )
      ),
    })

    expect(getCatalogModelOptions(catalog, 'grok')).toEqual([
      { value: 'grok/future', label: 'Grok Future' },
    ])
    expect(getCatalogModelReasoning(catalog, 'grok', 'grok/future')?.type).toBe(
      'effort'
    )
  })

  it('ignores invalid reasoning metadata without rejecting the model', async () => {
    const catalog = await fetchModelCatalog({
      storage: createStorage(),
      fetchImpl: vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              version: 1,
              updated_at: '2026-07-10T00:00:00Z',
              defaults: { claude: 'claude-invalid' },
              backends: {
                claude: {
                  models: [
                    {
                      id: 'claude-invalid',
                      label: 'Claude Invalid',
                      reasoning: {
                        type: 'thinking',
                        default: 'missing',
                        levels: [{ value: 'think', label: 'Think' }],
                      },
                    },
                  ],
                },
              },
            }),
            { status: 200 }
          )
      ),
    })

    expect(getCatalogModelOptions(catalog, 'claude')).toContainEqual({
      value: 'claude-invalid',
      label: 'Claude Invalid',
    })
    expect(
      getCatalogModelReasoning(catalog, 'claude', 'claude-invalid')
    ).toBeUndefined()
  })
})

describe('supportedReasoningLevel', () => {
  const effort = {
    type: 'effort' as const,
    default: 'high',
    levels: [
      { value: 'low', label: 'Low' },
      { value: 'high', label: 'High' },
    ],
  }

  it('keeps a supported level', () => {
    expect(supportedReasoningLevel(effort, 'gpt', 'effort', 'low')).toBe('low')
  })

  it('falls back to the model default for an unsupported level', () => {
    expect(supportedReasoningLevel(effort, 'gpt', 'effort', 'max')).toBe('high')
  })

  it('leaves the other reasoning kind unchanged', () => {
    expect(
      supportedReasoningLevel(effort, 'gpt', 'thinking', 'ultrathink')
    ).toBe('ultrathink')
  })

  it('keeps any level when the model has no reasoning data', () => {
    expect(supportedReasoningLevel(undefined, 'gpt', 'effort', 'max')).toBe(
      'max'
    )
  })

  it('allows adaptive only for Antigravity models', () => {
    expect(
      supportedReasoningLevel(
        effort,
        'antigravity/gemini',
        'effort',
        'adaptive'
      )
    ).toBe('adaptive')
    expect(supportedReasoningLevel(effort, 'gpt', 'effort', 'adaptive')).toBe(
      'high'
    )
  })
})
