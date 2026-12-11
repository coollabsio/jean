import { describe, expect, it, vi, beforeEach } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { defaultPreferences } from '@/types/preferences'
import { diffMagicPatch, useProjectMagicWrites } from './project-magic-writes'

const invokeForServerMock = vi.fn()

vi.mock('@/lib/transport', () => ({
  invokeForServer: (...args: unknown[]) => invokeForServerMock(...args),
}))

vi.mock('@/services/projects', () => ({
  invalidateProjectLists: vi.fn(),
}))

function renderWrites(projectId: string) {
  const queryClient = new QueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children)
  const { result } = renderHook(() => useProjectMagicWrites(projectId), {
    wrapper,
  })
  return { writes: result.current, invalidate }
}

beforeEach(() => {
  invokeForServerMock.mockReset()
  invokeForServerMock.mockResolvedValue({})
})

describe('diffMagicPatch', () => {
  it('returns only the keys whose value changes', () => {
    const current = {
      magic_prompt_modes: defaultPreferences.magic_prompt_modes,
      magic_prompt_models: defaultPreferences.magic_prompt_models,
    }
    const writes = diffMagicPatch(current, {
      magic_prompt_modes: {
        ...defaultPreferences.magic_prompt_modes,
        investigate_issue_mode: 'yolo',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        commit_message_model: 'haiku',
      },
    })
    expect(writes).toEqual([
      { group: 'models', key: 'commit_message_model', value: 'haiku' },
      { group: 'modes', key: 'investigate_issue_mode', value: 'yolo' },
    ])
  })

  it('turns null and empty values into a removal', () => {
    const writes = diffMagicPatch(
      {
        magic_prompts: {
          ...defaultPreferences.magic_prompts,
          pr_content: 'custom',
          commit_message: 'also custom',
        },
      },
      {
        magic_prompts: {
          ...defaultPreferences.magic_prompts,
          pr_content: null,
          commit_message: '',
        },
      }
    )
    expect(writes).toHaveLength(2)
    expect(writes).toEqual(
      expect.arrayContaining([
        { group: 'prompts', key: 'commit_message', value: null },
        { group: 'prompts', key: 'pr_content', value: null },
      ])
    )
  })
})

describe('useProjectMagicWrites', () => {
  it('sets a value on the server that owns the project', async () => {
    const { writes, invalidate } = renderWrites('remote-1:proj-9')
    await act(() =>
      writes.applyPatch(
        { magic_prompt_modes: defaultPreferences.magic_prompt_modes },
        {
          magic_prompt_modes: {
            ...defaultPreferences.magic_prompt_modes,
            review_comments_mode: 'yolo',
          },
        }
      )
    )
    expect(invokeForServerMock).toHaveBeenCalledTimes(1)
    expect(invokeForServerMock).toHaveBeenCalledWith(
      'remote-1',
      'set_project_magic_value',
      {
        projectId: 'proj-9',
        group: 'modes',
        key: 'review_comments_mode',
        value: 'yolo',
      }
    )
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['magic'] })
  })

  it('resets a value by sending null', async () => {
    const { writes } = renderWrites('proj-1')
    await act(() => writes.resetValue('prompts', 'pr_content'))
    expect(invokeForServerMock).toHaveBeenCalledWith(
      'local',
      'set_project_magic_value',
      { projectId: 'proj-1', group: 'prompts', key: 'pr_content', value: null }
    )
  })

  it('sets and clears the review runners', async () => {
    const { writes } = renderWrites('proj-1')
    const configs = [{ backend: 'codex', model: 'gpt-6', fix_mode: 'plan' }]
    await act(() => writes.setReviewConfigs(configs as never))
    await act(() => writes.setReviewConfigs(null))
    expect(invokeForServerMock.mock.calls).toEqual([
      [
        'local',
        'set_project_magic_review_configs',
        { projectId: 'proj-1', configs },
      ],
      [
        'local',
        'set_project_magic_review_configs',
        { projectId: 'proj-1', configs: null },
      ],
    ])
  })

  it('runs writes one at a time, in order', async () => {
    let releaseFirst: () => void = () => undefined
    invokeForServerMock
      .mockImplementationOnce(
        () => new Promise<void>(resolve => (releaseFirst = resolve))
      )
      .mockResolvedValue({})
    const { writes } = renderWrites('proj-1')
    let second: Promise<void> = Promise.resolve()
    act(() => {
      void writes.resetValue('prompts', 'pr_content')
      second = writes.deleteCommand('cmd-1')
    })
    await Promise.resolve()
    expect(invokeForServerMock).toHaveBeenCalledTimes(1)
    releaseFirst()
    await act(() => second)
    expect(invokeForServerMock).toHaveBeenLastCalledWith(
      'local',
      'delete_project_magic_command',
      { projectId: 'proj-1', commandId: 'cmd-1' }
    )
  })
})
