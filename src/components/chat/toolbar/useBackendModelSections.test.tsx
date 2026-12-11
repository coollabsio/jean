import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type * as ModelCatalogService from '@/services/model-catalog'
import type { Session } from '@/types/chat'
import { defaultPreferences, type CliBackend } from '@/types/preferences'
import { getModelImpliedBackend } from '@/lib/model-utils'
import { resolveSelectedModelForBackend } from '@/lib/session-defaults'
import { resolveSessionDebugDetails } from '@/lib/session-debug'
import { inferBackendFromModel } from '@/components/chat/message-settings-labels'
import { useBackendModelSections } from './useBackendModelSections'

// What `kiro-cli acp` reports: bare ids, the same `auto` other backends use.
const KIRO_CLI_MODELS = [
  { id: 'auto', label: 'Auto (task-routed)', isDefault: true },
  { id: 'claude-sonnet-4.6', label: 'Claude Sonnet 4.6' },
]
const OPENCODE_CLI_MODELS = ['opencode/auto', 'opencode/gpt-6.1-sol']
// What `list_copilot_models` returns: bare ids.
const COPILOT_CLI_MODELS = [
  { id: 'auto', label: 'Auto', isDefault: true },
  { id: 'gpt-5.3-codex', label: 'GPT-5.3-Codex' },
]

vi.mock('@/services/kiro-cli', () => ({
  useAvailableKiroModels: () => ({ data: KIRO_CLI_MODELS }),
}))

vi.mock('@/services/copilot-cli', () => ({
  useAvailableCopilotModels: () => ({ data: COPILOT_CLI_MODELS }),
}))

vi.mock('@/services/opencode-cli', () => ({
  useAvailableOpencodeModels: () => ({
    data: OPENCODE_CLI_MODELS,
    isError: false,
  }),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({ data: defaultPreferences }),
}))

vi.mock('@/services/model-catalog', async importOriginal => {
  const actual = await importOriginal<typeof ModelCatalogService>()
  return { ...actual, useModelCatalog: () => ({ data: undefined }) }
})

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

function renderSections() {
  const installedBackends: CliBackend[] = ['opencode', 'kiro']
  return renderHook(
    () =>
      useBackendModelSections({
        selectedBackend: 'kiro',
        selectedProvider: null,
        selectedModel: 'kiro/auto',
        installedBackends,
        customCliProfiles: [],
      }),
    { wrapper }
  ).result.current
}

function kiroPickerValue(label: string): string {
  const kiroSection = renderSections().find(
    section => section.backend === 'kiro'
  )
  const option = kiroSection?.options.find(item => item.label === label)
  if (!option) throw new Error(`Kiro section has no "${label}" option`)
  return option.value
}

describe('useBackendModelSections (Kiro)', () => {
  it('namespaces CLI-reported Kiro models under the Kiro section only', () => {
    const sections = renderSections()

    expect(sections.map(section => section.backend)).toEqual([
      'opencode',
      'kiro',
    ])
    expect(sections.find(section => section.backend === 'kiro')).toEqual({
      backend: 'kiro',
      label: 'Kiro (Beta)',
      options: [
        { value: 'kiro/auto', label: 'Auto (task-routed)' },
        { value: 'kiro/claude-sonnet-4.6', label: 'Claude Sonnet 4.6' },
      ],
    })
    const opencodeValues = sections
      .find(section => section.backend === 'opencode')
      ?.options.map(option => option.value)
    expect(opencodeValues).not.toContain('kiro/auto')
    expect(opencodeValues).not.toContain('auto')
  })

  // Regression for "Kiro - auto" snapping to "OpenCode - auto": ChatWindow
  // treats the model string as the definitive backend, so a session whose
  // persisted backend is still the previous one (the setSessionModel /
  // setSessionBackend race) must resolve to Kiro from the picked model alone.
  it('keeps a picked Kiro auto model on Kiro while the stored backend lags', () => {
    const picked = kiroPickerValue('Auto (task-routed)')
    const session = {
      backend: 'opencode',
      selected_model: picked,
    } as Session

    const resolved = resolveSessionDebugDetails({
      session,
      preferences: defaultPreferences,
      installedBackends: ['opencode', 'kiro'],
    })

    expect(resolved.selectedBackend).toBe('kiro')
    expect(resolved.selectedModel).toBe('kiro/auto')
    expect(
      resolveSelectedModelForBackend('kiro', picked, defaultPreferences)
    ).toBe('kiro/auto')
  })

  it('attributes a picked Kiro Claude model to Kiro, not Claude', () => {
    const picked = kiroPickerValue('Claude Sonnet 4.6')

    expect(picked).toBe('kiro/claude-sonnet-4.6')
    expect(getModelImpliedBackend(picked)).toBe('kiro')
    expect(inferBackendFromModel(picked)).toBe('kiro')
    // A Claude-looking id must not be swapped for the Kiro default either.
    expect(
      resolveSelectedModelForBackend('kiro', picked, defaultPreferences)
    ).toBe('kiro/claude-sonnet-4.6')
  })
})

describe('useBackendModelSections (Copilot)', () => {
  function renderCopilotSections() {
    return renderHook(
      () =>
        useBackendModelSections({
          selectedBackend: 'copilot',
          selectedProvider: null,
          selectedModel: 'copilot/auto',
          installedBackends: ['opencode', 'copilot'],
          customCliProfiles: [],
        }),
      { wrapper }
    ).result.current
  }

  it('namespaces CLI-reported Copilot models under the Copilot section', () => {
    const sections = renderCopilotSections()

    expect(sections.find(section => section.backend === 'copilot')).toEqual({
      backend: 'copilot',
      label: 'Copilot (Beta)',
      options: [
        { value: 'copilot/auto', label: 'Auto' },
        { value: 'copilot/gpt-5.3-codex', label: 'GPT-5.3-Codex' },
      ],
    })
    const opencodeValues = sections
      .find(section => section.backend === 'opencode')
      ?.options.map(option => option.value)
    expect(opencodeValues).not.toContain('copilot/auto')
  })

  it('keeps a picked Copilot Codex model on Copilot, not Codex', () => {
    const picked = 'copilot/gpt-5.3-codex'
    const session = { backend: 'opencode', selected_model: picked } as Session

    const resolved = resolveSessionDebugDetails({
      session,
      preferences: defaultPreferences,
      installedBackends: ['opencode', 'copilot'],
    })

    expect(resolved.selectedBackend).toBe('copilot')
    expect(resolved.selectedModel).toBe(picked)
    expect(inferBackendFromModel(picked)).toBe('copilot')
    expect(
      resolveSelectedModelForBackend('copilot', picked, defaultPreferences)
    ).toBe(picked)
  })
})
