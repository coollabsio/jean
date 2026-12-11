import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Project } from '@/types/projects'
import {
  buildProjectServerTargets,
  getRememberedServerForRepo,
  rememberServerForRepo,
  resolveDefaultTargetProjectId,
  targetServersFromSnapshots,
  type OriginUrls,
  type TargetServer,
} from './project-server-targets'

function project(
  id: string,
  path: string,
  extra: Partial<Project> = {}
): Project {
  return {
    id,
    name: path.split('/').pop() ?? id,
    path,
    default_branch: 'main',
    added_at: 0,
    order: 0,
    ...extra,
  } as Project
}

function remote(
  serverId: string,
  rawId: string,
  path: string,
  extra: Partial<Project> = {}
) {
  return project(`${serverId}:${rawId}`, path, {
    serverId,
    resourceId: rawId,
    serverName: serverId,
    ...extra,
  })
}

const REPO_KEY = 'github.com/acme/acme-api'

const servers: TargetServer[] = [
  {
    serverId: 'local',
    name: 'Local',
    status: 'local',
    capable: true,
    envFiles: true,
    turnedOff: false,
  },
  {
    serverId: 'zeta',
    name: 'zeta',
    status: 'online',
    capable: true,
    envFiles: true,
    turnedOff: false,
  },
  {
    serverId: 'alpha',
    name: 'alpha',
    status: 'online',
    capable: true,
    envFiles: true,
    turnedOff: false,
  },
  {
    serverId: 'old',
    name: 'old',
    status: 'online',
    capable: false,
    envFiles: false,
    turnedOff: false,
  },
  {
    serverId: 'down',
    name: 'down',
    status: 'offline',
    capable: true,
    envFiles: true,
    turnedOff: false,
  },
  {
    serverId: 'empty',
    name: 'empty',
    status: 'online',
    capable: true,
    envFiles: true,
    turnedOff: false,
  },
  {
    serverId: 'gone',
    name: 'gone',
    status: 'connecting',
    capable: true,
    envFiles: true,
    turnedOff: false,
  },
]

const projects: Project[] = [
  project('l1', '/home/me/acme-api'),
  project('l2', '/home/me/other'),
  project('lf', '', { is_folder: true }),
  remote('zeta', 'z1', '/srv/acme-api'),
  remote('alpha', 'a1', '/srv/other'),
  remote('old', 'o1', '/opt/acme-api'),
  remote('down', 'd1', '/data/acme-api', { offline: true }),
]

const originUrls = new Map<string, OriginUrls>([
  [
    'local',
    {
      l1: 'https://bot:ghp_secret@github.com/acme/acme-api.git',
      l2: 'git@github.com:acme/other.git',
      lf: 'https://github.com/acme/acme-api',
    },
  ],
  ['zeta', { z1: 'git@github.com:acme/acme-api.git' }],
  ['alpha', { a1: 'https://github.com/acme/other' }],
  ['old', { o1: 'ssh://git@github.com:22/acme/acme-api' }],
  ['down', { d1: 'https://github.com/acme/acme-api/' }],
])

describe('buildProjectServerTargets', () => {
  it('orders source, other existing (local first, then name), then clones', () => {
    const { targets, repoKey } = buildProjectServerTargets({
      sourceProjectId: 'zeta:z1',
      projects,
      servers,
      originUrls,
    })
    expect(repoKey).toBe('github.com/acme/acme-api')
    expect(
      targets.map(t =>
        t.kind === 'existing'
          ? `${t.kind}:${t.projectId}`
          : `${t.kind}:${t.serverId}`
      )
    ).toEqual([
      'existing:zeta:z1',
      'existing:l1',
      'existing:down:d1',
      'existing:old:o1',
      'clone:alpha',
      'clone:empty',
    ])
  })

  it('marks offline servers as existing but not online', () => {
    const { targets } = buildProjectServerTargets({
      sourceProjectId: 'l1',
      projects,
      servers,
      originUrls,
    })
    const down = targets.find(t => t.serverId === 'down')
    expect(down).toMatchObject({ kind: 'existing', online: false })
    const local = targets.find(t => t.serverId === 'local')
    expect(local).toMatchObject({
      online: true,
      isLocal: true,
      canStartPrompt: true,
    })
    const old = targets.find(t => t.serverId === 'old')
    expect(old).toMatchObject({ online: true, canStartPrompt: false })
  })

  it('offers clones only on online capable servers, without credentials', () => {
    const { targets } = buildProjectServerTargets({
      sourceProjectId: 'l1',
      projects,
      servers,
      originUrls,
    })
    const clones = targets.filter(t => t.kind === 'clone')
    expect(clones.map(t => t.serverId)).toEqual(['alpha', 'empty'])
    for (const clone of clones) {
      expect(clone).toMatchObject({
        cloneUrl: 'https://github.com/acme/acme-api.git',
        repoName: 'acme-api',
      })
    }
    expect(JSON.stringify(targets)).not.toContain('ghp_secret')
  })

  it('offers env files of the source project to clone targets', () => {
    const { targets } = buildProjectServerTargets({
      sourceProjectId: 'zeta:z1',
      projects,
      servers,
      originUrls,
    })
    const alpha = targets.find(t => t.serverId === 'alpha')
    expect(alpha).toMatchObject({
      kind: 'clone',
      envSource: { serverId: 'zeta', serverName: 'zeta', projectId: 'zeta:z1' },
    })
  })

  it('offers no env files when the source or the target cannot copy them', () => {
    const noEnvTarget = servers.map(server =>
      server.serverId === 'alpha' ? { ...server, envFiles: false } : server
    )
    const fromZeta = buildProjectServerTargets({
      sourceProjectId: 'zeta:z1',
      projects,
      servers: noEnvTarget,
      originUrls,
    })
    expect(fromZeta.targets.find(t => t.serverId === 'alpha')).toMatchObject({
      envSource: null,
    })
    expect(fromZeta.targets.find(t => t.serverId === 'empty')).toMatchObject({
      envSource: { serverId: 'zeta' },
    })

    const noEnvSource = servers.map(server =>
      server.serverId === 'zeta' ? { ...server, envFiles: false } : server
    )
    const { targets } = buildProjectServerTargets({
      sourceProjectId: 'zeta:z1',
      projects,
      servers: noEnvSource,
      originUrls,
    })
    for (const clone of targets.filter(t => t.kind === 'clone')) {
      expect(clone).toMatchObject({ envSource: null })
    }
  })

  it('returns no targets when only the source would show', () => {
    const { targets, repoKey } = buildProjectServerTargets({
      sourceProjectId: 'l1',
      projects: projects.slice(0, 1),
      servers: servers.slice(0, 1),
      originUrls,
    })
    expect(targets).toEqual([])
    expect(repoKey).toBe('github.com/acme/acme-api')
  })

  it('returns no targets when the source has no origin or is unknown', () => {
    const noOrigin = buildProjectServerTargets({
      sourceProjectId: 'l1',
      projects,
      servers,
      originUrls: new Map(),
    })
    expect(noOrigin).toEqual({ targets: [], repoKey: null })
    const unknown = buildProjectServerTargets({
      sourceProjectId: 'missing',
      projects,
      servers,
      originUrls,
    })
    expect(unknown).toEqual({ targets: [], repoKey: null })
  })
})

