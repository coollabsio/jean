import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('web connecting overlay', () => {
  const source = readFileSync(`${process.cwd()}/src/App.tsx`, 'utf8')
  const loadingScreenSource = readFileSync(
    `${process.cwd()}/src/components/shared/JeanLoadingScreen.tsx`,
    'utf8'
  )

  it('shows the one loading spinner for opening and reconnecting', () => {
    // Single loading gate: preload OR (WS not ready without preloaded data)
    expect(source).toContain(
      '!wsConnected && !wsAuthError && !hasPreloadedData()'
    )
    expect(source.match(/<JeanLoadingScreen \/>/g)).toHaveLength(1)
    // A dropped WebSocket or the wake check covers the mounted view on a
    // desktop, and shows a small sign over the last data on a phone.
    expect(source).toContain('(webReconnecting || wsCheckingConnection)')
    expect(source).toContain('<ReconnectingPill />')
    expect(source.indexOf('<MainWindow />')).toBeLessThan(
      source.indexOf('<JeanLoadingScreen logo onTop />')
    )
    expect(source).toContain('connectTransport()')
    expect(source).toContain('fixed inset-0 z-[80]')
    expect(loadingScreenSource).toContain('holdAppLoader(onTop)')
  })

  it('loads the server platform for both local and remote backends', () => {
    expect(source).toMatch(
      /useEffect\(\(\) => \{\s*invoke<'mac' \| 'windows' \| 'linux'>\('get_server_platform'\)/
    )
  })
})
