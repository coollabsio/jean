import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('ProjectsSidebar server filter', () => {
  it('puts the Projects section inside the Inbox list, between header and footer', () => {
    const source = readFileSync(
      'src/components/projects/ProjectsSidebar.tsx',
      'utf8'
    )

    const header = source.indexOf('<SidebarHeader')
    const inbox = source.indexOf('<RecentWorktreesList')
    const projects = source.indexOf('aria-label="Projects"')
    const inboxEnd = source.indexOf('</RecentWorktreesList>')
    const footer = source.indexOf('<SidebarFooter')
    expect(header).toBeGreaterThan(-1)
    expect(inbox).toBeGreaterThan(header)
    expect(projects).toBeGreaterThan(inbox)
    expect(inboxEnd).toBeGreaterThan(projects)
    expect(footer).toBeGreaterThan(inboxEnd)
    expect(source).not.toContain('sidebarActiveTab')
  })

  it('uses a compact dropdown that blends into the sidebar', () => {
    const source = readFileSync(
      'src/components/projects/ProjectsSidebar.tsx',
      'utf8'
    )

    expect(source).toContain('className="px-1.5 pb-1"')
    expect(source).toContain('<DropdownMenuTrigger')
    expect(source).toContain('aria-label="Filter projects by server"')
    expect(source).not.toContain('<SelectTrigger')
  })

  it('opens Connections from the server dropdown', () => {
    const source = readFileSync(
      'src/components/projects/ProjectsSidebar.tsx',
      'utf8'
    )

    expect(source).toContain('Connections')
    expect(source).not.toContain('Jean connections')
    expect(source).toContain('setConnectionsOpen(true)')
    expect(source).toContain('<RemoteConnectionsDialog')
  })

  it('does not expose server feature surfaces in the footer', () => {
    const source = readFileSync(
      'src/components/projects/ProjectsSidebar.tsx',
      'utf8'
    )

    expect(source).not.toContain('ServerFeatureSurfaces')
    expect(source).not.toContain('>Features<')
  })

  it('places servers, then the server filter, above the project tree', () => {
    const source = readFileSync(
      'src/components/projects/ProjectsSidebar.tsx',
      'utf8'
    )

    const serverSelector = source.indexOf(
      'aria-label="Filter projects by server"'
    )
    const projectTree = source.indexOf('<ProjectTree')
    expect(source.indexOf('<ServersList')).toBeGreaterThan(0)
    expect(serverSelector).toBeGreaterThan(source.indexOf('<ServersList'))
    expect(projectTree).toBeGreaterThan(serverSelector)
  })

  it('does not draw dividers between local and remote server sections', () => {
    const source = readFileSync(
      'src/components/projects/ProjectTree.tsx',
      'utf8'
    )

    expect(source).not.toContain('sectionIndex > 0')
  })

  it('adds bottom safe-area spacing to the sidebar footer', () => {
    const source = readFileSync(
      'src/components/projects/SidebarFooter.tsx',
      'utf8'
    )

    expect(source).toContain('pb-[env(safe-area-inset-bottom)]')
  })
})