describe('resolveDefaultTargetProjectId', () => {
  beforeEach(() => {
    // The test setup stubs localStorage; back it with a real map here.
    const store = new Map<string, string>()
    vi.mocked(window.localStorage.getItem).mockImplementation(
      key => store.get(key) ?? null
    )
    vi.mocked(window.localStorage.setItem).mockImplementation((key, value) => {
      store.set(key, value)
    })
  })

  const { targets, repoKey } = buildProjectServerTargets({
    sourceProjectId: 'l1',
    projects,
    servers,
    originUrls,
  })

  it('falls back to the source without a remembered server', () => {
    expect(resolveDefaultTargetProjectId(targets, 'l1', repoKey)).toBe('l1')
    expect(resolveDefaultTargetProjectId(targets, 'l1', null)).toBe('l1')
  })

  it('uses the remembered server when it has an online copy', () => {
    rememberServerForRepo(REPO_KEY, 'zeta')
    expect(getRememberedServerForRepo(REPO_KEY)).toBe('zeta')
    expect(resolveDefaultTargetProjectId(targets, 'l1', repoKey)).toBe(
      'zeta:z1'
    )
  })

  it('ignores a remembered server that is offline or only a clone target', () => {
    rememberServerForRepo(REPO_KEY, 'down')
    expect(resolveDefaultTargetProjectId(targets, 'l1', repoKey)).toBe('l1')
    rememberServerForRepo(REPO_KEY, 'alpha')
    expect(resolveDefaultTargetProjectId(targets, 'l1', repoKey)).toBe('l1')
  })
})

describe('targetServersFromSnapshots', () => {
  const snapshot = (
    serverId: string,
    status: 'local' | 'online',
    capabilities: Record<string, number> = {}
  ) => ({
    serverId,
    name: serverId,
    status,
    lastConnectedAt: null,
    error: null,
    appVersion: null,
    capabilities,
  })
  const snapshots = [
    snapshot('local', 'local'),
    snapshot('remote', 'online', {
      cross_server_worktrees: 1,
      project_env_files: 1,
    }),
    snapshot('old', 'online'),
  ]

  it('marks the local server as turned off when the local dashboard is off', () => {
    expect(targetServersFromSnapshots(snapshots, false)).toEqual([
      {
        serverId: 'local',
        name: 'local',
        status: 'local',
        capable: true,
        envFiles: true,
        turnedOff: true,
      },
      {
        serverId: 'remote',
        name: 'remote',
        status: 'online',
        capable: true,
        envFiles: true,
        turnedOff: false,
      },
      {
        serverId: 'old',
        name: 'old',
        status: 'online',
        capable: false,
        envFiles: false,
        turnedOff: false,
      },
    ])
  })

  it('keeps the local server active when the local dashboard is on', () => {
    expect(
      targetServersFromSnapshots(snapshots, true).map(s => s.turnedOff)
    ).toEqual([false, false, false])
  })
})

describe('turned-off local server', () => {
  const localOff = servers.map(server =>
    server.serverId === 'local' ? { ...server, turnedOff: true } : server
  )
  // useProjects() hides local projects while the local dashboard is off.
  const remoteProjects = projects.filter(p => p.serverId)

  it('lists Local last as turned off, never as existing or clone target', () => {
    const { targets } = buildProjectServerTargets({
      sourceProjectId: 'zeta:z1',
      projects: remoteProjects,
      servers: localOff,
      originUrls,
    })
    expect(targets.filter(t => t.serverId === 'local')).toEqual([
      { kind: 'turned-off', serverId: 'local', serverName: 'Local' },
    ])
    expect(targets.at(-1)?.kind).toBe('turned-off')
  })

  it('does not make the menu show when it is the only other entry', () => {
    const { targets } = buildProjectServerTargets({
      sourceProjectId: 'zeta:z1',
      projects: remoteProjects.filter(p => p.id === 'zeta:z1'),
      servers: localOff.filter(
        s => s.serverId === 'local' || s.serverId === 'zeta'
      ),
      originUrls,
    })
    expect(targets).toEqual([])
  })
})
