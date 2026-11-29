import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('MainWindow header integration', () => {
  it('extends desktop panels and separators behind the title bar', () => {
    const source = readFileSync('src/components/layout/MainWindow.tsx', 'utf8')

    expect(source).toContain('<div className="flex flex-1 overflow-hidden">')
    expect(
      source.match(/className="h-full overflow-hidden bg-sidebar pt-8"/g)
    ).toHaveLength(2)
    expect(source).toContain(
      "'flex min-w-0 flex-1 flex-col overflow-hidden pt-8'"
    )
  })

  it('keeps the mobile header below the status bar on the native shell', () => {
    const windowSource = readFileSync(
      'src/components/layout/MainWindow.tsx',
      'utf8'
    )
    const titleBar = readFileSync(
      'src/components/titlebar/TitleBar.tsx',
      'utf8'
    )

    expect(windowSource).toContain('<TitleBar')
    expect(windowSource).not.toContain('{!nativeMobile && (')
    expect(windowSource).toContain(
      "'relative z-50 w-full shrink-0'"
    )
    expect(windowSource).toContain(
      "'flex min-w-0 flex-1 flex-col overflow-hidden pb-[env(safe-area-inset-bottom)]'"
    )
    expect(windowSource).not.toContain(
      'pt-[calc(env(safe-area-inset-top)+2.75rem)]'
    )
    expect(windowSource).toContain(
      ": 'flex min-w-0 flex-1 flex-col overflow-hidden pt-8'"
    )
    expect(titleBar).toContain('pt-[env(safe-area-inset-top)]')
    expect(titleBar).toContain('aria-label="Switch Jean server"')
    expect(titleBar).toContain("'Show Left Sidebar'")
    expect(titleBar).toContain('aria-label="Open Settings"')
    expect(titleBar).toContain("'Show right panel'")
    expect(titleBar).toContain('before:-inset-2.5')
    expect(titleBar).not.toContain('size-11 min-h-11 min-w-11')
    expect(titleBar).toContain(
      "native && !phoneShell ? { 'data-tauri-drag-region': true }"
    )
    expect(titleBar).toContain(
      '{native && !phoneShell && isClientLinux && <LinuxWindowControls />}'
    )
  })

  it('lets the underlying panel backgrounds and borders show through the title bar', () => {
    const source = readFileSync('src/components/titlebar/TitleBar.tsx', 'utf8')

    expect(source).toContain("'bg-transparent md:px-2'")
    expect(source).not.toContain("'bg-background/80 md:px-2'")
  })
})
