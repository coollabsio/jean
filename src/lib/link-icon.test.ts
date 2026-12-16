import { describe, expect, it } from 'vitest'
import { getLinkIcon } from './link-icon'

describe('getLinkIcon', () => {
  it.each([
    'https://react.dev/reference/react?x=1#top',
    'http://localhost:3000/',
    'HTTPS://EXAMPLE.COM',
  ])('shows a globe for web link %s', href => {
    expect(getLinkIcon(href)).toEqual({ type: 'web' })
  })

  it.each([
    ['src/main.tsx', 'code'],
    ['./internal/server/ws.go:42', 'code'],
    ['/abs/out/report.pdf', 'pdf'],
    ['C:\\repo\\notes.md', 'text'],
    ['docs/My%20Report.pdf', 'pdf'],
    ['scripts/build.sh#L3-L9', 'shell'],
    ['package.json', 'config'],
    ['bun.lock', 'lock'],
    ['assets/logo.svg', 'image'],
    ['dist/app.tar.gz', 'archive'],
    ['Makefile', 'file'],
    ['src/components/', 'file'],
  ])('classifies local file %s', (href, category) => {
    expect(getLinkIcon(href)).toEqual({ type: 'file', category })
  })

  it.each([
    undefined,
    '',
    '#user-content-fn-1',
    'mailto:a@b.c',
    'vscode://file/x.ts',
  ])('shows no icon for %s', href => {
    expect(getLinkIcon(href)).toBeNull()
  })
})
