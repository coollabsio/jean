import { expect, it, vi } from 'vitest'
import { render, screen } from '@/test/test-utils'
import { SentAttachments } from './SentAttachments'

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  invokeForOptionalServer: vi.fn(() => new Promise(() => undefined)),
  convertServerFileSrc: (_: string | undefined, path: string) => path,
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({ data: undefined }),
}))

it('orders mentions and skills, then notes, pasted texts, and images', () => {
  render(
    <SentAttachments
      sessionId="s1"
      worktreePath="/repo"
      content={[
        '[Image attached: /p/a.png - Use the Read tool to view this image]',
        '[Text file attached: /p/paste-1.txt - Use the Read tool to view this file]',
        '[Text file attached: /p/image-note-1.txt - Use the Read tool to view this file]',
        '[Skill: /x/skills/react/SKILL.md - Read and use this skill to guide your response]',
        '[File: src/a.ts - Use the Read tool to view this file]',
        '[Directory: src - Use Glob and Read tools to explore this directory]',
      ].join('\n')}
    />
  )

  expect(
    screen
      .getAllByRole('button')
      .map(
        button =>
          button.textContent || button.querySelector('img')?.getAttribute('alt')
      )
  ).toEqual([
    'src/',
    'a.ts',
    '/react',
    'image-note-1.txt',
    'paste-1.txt',
    'Attached image 1',
  ])
})
